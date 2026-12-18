import { describe, expect, it } from 'vitest';
import type { Comment, LocalThread, ReviewDoc, Thread } from '../types.ts';
import { exportContext, exportConversationItem, exportMarkdown, exportPending, sourceLine } from './export.ts';

const thread = (overrides: Partial<LocalThread> = {}): LocalThread => ({
  id: 't', path: 'x.ts', subjectType: 'LINE', side: 'RIGHT', line: 5, startSide: null, startLine: null,
  quote: [], outdated: false, resolved: false, comments: [{ id: 'c', body: 'Check this', createdAt: '' }], ...overrides,
});
const doc = (threads: LocalThread[]): ReviewDoc => ({ key: 'k', ref: { kind: 'paste', id: 'a' }, title: 'Title', version: 1, updatedAt: '', viewed: {}, threads });
describe('Markdown export', () => {
  it('prints the exact empty review', () => {
    expect(exportMarkdown(doc([thread({ resolved: true }), thread({ comments: [] })]), { source: 'source' })).toBe('# Review: Title\n\nSource: source\n\nNo comments.\n');
  });
  it('orders paths, then file threads, then line and start line', () => {
    const output = exportMarkdown(doc([
      thread({ path: 'b', line: 8 }), thread({ path: 'a' }), thread({ path: 'z' }),
      thread({ path: 'b', subjectType: 'FILE' }), thread({ path: 'b', line: 3, startLine: 1 }),
    ]), { source: 's', order: ['b'] });
    expect([...output.matchAll(/^## (.*)$/gm)].map(m => m[1])).toEqual(['b', 'a', 'z']);
    expect([...output.matchAll(/^### (.*)$/gm)].map(m => m[1])).toEqual(['b (file)', 'b:1-3', 'b:8', 'a:5', 'z:5']);
  });
  it('renders sides, safe fences, gaps, flags and multiline replies', () => {
    const output = exportMarkdown(doc([thread({
      startLine: 2, startSide: 'LEFT', line: 5, outdated: true, resolved: true,
      quote: [{ kind: 'ctx', text: '```' }, { kind: 'del', text: 'old' }, { kind: 'gap', text: '' }, { kind: 'add', text: 'new' }],
      comments: [{ id: 'c', body: 'First', createdAt: '' }, { id: 'r', body: 'one\ntwo', createdAt: '' }],
    })]), { source: 's', includeResolved: true });
    expect(output).toBe('# Review: Title\n\nSource: s\n\n## x.ts\n\n### x.ts:2 (old)-5 (outdated: code changed since) (resolved)\n````typescript\n ```\n-old\n…\n+new\n````\nFirst\n\n> reply: one\n> two\n');
    expect(exportMarkdown(doc([thread({ side: 'LEFT' })]), { source: 's' })).toContain('### x.ts:5 (old)');
    expect(exportMarkdown(doc([thread({ side: 'LEFT', startSide: 'LEFT', startLine: 2 })]), { source: 's' })).toContain('### x.ts:2-5 (old)');
  });
});
it('describes each source reproducibly', () => {
  expect(sourceLine({ kind: 'local', repo: '/repo', range: '' })).toBe('uncommitted changes in `/repo`');
  expect(sourceLine({ kind: 'local', repo: '/repo', range: 'HEAD^!' })).toBe('commit `HEAD` in `/repo`');
  expect(sourceLine({ kind: 'local', repo: '/repo', range: 'a..b' })).toBe('`git diff a..b` in `/repo`');
  expect(sourceLine({ kind: 'paste', id: 'a' })).toBe('a pasted diff');
  expect(sourceLine({ kind: 'commit', owner: 'o', repo: 'r', sha: 'abcdef0' })).toBe('https://github.com/o/r/commit/abcdef0');
});
it('handles quotes containing many separate backtick runs', () => {
  const quote = '` '.repeat(150000);
  expect(exportMarkdown(doc([thread({ quote: [{ kind: 'ctx', text: quote }] })]), { source: 's' })).toContain('```typescript\n ' + quote + '\n```');
});

describe('pending export', () => {
  const comment = (body: string, state = 'PENDING', login = 'me'): Comment => ({
    id: body, body, bodyHTML: '', createdAt: '', author: { login, avatarUrl: '' }, state, url: '', viewerCanUpdate: true, viewerCanDelete: true,
  });
  const prThread = (o: Partial<Thread>): Thread => ({
    id: 't', path: 'a.rb', line: 5, startLine: null, originalLine: 5, side: 'RIGHT', startSide: null, isResolved: false, isOutdated: false,
    subjectType: 'LINE', viewerCanResolve: true, viewerCanUnresolve: false, viewerCanReply: true, comments: [], ...o,
  });

  it('prints only threads with pending comments, with code and earlier replies', () => {
    const md = exportPending({
      title: 'T', source: 'https://github.com/o/r/pull/1', order: ['b.rb', 'a.rb'], summary: ' Looks good \n',
      threads: [
        prThread({ id: '1', comments: [comment('done', 'SUBMITTED')] }),
        prThread({ id: '2', startLine: 4, comments: [comment('Why?\nReally', 'SUBMITTED', 'ann'), comment('Rename it')] }),
        prThread({ id: '3', path: 'b.rb', subjectType: 'FILE', line: null, comments: [comment('Split this file')] }),
      ],
      quoteOf: t => (t.id === '2' ? [{ kind: 'ctx', text: 'x = 1' }, { kind: 'add', text: 'y = 2' }] : []),
    });
    expect(md).toBe([
      '# Pending review: T', 'Source: https://github.com/o/r/pull/1', '## Review summary\n\nLooks good',
      '## b.rb', '### b.rb (file)\n\n**New comment:**\n\nSplit this file',
      '## a.rb', '### a.rb:4-5\n```ruby\n x = 1\n+y = 2\n```\n\n> **@ann:** Why?\n> Really\n\n**New comment:**\n\nRename it',
    ].join('\n\n') + '\n');
  });

  it('marks outdated threads at their original line', () => {
    const md = exportPending({
      title: 'T', source: 's', threads: [prThread({ line: null, originalLine: 9, isOutdated: true, comments: [comment('x')] })], quoteOf: () => [],
    });
    expect(md).toContain('### a.rb:9 (outdated: code changed since)');
  });

  it('copies threads in context, marking the comment in question', () => {
    const threads = [
      prThread({ id: '1', startLine: 4, comments: [comment('Why?\nReally', 'SUBMITTED', 'ann'), comment('Because', 'SUBMITTED'), comment('Rename it')] }),
      prThread({ id: '2', path: 'b.rb', subjectType: 'FILE', line: null, isResolved: true, comments: [comment('Split', 'SUBMITTED', 'bob')] }),
    ];
    const quoteOf = (t: Thread) => (t.id === '1' ? [{ kind: 'add' as const, text: 'y = 2' }] : []);
    expect(exportContext({ title: 'T', source: 's', threads: threads.slice(0, 1), quoteOf, focus: 'Because' })).toBe([
      '# Review: T', 'Source: s', '## a.rb',
      '### a.rb:4-5\n```ruby\n+y = 2\n```\n\n> **@ann:** Why?\n> Really\n\n**@me, the comment in question:**\n\nBecause\n\n> **@me (pending):** Rename it',
    ].join('\n\n') + '\n');
    const all = exportContext({ title: 'T', source: 's', order: ['b.rb'], threads, quoteOf });
    expect([...all.matchAll(/^#{2,3} (.*)$/gm)].map(m => m[1])).toEqual(['b.rb', 'b.rb (file) (resolved)', 'a.rb', 'a.rb:4-5']);
    expect(all).not.toContain('in question');
  });
});

it('copies a conversation comment with its PR', () => {
  expect(exportConversationItem({ title: 'T', source: 's', label: 'Comment', author: null, body: ' Hi \n' }))
    .toBe('# Review: T\n\nSource: s\n\n## Comment by @ghost\n\nHi\n');
});
