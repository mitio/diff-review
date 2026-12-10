export type Segment = { text: string } | { code: string; info: string };

const OPEN = /^( {0,3})(`{3,}|~{3,})(.*)$/;

/** Splits Markdown into prose and fenced code blocks (CommonMark fences; an unclosed fence runs to the end). */
export function splitFences(md: string): Segment[] {
  const out: Segment[] = [];
  const lines = md.split('\n');
  let text: string[] = [];
  const flush = () => {
    if (text.length) out.push({ text: text.join('\n') });
    text = [];
  };
  for (let i = 0; i < lines.length; i++) {
    const m = OPEN.exec(lines[i]);
    if (!m || (m[2][0] === '`' && m[3].includes('`'))) {
      text.push(lines[i]);
      continue;
    }
    flush();
    const [, indent, fence, info] = m;
    const close = new RegExp(`^ {0,3}${fence[0] === '`' ? '`' : '~'}{${fence.length},} *$`);
    const code: string[] = [];
    for (i++; i < lines.length && !close.test(lines[i]); i++) code.push(lines[i].replace(new RegExp(`^ {0,${indent.length}}`), ''));
    out.push({ code: code.join('\n'), info: info.trim() });
  }
  flush();
  return out;
}

const escapeHtml = (s: string) => s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;');

/** The lines a suggestion replaces, and the first one's number in the new file. */
export interface SuggestTarget { lines: string[]; start: number }

/** GitHub's markup for a suggested change, so one stylesheet serves both. */
function suggestionHtml(code: string, target: SuggestTarget | undefined): string {
  const row = (kind: 'deletion' | 'addition', n: number, text: string) =>
    `<tr><td class="blob-num blob-num-${kind}" data-line-number="${n}"></td><td class="blob-code-inner blob-code-${kind}">${escapeHtml(text)}</td></tr>`;
  const rows = [
    ...(target?.lines ?? []).map((t, i) => row('deletion', target!.start + i, t)),
    ...(code ? code.split('\n') : []).map((t, i) => row('addition', (target?.start ?? 1) + i, t)),
  ];
  return `<div class="js-suggested-changes-blob" data-plain=""><div class="border-bottom">Suggested change</div><div class="blob-wrapper"><table><tbody>${rows.join('')}</tbody></table></div></div>`;
}

/** A raw Markdown body as HTML: prose stays text, fences become `<pre lang>` blocks for the highlighter. */
export function plainBodyHtml(md: string, target?: SuggestTarget): string {
  return splitFences(md)
    .map(s => ('code' in s
      ? s.info.split(/\s/)[0] === 'suggestion'
        ? suggestionHtml(s.code, target)
        : `<pre${s.info ? ` lang="${escapeHtml(s.info.split(/\s/)[0])}"` : ''}><code>${escapeHtml(s.code)}</code></pre>`
      : `<span>${escapeHtml(s.text)}</span>`))
    .join('');
}

/** A ```suggestion block replacing the commented lines with `lines`; the fence outgrows any backtick run inside. */
export function suggestionFence(lines: string[]): string {
  const longest = Math.max(2, ...lines.map(l => Math.max(0, ...(l.match(/`+/g) ?? []).map(m => m.length))));
  const fence = '`'.repeat(longest + 1);
  return `${fence}suggestion\n${lines.join('\n')}\n${fence}`;
}

/** A body for a one-line preview: suggestion blocks become a label. */
export function previewText(md: string): string {
  return splitFences(md).map(s => ('code' in s ? (s.info.startsWith('suggestion') ? '[suggested change]' : s.code) : s.text)).join(' ');
}
