import { Extension, RangeSetBuilder } from '@codemirror/state';
import {
  Decoration,
  DecorationSet,
  EditorView,
  ViewPlugin,
  ViewUpdate,
} from '@codemirror/view';
import { StreamLanguage } from '@codemirror/language';
import { php } from '@codemirror/lang-php';
import { javascript } from '@codemirror/lang-javascript';
import { css } from '@codemirror/lang-css';
import { html } from '@codemirror/lang-html';
import { json } from '@codemirror/lang-json';
import { xml } from '@codemirror/lang-xml';
import { sql } from '@codemirror/lang-sql';
import { markdown } from '@codemirror/lang-markdown';
import { yaml } from '@codemirror/lang-yaml';
import { python } from '@codemirror/lang-python';
import { go } from '@codemirror/lang-go';
import { nginx } from '@codemirror/legacy-modes/mode/nginx';
import { properties } from '@codemirror/legacy-modes/mode/properties';
import { shell } from '@codemirror/legacy-modes/mode/shell';
import { toml } from '@codemirror/legacy-modes/mode/toml';
import { dockerFile } from '@codemirror/legacy-modes/mode/dockerfile';

export type EditorLanguageId =
  | 'php'
  | 'smarty'
  | 'html'
  | 'javascript'
  | 'typescript'
  | 'css'
  | 'json'
  | 'xml'
  | 'sql'
  | 'nginx'
  | 'ini'
  | 'shell'
  | 'yaml'
  | 'toml'
  | 'markdown'
  | 'python'
  | 'go'
  | 'dockerfile'
  | 'plaintext';

export interface EditorLanguageOption {
  id: EditorLanguageId;
  label: string;
}

export const EDITOR_LANGUAGES: EditorLanguageOption[] = [
  { id: 'php', label: 'PHP' },
  { id: 'smarty', label: 'Smarty / TPL' },
  { id: 'html', label: 'HTML' },
  { id: 'javascript', label: 'JavaScript' },
  { id: 'typescript', label: 'TypeScript' },
  { id: 'css', label: 'CSS / SCSS' },
  { id: 'json', label: 'JSON' },
  { id: 'xml', label: 'XML / SVG' },
  { id: 'sql', label: 'SQL' },
  { id: 'nginx', label: 'Nginx / Conf' },
  { id: 'ini', label: 'INI / Env / Service' },
  { id: 'shell', label: 'Shell / Bash' },
  { id: 'yaml', label: 'YAML' },
  { id: 'toml', label: 'TOML' },
  { id: 'markdown', label: 'Markdown' },
  { id: 'python', label: 'Python' },
  { id: 'go', label: 'Go' },
  { id: 'dockerfile', label: 'Dockerfile' },
  { id: 'plaintext', label: '純文字' },
];

