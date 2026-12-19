import { useEffect, useId, useMemo, useRef, useState } from 'react';
import {
  CheckCircle2,
  FileCode2,
  Maximize2,
  Minimize2,
  Minus,
  Plus,
  Save,
  Search,
  WrapText,
  X,
} from 'lucide-react';
import { Compartment, EditorState } from '@codemirror/state';
import {
  EditorView,
  drawSelection,
  highlightActiveLine,
  highlightActiveLineGutter,
  highlightSpecialChars,
  keymap,
  lineNumbers,
} from '@codemirror/view';
import {
  defaultKeymap,
  history,
  historyKeymap,
  indentWithTab,
} from '@codemirror/commands';
import {
  bracketMatching,
  foldGutter,
  foldKeymap,
  indentOnInput,
} from '@codemirror/language';
import { closeBrackets, closeBracketsKeymap } from '@codemirror/autocomplete';
import {
  highlightSelectionMatches,
  openSearchPanel,
  searchKeymap,
} from '@codemirror/search';
import { oneDark } from '@codemirror/theme-one-dark';
import { api } from '../api';
import {
  PREFS_CHANGED_EVENT,
  loadPreferences,
  type UserPreferences,
} from '../preferences';
import {
  EDITOR_LANGUAGES,
  EditorLanguageId,
  detectLanguageFromFile,
  getLanguageExtension,
} from '../editorLanguages';

interface SftpEditorModalProps {
  hostId?: number;
  filePath: string | null;
  onClose: () => void;
  onSaved: () => Promise<void>;
}

function makeFontSizeTheme(fontSize: number) {
  return EditorView.theme({
    '&': {
      fontSize: `${fontSize}px`,
      height: '100%',
    },
    '.cm-scroller': {
      fontFamily:
        "'JetBrains Mono', 'Cascadia Code', Consolas, 'Courier New', monospace",
      lineHeight: '1.6',
    },
  });
}

