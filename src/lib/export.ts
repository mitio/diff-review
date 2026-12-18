import type { Comment, LocalThread, QuoteLine, ReviewDoc, ReviewRef, Thread, User } from '../types.ts';
import { githubUrl } from './refs.ts';
import { languageOf } from './languages.ts';

export function sourceLine(ref: ReviewRef): string {
  if (ref.kind === 'paste') return 'a pasted diff';
  if (ref.kind !== 'local') return githubUrl(ref)!;
  if (!ref.range) return `uncommitted changes in \`${ref.repo}\``;
  if (ref.range.endsWith('^!')) return `commit \`${ref.range.slice(0, -2)}\` in \`${ref.repo}\``;
  return `\`git diff ${ref.range}\` in \`${ref.repo}\``;
}

type Where = Pick<LocalThread, 'path' | 'subjectType' | 'side' | 'line' | 'startSide' | 'startLine' | 'outdated' | 'resolved'>;

function heading(t: Where): string {
  let anchor = `${t.path} (file)`;
  if (t.subjectType !== 'FILE') {
    const start = t.startLine;
    const mixed = start !== null && t.startSide !== null && t.startSide !== t.side;
    anchor = `${t.path}:`;
    if (start !== null) anchor += `${start}${mixed && t.startSide === 'LEFT' ? ' (old)' : ''}-`;
    anchor += `${t.line ?? 0}`;
    if (t.side === 'LEFT') anchor += ' (old)';
  }
  if (t.outdated) anchor += ' (outdated: code changed since)';
  if (t.resolved) anchor += ' (resolved)';
  return `### ${anchor}`;
}

function codeBlock(path: string, lines: QuoteLine[]): string {
  if (!lines.length) return '';
  const quote = lines.map(q => q.kind === 'gap' ? '…' : ({ ctx: ' ', del: '-', add: '+' }[q.kind]) + q.text).join('\n');
  let longest = 0;
  for (const match of quote.matchAll(/`+/g)) longest = Math.max(longest, match[0].length);
  const fence = '`'.repeat(Math.max(3, longest + 1));
  return `${fence}${languageOf(path) ?? ''}\n${quote}\n${fence}\n`;
}

const sortPaths = (paths: string[], order: string[] = []) => {
  const at = new Map<string, number>();
  for (const path of order) if (!at.has(path)) at.set(path, at.size);
  return paths.sort((a, b) => (at.get(a) ?? Infinity) - (at.get(b) ?? Infinity) || (a < b ? -1 : a > b ? 1 : 0));
};

type Quoter = (t: Thread) => QuoteLine[];

/** Per path: a `## path` block, then each thread's heading, code and comments. */
function threadBlocks(threads: Thread[], quoteOf: Quoter, comment: (c: Comment) => string, order?: string[]): string[] {
  const blocks: string[] = [];
  for (const path of sortPaths([...new Set(threads.map(t => t.path))], order)) {
    blocks.push(`## ${path}`);
    const entries = threads.filter(t => t.path === path).sort((a, b) =>
      Number(a.subjectType !== 'FILE') - Number(b.subjectType !== 'FILE') || (a.line ?? 0) - (b.line ?? 0) || (a.startLine ?? 0) - (b.startLine ?? 0));
    for (const t of entries) {
      const parts = [(heading({ ...t, line: t.line ?? t.originalLine, outdated: t.isOutdated, resolved: t.isResolved }) + '\n' + codeBlock(path, quoteOf(t))).trimEnd()];
      for (const c of t.comments) parts.push(comment(c));
      blocks.push(parts.join('\n\n'));
    }
  }
  return blocks;
}

const quoted = (c: Comment, note = '') => `> **@${c.author?.login ?? 'ghost'}${note}:** ` + c.body.split('\n').join('\n> ');

/** The viewer's unsubmitted PR review as Markdown: each pending comment with its code and the thread's earlier comments. */
export function exportPending(opts: {
  title: string; source: string; order?: string[]; summary?: string;
  threads: Thread[]; quoteOf: Quoter;
}): string {
  const threads = opts.threads.filter(t => t.comments.some(c => c.state === 'PENDING'));
  const blocks = [`# Pending review: ${opts.title}`, `Source: ${opts.source}`];
  if (opts.summary?.trim()) blocks.push(`## Review summary\n\n${opts.summary.trim()}`);
  blocks.push(...threadBlocks(threads, opts.quoteOf, c => (c.state === 'PENDING' ? `**New comment:**\n\n${c.body}` : quoted(c)), opts.order));
  if (!threads.length && !opts.summary?.trim()) blocks.push('No pending comments.');
  return blocks.join('\n\n') + '\n';
}

/** Threads with their code and every comment, to paste to an agent. `focus`: the id of the comment in question. */
export function exportContext(opts: {
  title: string; source: string; order?: string[]; threads: Thread[]; quoteOf: Quoter; focus?: string;
}): string {
  const blocks = [`# Review: ${opts.title}`, `Source: ${opts.source}`];
  blocks.push(...threadBlocks(opts.threads, opts.quoteOf, c => {
    const pending = c.state === 'PENDING' ? ' (pending)' : '';
    if (c.id !== opts.focus) return quoted(c, pending);
    return `**@${c.author?.login ?? 'ghost'}${pending}, the comment in question:**\n\n${c.body}`;
  }, opts.order));
  return blocks.join('\n\n') + '\n';
}

/** A PR-level comment (or the description) with the PR it's on. */
export function exportConversationItem(opts: { title: string; source: string; label: string; author: User | null; body: string }): string {
  return [`# Review: ${opts.title}`, `Source: ${opts.source}`, `## ${opts.label} by @${opts.author?.login ?? 'ghost'}`, opts.body.trim()].join('\n\n') + '\n';
}

export function exportMarkdown(doc: ReviewDoc, opts: { source: string; order?: string[]; includeResolved?: boolean }): string {
  const threads = doc.threads.filter(t => t.comments.length && (!t.resolved || opts.includeResolved));
  const blocks = [`# Review: ${doc.title}`, `Source: ${opts.source}`];
  if (!threads.length) return `${blocks.join('\n\n')}\n\nNo comments.\n`;
  for (const path of sortPaths([...new Set(threads.map(t => t.path))], opts.order)) {
    blocks.push(`## ${path}`);
    const entries = threads.filter(t => t.path === path).sort((a, b) =>
      Number(a.subjectType !== 'FILE') - Number(b.subjectType !== 'FILE') || (a.line ?? 0) - (b.line ?? 0) || (a.startLine ?? 0) - (b.startLine ?? 0));
    for (const t of entries) {
      let text = heading(t) + '\n' + codeBlock(path, t.quote);
      text += t.comments[0].body;
      for (const reply of t.comments.slice(1)) text += '\n\n> reply: ' + reply.body.split('\n').join('\n> ');
      blocks.push(text);
    }
  }
  return blocks.join('\n\n') + '\n';
}