export function detectLanguageFromFile(
  filePath: string | null,
  content?: string
): EditorLanguageId {
  if (!filePath) return 'plaintext';
  const fileName = (filePath.split('/').pop() || filePath).toLowerCase();

  if (fileName === 'dockerfile' || fileName.startsWith('dockerfile.') || fileName.endsWith('.dockerfile')) {
    return 'dockerfile';
  }
  if (
    fileName === 'nginx.conf' ||
    fileName === '.htaccess' ||
    fileName === 'httpd.conf' ||
    fileName === 'apache2.conf'
  ) {
    return 'nginx';
  }
  if (
    fileName === '.env' ||
    fileName.startsWith('.env.') ||
    fileName === '.gitconfig' ||
    fileName === '.editorconfig'
  ) {
    return 'ini';
  }
  if (
    fileName === '.bashrc' ||
    fileName === '.bash_profile' ||
    fileName === '.profile' ||
    fileName === '.zshrc' ||
    fileName === '.zshenv'
  ) {
    return 'shell';
  }

  const dotIdx = fileName.lastIndexOf('.');
  const ext = dotIdx >= 0 ? fileName.slice(dotIdx + 1) : '';

  switch (ext) {
    case 'php':
    case 'phtml':
    case 'php5':
    case 'php7':
    case 'php8':
    case 'inc':
      return 'php';
    case 'tpl':
    case 'smarty':
      return 'smarty';
    case 'html':
    case 'htm':
    case 'xhtml':
      // 若 HTML 檔內含 XOOPS Smarty 標籤 <{...}>，自動切為 Smarty / TPL 模式
      if (content && /<\{[\s\S]*?\}>/.test(content)) {
        return 'smarty';
      }
      return 'html';
    case 'js':
    case 'mjs':
    case 'cjs':
    case 'jsx':
      return 'javascript';
    case 'ts':
    case 'mts':
    case 'cts':
    case 'tsx':
      return 'typescript';
    case 'css':
    case 'scss':
    case 'sass':
    case 'less':
      return 'css';
    case 'json':
    case 'jsonc':
    case 'webmanifest':
      return 'json';
    case 'xml':
    case 'svg':
    case 'xsl':
    case 'xslt':
    case 'plist':
      return 'xml';
    case 'sql':
      return 'sql';
    case 'conf':
    case 'vhost':
    case 'nginx':
    case 'rules':
      return 'nginx';
    case 'ini':
    case 'cnf':
    case 'cfg':
    case 'env':
    case 'service':
    case 'timer':
    case 'socket':
    case 'target':
    case 'properties':
      return 'ini';
    case 'sh':
    case 'bash':
    case 'zsh':
    case 'ksh':
    case 'fish':
      return 'shell';
    case 'yml':
    case 'yaml':
      return 'yaml';
    case 'toml':
      return 'toml';
    case 'md':
    case 'markdown':
    case 'mdx':
      return 'markdown';
    case 'py':
    case 'pyw':
      return 'python';
    case 'go':
      return 'go';
    default:
      if (content) {
        const firstLine = content.slice(0, 120);
        if (firstLine.startsWith('<?php')) return 'php';
        if (/^#!.*\b(sh|bash|zsh)\b/.test(firstLine)) return 'shell';
        if (/^#!.*\bpython/.test(firstLine)) return 'python';
        if (/<\{[\s\S]*?\}>/.test(content)) return 'smarty';
      }
      return 'plaintext';
  }
}

// Smarty / XOOPS (<{...}> 與標準 {...}) 語法高亮外掛，疊加在 HTML 語法解析之上
const smartyCommentMark = Decoration.mark({ class: 'cm-smarty-comment' });
const smartyDelimMark = Decoration.mark({ class: 'cm-smarty-delim' });
const smartyKeywordMark = Decoration.mark({ class: 'cm-smarty-keyword' });
const smartyVarMark = Decoration.mark({ class: 'cm-smarty-var' });
const smartyModifierMark = Decoration.mark({ class: 'cm-smarty-modifier' });
const smartyStringMark = Decoration.mark({ class: 'cm-smarty-string' });
const smartyNumberMark = Decoration.mark({ class: 'cm-smarty-number' });

const SMARTY_TOKEN_RE =
  /(<\{\*[\s\S]*?\*\}>|\{\*[\s\S]*?\*\})|(<\{[\s\S]*?\}>)|(\{(?:\/?(?:if|elseif|else|foreach|foreachelse|section|sectionelse|include|includeq|assign|capture|literal|block|extends|function|call|strip|nocache|ldelim|rdelim|counter|cycle|math|config_load|insert|php|while|for|break|continue)\b|\$[A-Za-z_])[^{}\n]*\})/g;

const SMARTY_INNER_RE =
  /("(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*')|(\$[A-Za-z_][A-Za-z0-9_.\->[\]]*)|(\|[A-Za-z_][A-Za-z0-9_]*)|\b(\/?(?:if|elseif|else|foreach|foreachelse|section|sectionelse|include|includeq|assign|capture|literal|block|extends|function|call|strip|nocache|ldelim|rdelim|counter|cycle|math|config_load|xoAppUrl|xoImgUrl|xoInboxCount|from|item|key|name|file|var|value|as|and|or|not|eq|ne|neq|gt|lt|gte|ge|lte|le|mod|in|is|true|false|null))\b|\b(\d+(?:\.\d+)?)\b/g;

function buildSmartyDecorations(view: EditorView): DecorationSet {
  const builder = new RangeSetBuilder<Decoration>();
  const ranges: Array<{ from: number; to: number; mark: Decoration }> = [];

  for (const { from, to } of view.visibleRanges) {
    const text = view.state.doc.sliceString(from, to);
    SMARTY_TOKEN_RE.lastIndex = 0;
    let m: RegExpExecArray | null;

    while ((m = SMARTY_TOKEN_RE.exec(text)) !== null) {
      const start = from + m.index;
      const full = m[0];
      const end = start + full.length;

      if (m[1]) {
        // Smarty 註解 <{* ... *}> 或 {* ... *}
        ranges.push({ from: start, to: end, mark: smartyCommentMark });
        continue;
      }

      const isXoops = Boolean(m[2]);
      const openLen = isXoops ? 2 : 1;
      const closeLen = isXoops ? 2 : 1;

      ranges.push({ from: start, to: start + openLen, mark: smartyDelimMark });

      const innerStart = start + openLen;
      const innerText = full.slice(openLen, full.length - closeLen);
      SMARTY_INNER_RE.lastIndex = 0;
      let im: RegExpExecArray | null;

      while ((im = SMARTY_INNER_RE.exec(innerText)) !== null) {
        const tFrom = innerStart + im.index;
        const tTo = tFrom + im[0].length;
        if (im[1]) {
          ranges.push({ from: tFrom, to: tTo, mark: smartyStringMark });
        } else if (im[2]) {
          ranges.push({ from: tFrom, to: tTo, mark: smartyVarMark });
        } else if (im[3]) {
          ranges.push({ from: tFrom, to: tTo, mark: smartyModifierMark });
        } else if (im[4]) {
          ranges.push({ from: tFrom, to: tTo, mark: smartyKeywordMark });
        } else if (im[5]) {
          ranges.push({ from: tFrom, to: tTo, mark: smartyNumberMark });
        }
      }

      ranges.push({ from: end - closeLen, to: end, mark: smartyDelimMark });
    }
  }

  ranges.sort((a, b) => a.from - b.from || a.to - b.to);
  for (const r of ranges) {
    if (r.from < r.to) {
      builder.add(r.from, r.to, r.mark);
    }
  }
  return builder.finish();
}

const smartyHighlightPlugin = ViewPlugin.fromClass(
  class {
    decorations: DecorationSet;
    constructor(view: EditorView) {
      this.decorations = buildSmartyDecorations(view);
    }
    update(update: ViewUpdate) {
      if (update.docChanged || update.viewportChanged) {
        this.decorations = buildSmartyDecorations(update.view);
      }
    }
  },
  {
    decorations: (v) => v.decorations,
  }
);

export function getLanguageExtension(lang: EditorLanguageId): Extension {
  switch (lang) {
    case 'php':
      return php();
    case 'smarty':
      return [html({ matchClosingTags: true, autoCloseTags: false }), smartyHighlightPlugin];
    case 'html':
      return html({ matchClosingTags: true, autoCloseTags: false });
    case 'javascript':
      return javascript({ jsx: true });
    case 'typescript':
      return javascript({ jsx: true, typescript: true });
    case 'css':
      return css();
    case 'json':
      return json();
    case 'xml':
      return xml();
    case 'sql':
      return sql();
    case 'nginx':
      return StreamLanguage.define(nginx);
    case 'ini':
      return StreamLanguage.define(properties);
    case 'shell':
      return StreamLanguage.define(shell);
    case 'yaml':
      return yaml();
    case 'toml':
      return StreamLanguage.define(toml);
    case 'markdown':
      return markdown();
    case 'python':
      return python();
    case 'go':
      return go();
    case 'dockerfile':
      return StreamLanguage.define(dockerFile);
    case 'plaintext':
    default:
      return [];
  }
}