export function SftpEditorModal({
  hostId,
  filePath,
  onClose,
  onSaved,
}: SftpEditorModalProps) {
  const dialogRef = useRef<HTMLDialogElement>(null);
  const editorHostRef = useRef<HTMLDivElement>(null);
  const viewRef = useRef<EditorView | null>(null);
  const langCompartmentRef = useRef(new Compartment());
  const wrapCompartmentRef = useRef(new Compartment());
  const fontCompartmentRef = useRef(new Compartment());
  const readOnlyCompartmentRef = useRef(new Compartment());
  const saveHandlerRef = useRef<() => void>(() => {});
  const titleId = useId();

  const [originalContent, setOriginalContent] = useState('');
  const [content, setContent] = useState('');
  const [language, setLanguage] = useState<EditorLanguageId>('plaintext');
  const [cursorPos, setCursorPos] = useState({ line: 1, col: 1 });
  const [loading, setLoading] = useState(false);
  const [saving, setSaving] = useState(false);
  const [wordWrap, setWordWrap] = useState(false);
  const [isFullscreen, setIsFullscreen] = useState(false);
  const [fontSize, setFontSize] = useState(() => loadPreferences().editorFontSize);
  const [error, setError] = useState('');

  useEffect(() => {
    const onPrefs = (ev: Event) => {
      const next = (ev as CustomEvent<UserPreferences>).detail ?? loadPreferences();
      setFontSize(next.editorFontSize);
    };
    window.addEventListener(PREFS_CHANGED_EVENT, onPrefs);
    return () => window.removeEventListener(PREFS_CHANGED_EVENT, onPrefs);
  }, []);
  const [notice, setNotice] = useState('');

  const isDirty = content !== originalContent;

  const handleSave = async () => {
    if (!hostId || !filePath || loading || saving) return;
    const latestContent = viewRef.current
      ? viewRef.current.state.doc.toString()
      : content;
    setError('');
    setNotice('');
    setSaving(true);
    try {
      const res = await api.sftpWriteText(hostId, filePath, latestContent);
      setOriginalContent(latestContent);
      setContent(latestContent);
      setNotice(res.message || '已儲存至遠端伺服器');
      await onSaved();
    } catch (err) {
      setError(err instanceof Error ? err.message : '儲存失敗');
    } finally {
      setSaving(false);
    }
  };

  saveHandlerRef.current = () => {
    void handleSave();
  };

  // 建立 / 銷毀 CodeMirror 6 實例
  useEffect(() => {
    if (!hostId || !filePath || loading) {
      if (viewRef.current) {
        viewRef.current.destroy();
        viewRef.current = null;
      }
      return;
    }

    const parent = editorHostRef.current;
    if (!parent) return;

    if (viewRef.current) {
      viewRef.current.destroy();
      viewRef.current = null;
    }

    const isReadOnly = Boolean(error && !originalContent && !content);

    const state = EditorState.create({
      doc: content,
      extensions: [
        lineNumbers(),
        highlightActiveLineGutter(),
        highlightSpecialChars(),
        history(),
        foldGutter(),
        drawSelection(),
        indentOnInput(),
        bracketMatching(),
        closeBrackets(),
        highlightActiveLine(),
        highlightSelectionMatches(),
        oneDark,
        langCompartmentRef.current.of(getLanguageExtension(language)),
        wrapCompartmentRef.current.of(wordWrap ? EditorView.lineWrapping : []),
        fontCompartmentRef.current.of(makeFontSizeTheme(fontSize)),
        readOnlyCompartmentRef.current.of(EditorState.readOnly.of(isReadOnly)),
        keymap.of([
          {
            key: 'Mod-s',
            preventDefault: true,
            run: () => {
              saveHandlerRef.current();
              return true;
            },
          },
          ...closeBracketsKeymap,
          ...defaultKeymap,
          ...searchKeymap,
          ...historyKeymap,
          ...foldKeymap,
          indentWithTab,
        ]),
        EditorView.updateListener.of((update) => {
          if (update.docChanged) {
            setContent(update.state.doc.toString());
            setNotice((prev) => (prev ? '' : prev));
          }
          if (update.selectionSet || update.docChanged) {
            const head = update.state.selection.main.head;
            const lineObj = update.state.doc.lineAt(head);
            setCursorPos({
              line: lineObj.number,
              col: head - lineObj.from + 1,
            });
          }
        }),
      ],
    });

    const view = new EditorView({ state, parent });
    viewRef.current = view;
    requestAnimationFrame(() => view.focus());

    return () => {
      view.destroy();
      if (viewRef.current === view) {
        viewRef.current = null;
      }
    };
    // 僅在開啟新檔案或載入完成時重建實例，其餘設定透過 Compartment 動態切換
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [hostId, filePath, loading]);

  // 動態切換語言模式
  useEffect(() => {
    const view = viewRef.current;
    if (!view) return;
    view.dispatch({
      effects: langCompartmentRef.current.reconfigure(
        getLanguageExtension(language)
      ),
    });
  }, [language]);

  // 動態切換自動換行
  useEffect(() => {
    const view = viewRef.current;
    if (!view) return;
    view.dispatch({
      effects: wrapCompartmentRef.current.reconfigure(
        wordWrap ? EditorView.lineWrapping : []
      ),
    });
  }, [wordWrap]);

  // 動態切換字體大小
  useEffect(() => {
    const view = viewRef.current;
    if (!view) return;
    view.dispatch({
      effects: fontCompartmentRef.current.reconfigure(
        makeFontSizeTheme(fontSize)
      ),
    });
  }, [fontSize]);

  // 開啟對話框與讀取遠端檔案
  useEffect(() => {
    const dialog = dialogRef.current;
    if (!dialog) return;

    if (hostId && filePath) {
      setError('');
      setNotice('');
      setContent('');
      setOriginalContent('');
      setCursorPos({ line: 1, col: 1 });
      setLanguage(detectLanguageFromFile(filePath));
      setLoading(true);
      if (!dialog.open) {
        dialog.showModal();
      }
      api
        .sftpReadText(hostId, filePath)
        .then((res) => {
          setOriginalContent(res.content);
          setContent(res.content);
          setLanguage(detectLanguageFromFile(filePath, res.content));
        })
        .catch((err) => {
          setError(err instanceof Error ? err.message : '無法讀取檔案內容');
        })
        .finally(() => setLoading(false));
    } else if (dialog.open) {
      dialog.close();
    }
  }, [hostId, filePath]);

  const lineCount = useMemo(
    () => (content ? content.split('\n').length : 0),
    [content]
  );

  const tryClose = () => {
    if (isDirty) {
      const ok = window.confirm('檔案有尚未儲存的修改，確定要放棄修改並關閉嗎？');
      if (!ok) return;
    }
    onClose();
  };

  const handleDialogClose = (e: React.SyntheticEvent<HTMLDialogElement>) => {
    if (e.target !== dialogRef.current) return;
    if (dialogRef.current) {
      dialogRef.current.returnValue = '';
    }
    onClose();
  };

  const handleOpenSearch = () => {
    if (viewRef.current) {
      openSearchPanel(viewRef.current);
      viewRef.current.focus();
    }
  };

  const fileName = filePath ? filePath.split('/').pop() || filePath : '';

  return (
    <dialog
      ref={dialogRef}
      className={`wt-dialog sftp-editor-dialog${isFullscreen ? ' is-fullscreen' : ''}`}
      aria-labelledby={titleId}
      onClose={handleDialogClose}
    >
      <div className="dialog-header">
        <div style={{ display: 'flex', alignItems: 'center', gap: 8, minWidth: 0 }}>
          <FileCode2 size={18} style={{ color: 'var(--accent)', flexShrink: 0 }} />
          <h1
            id={titleId}
            style={{ overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}
            title={filePath ?? ''}
          >
            {fileName}
            {isDirty && <span style={{ color: 'var(--warning)', marginLeft: 6 }}>●</span>}
          </h1>
          <span
            className="hint-text mono hide-on-mobile"
            style={{ overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}
          >
            {filePath}
          </span>
        </div>

        <div style={{ display: 'flex', alignItems: 'center', gap: 6, flexShrink: 0 }}>
          <select
            className="sftp-editor-lang-select"
            aria-label="語法高亮度模式"
            title="切換語法高亮度模式"
            value={language}
            onChange={(e) => setLanguage(e.target.value as EditorLanguageId)}
          >
            {EDITOR_LANGUAGES.map((opt) => (
              <option key={opt.id} value={opt.id}>
                {opt.label}
              </option>
            ))}
          </select>
          <button
            type="button"
            className="btn btn-sm"
            title="搜尋 / 取代 (Ctrl+F)"
            onClick={handleOpenSearch}
          >
            <Search size={14} />
            <span className="hide-on-mobile">搜尋</span>
          </button>
          <button
            type="button"
            className={`btn btn-sm${wordWrap ? ' btn-active-outline' : ''}`}
            title="切換自動換行"
            onClick={() => setWordWrap((v) => !v)}
          >
            <WrapText size={14} />
            <span className="hide-on-mobile">換行</span>
          </button>
          <button
            type="button"
            className="btn-icon"
            title="縮小字體"
            aria-label="縮小字體"
            onClick={() => setFontSize((s) => Math.max(11, s - 1))}
          >
            <Minus size={14} />
          </button>
          <button
            type="button"
            className="btn-icon"
            title="放大字體"
            aria-label="放大字體"
            onClick={() => setFontSize((s) => Math.min(22, s + 1))}
          >
            <Plus size={14} />
          </button>
          <button
            type="button"
            className="btn-icon"
            title={isFullscreen ? '還原編輯器視窗大小' : '全螢幕編輯'}
            aria-label={isFullscreen ? '還原編輯器視窗大小' : '全螢幕編輯'}
            aria-pressed={isFullscreen}
            onClick={() => {
              setIsFullscreen((v) => !v);
              requestAnimationFrame(() => viewRef.current?.focus());
            }}
          >
            {isFullscreen ? <Minimize2 size={15} /> : <Maximize2 size={15} />}
          </button>
          <button
            type="button"
            className="btn-icon"
            aria-label="關閉編輯器"
            onClick={tryClose}
          >
            <X size={18} />
          </button>
        </div>
      </div>

      {error && <div className="sftp-banner sftp-banner-error">{error}</div>}
      {notice && (
        <div className="sftp-banner sftp-banner-ok" style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
          <CheckCircle2 size={14} />
          <span>{notice}</span>
        </div>
      )}

      <div className="sftp-editor-body">
        {loading ? (
          <div className="sftp-empty-state" style={{ flex: 1, display: 'flex' }}>
            正在讀取遠端檔案...
          </div>
        ) : (
          <div ref={editorHostRef} className="sftp-cm-host" />
        )}
      </div>

      <div className="dialog-footer" style={{ justifyContent: 'space-between', alignItems: 'center' }}>
        <div className="hint-text mono">
          第 {cursorPos.line} 行, 第 {cursorPos.col} 欄 · {lineCount} 行 · {content.length} 字元
          <span className="hide-on-mobile"> · Ctrl+S 存檔 · Ctrl+F 搜尋取代</span>
        </div>
        <div style={{ display: 'flex', gap: 8 }}>
          <button type="button" className="btn" onClick={tryClose}>
            關閉
          </button>
          <button
            type="button"
            className="btn btn-primary"
            disabled={loading || saving || !isDirty}
            onClick={() => void handleSave()}
          >
            <Save size={15} />
            {saving ? '儲存中...' : '儲存至遠端'}
          </button>
        </div>
      </div>
    </dialog>
  );
}
