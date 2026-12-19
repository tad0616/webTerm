import { Fragment, useState, type ReactNode } from 'react';
import { Check, Copy } from 'lucide-react';

// 極簡 Markdown 轉 React 元件（不使用 innerHTML，避免 XSS）。
// 支援：標題、段落、清單（保留有序清單起始編號）、表格、程式碼區塊（含一鍵複製）、引用／提示區塊、水平線、粗體、行內程式碼、連結。

function CodeBlock({ code }: { code: string }) {
  const [copied, setCopied] = useState(false);

  const handleCopy = async () => {
    try {
      if (navigator.clipboard?.writeText) {
        await navigator.clipboard.writeText(code);
      } else {
        const ta = document.createElement('textarea');
        ta.value = code;
        ta.style.position = 'fixed';
        ta.style.opacity = '0';
        document.body.appendChild(ta);
        ta.select();
        document.execCommand('copy');
        document.body.removeChild(ta);
      }
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1600);
    } catch {
      // ignore
    }
  };

  return (
    <div className="help-code-wrap">
      <button
        type="button"
        className={`help-copy-btn${copied ? ' copied' : ''}`}
        onClick={() => void handleCopy()}
        title="複製程式碼"
      >
        {copied ? <Check size={13} /> : <Copy size={13} />}
        <span>{copied ? '已複製' : '複製'}</span>
      </button>
      <pre className="help-code">
        <code>{code}</code>
      </pre>
    </div>
  );
}

function renderInline(text: string, keyPrefix: string): ReactNode[] {
  const nodes: ReactNode[] = [];
  const re = /(`[^`]+`)|(\*\*(?:[^*]|\*(?!\*))+\*\*)|(\[[^\]]+\]\((?:https?:\/\/|\/)[^)\s]+\))/g;
  let last = 0;
  let idx = 0;
  let m: RegExpExecArray | null;
  while ((m = re.exec(text)) !== null) {
    if (m.index > last) nodes.push(text.slice(last, m.index));
    const token = m[0];
    const key = `${keyPrefix}-${idx++}`;
    if (m[1]) {
      nodes.push(<code key={key}>{token.slice(1, -1)}</code>);
    } else if (m[2]) {
      nodes.push(<strong key={key}>{renderInline(token.slice(2, -2), key)}</strong>);
    } else {
      const lm = /^\[([^\]]+)\]\(([^)]+)\)$/.exec(token);
      if (lm) {
        nodes.push(
          <a key={key} href={lm[2]} target="_blank" rel="noreferrer noopener">
            {lm[1]}
          </a>
        );
      }
    }
    last = m.index + token.length;
  }
  if (last < text.length) nodes.push(text.slice(last));
  return nodes;
}

function splitTableRow(line: string): string[] {
  return line
    .trim()
    .replace(/^\|/, '')
    .replace(/\|$/, '')
    .split('|')
    .map((c) => c.trim());
}

const CALLOUT_LABEL: Record<string, string> = {
  NOTE: '說明',
  TIP: '小技巧',
  IMPORTANT: '重要',
  WARNING: '注意',
  CAUTION: '警告',
};

export function renderMarkdown(src: string): ReactNode[] {
  const lines = src.replace(/\r\n?/g, '\n').split('\n');
  const out: ReactNode[] = [];
  let i = 0;
  let k = 0;

  while (i < lines.length) {
    const line = lines[i];

    if (!line.trim()) {
      i++;
      continue;
    }

    // 水平線
    if (/^\s*---+\s*$/.test(line)) {
      out.push(<hr key={k++} className="help-hr" />);
      i++;
      continue;
    }

    // 程式碼區塊
    const fence = /^```(\w*)\s*$/.exec(line);
    if (fence) {
      const buf: string[] = [];
      i++;
      while (i < lines.length && !/^```\s*$/.test(lines[i])) {
        buf.push(lines[i]);
        i++;
      }
      i++;
      out.push(<CodeBlock key={k++} code={buf.join('\n')} />);
      continue;
    }

    // 標題
    const h = /^(#{1,3})\s+(.*)$/.exec(line);
    if (h) {
      const level = h[1].length;
      const content = renderInline(h[2], `h${k}`);
      if (level === 1) out.push(<h1 key={k++} className="help-h1">{content}</h1>);
      else if (level === 2) out.push(<h2 key={k++} className="help-h2">{content}</h2>);
      else out.push(<h3 key={k++} className="help-h3">{content}</h3>);
      i++;
      continue;
    }

    // 表格
    if (line.includes('|') && i + 1 < lines.length && /^\s*\|?\s*:?-{2,}/.test(lines[i + 1])) {
      const head = splitTableRow(line);
      i += 2;
      const rows: string[][] = [];
      while (i < lines.length && lines[i].includes('|') && lines[i].trim()) {
        rows.push(splitTableRow(lines[i]));
        i++;
      }
      const tk = k++;
      out.push(
        <div key={tk} className="help-table-wrap">
          <table className="help-table">
            <thead>
              <tr>
                {head.map((c, ci) => (
                  <th key={ci}>{renderInline(c, `th${tk}-${ci}`)}</th>
                ))}
              </tr>
            </thead>
            <tbody>
              {rows.map((r, ri) => (
                <tr key={ri}>
                  {r.map((c, ci) => (
                    <td key={ci}>{renderInline(c, `td${tk}-${ri}-${ci}`)}</td>
                  ))}
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      );
      continue;
    }

    // 引用／提示區塊
    if (line.startsWith('>')) {
      const buf: string[] = [];
      while (i < lines.length && lines[i].startsWith('>')) {
        buf.push(lines[i].replace(/^>\s?/, ''));
        i++;
      }
      let kind = '';
      const first = /^\[!(NOTE|TIP|IMPORTANT|WARNING|CAUTION)\]\s*(.*)$/.exec(buf[0] ?? '');
      if (first) {
        kind = first[1];
        buf[0] = first[2];
      }
      const bk = k++;
      out.push(
        <div key={bk} className={`help-callout${kind ? ` help-callout-${kind.toLowerCase()}` : ''}`}>
          {kind && <div className="help-callout-title">{CALLOUT_LABEL[kind]}</div>}
          <div>{renderInline(buf.join(' ').trim(), `bq${bk}`)}</div>
        </div>
      );
      continue;
    }

    // 清單（保留有序清單起始編號，避免被程式碼區塊打斷後重頭從 1 開始）
    const listMatch = /^\s*(?:([-*])|(\d+)\.)\s+/.exec(line);
    if (listMatch) {
      const ordered = Boolean(listMatch[2]);
      const startNum = ordered ? parseInt(listMatch[2], 10) : 1;
      const items: string[] = [];
      const itemRe = ordered ? /^\s*\d+\.\s+/ : /^\s*[-*]\s+/;
      while (i < lines.length && itemRe.test(lines[i])) {
        items.push(lines[i].replace(itemRe, ''));
        i++;
      }
      const lk = k++;
      const lis = items.map((it, ii) => (
        <li key={ii}>{renderInline(it, `li${lk}-${ii}`)}</li>
      ));
      out.push(
        ordered ? (
          <ol key={lk} start={startNum !== 1 ? startNum : undefined}>
            {lis}
          </ol>
        ) : (
          <ul key={lk}>{lis}</ul>
        )
      );
      continue;
    }

    // 段落
    const buf: string[] = [];
    while (
      i < lines.length &&
      lines[i].trim() &&
      !/^(#{1,3}\s|```|>|\s*---+\s*$|\s*([-*]|\d+\.)\s+)/.test(lines[i])
    ) {
      buf.push(lines[i]);
      i++;
    }
    const pk = k++;
    out.push(<p key={pk}>{renderInline(buf.join(' '), `p${pk}`)}</p>);
  }

  return out.map((n, idx) => <Fragment key={idx}>{n}</Fragment>);
}
