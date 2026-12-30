import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import type { PrData, Thread } from '../types.ts';

const gh = vi.hoisted(() => ({
  loadPr: vi.fn(), currentOids: vi.fn(), setViewed: vi.fn(), refreshPr: vi.fn(), fetchBlobs: vi.fn(),
  fetchPatches: vi.fn(), ensurePendingReview: vi.fn(), addThread: vi.fn(), replyThread: vi.fn(),
  updateComment: vi.fn(), deleteComment: vi.fn(), resolveThread: vi.fn(), submitReview: vi.fn(), discardReview: vi.fn(),
  fetchChecks: vi.fn(), fetchConversation: vi.fn(), addIssueComment: vi.fn(), updateIssueComment: vi.fn(), deleteIssueComment: vi.fn(),
  setReaction: vi.fn(),
}));
vi.mock('../lib/github.ts', () => gh);
vi.mock('../lib/cache.ts', () => ({ getPr: async () => null, putPr: async () => {} }));
const lr = vi.hoisted(() => ({ opens: 0, adds: 0, loadSource: vi.fn(), fetchLocalBlobs: vi.fn(), contentOid: vi.fn() }));
vi.mock('../lib/sources.ts', () => ({
  loadSource: lr.loadSource, fetchLocalBlobs: lr.fetchLocalBlobs, contentOid: lr.contentOid, listFiles: async () => ({ paths: [], truncated: false }),
}));
vi.mock('../lib/localstate.ts', () => ({
  LocalReview: class {
    key: string;
    constructor(key: string) { this.key = key; }
    static async open(ref: { repo: string; range: string }) { lr.opens++; return new this(`local:${ref.repo}:${ref.range}`); }
    doc() { return { threads: [], viewed: {} }; }
    onReplace() { return () => {}; }
    setTitle() {}
    async reload() { return false; }
    async addThread() { lr.adds++; return {}; }
  },
  toThreads: () => [],
  viewedStates: () => ({}),
}));

import { listRecent } from '../lib/recent.ts';
import { closeOpened, createThread, expand, expandedAll, exportPendingPr, load, markViewed, openComposer, openPaths, postComment, refresh, removeComment, setExpandedAll, setFolds, toggleReaction, toggleWhitespace, useStore } from './store.ts';

const mem = new Map<string, string>();
globalThis.localStorage = {
  getItem: k => mem.get(k) ?? null, setItem: (k, v) => void mem.set(k, v), removeItem: k => void mem.delete(k),
  clear: () => mem.clear(), key: () => null, length: 0,
} as Storage;

const ref = { kind: 'pr' as const, owner: 'o', repo: 'r', number: 1 };
const thread = (id: string, path = 'a.ts', commentId = `${id}-c`): Thread => ({
  id, path, line: 1, startLine: null, originalLine: 1, side: 'RIGHT', startSide: null, isResolved: false,
  isOutdated: false, subjectType: 'LINE', viewerCanResolve: true, viewerCanUnresolve: false, viewerCanReply: true,
  comments: [{ id: commentId, body: 'x', bodyHTML: '', createdAt: '', author: null, state: 'PENDING', url: '', viewerCanUpdate: true, viewerCanDelete: true }],
});
const pr = (over: Partial<PrData> = {}): PrData => ({
  ref, id: 'PR', title: 't', url: '', state: 'OPEN', isDraft: false, author: null, viewer: { login: 'me', avatarUrl: '' },
  baseRefName: 'main', headRefName: 'x', baseOid: 'b', headOid: 'h', mergeBaseOid: 'm', additions: 1, deletions: 0,
  changedFiles: 2, pendingReviewId: null, threads: [],
  files: [
    { path: 'a.ts', status: 'added', additions: 1, deletions: 0, patch: '@@ -0,0 +1 @@\n+a', viewed: 'UNVIEWED' },
    { path: 'constructor', status: 'added', additions: 1, deletions: 0, patch: '@@ -0,0 +1 @@\n+c', viewed: 'UNVIEWED' },
  ],
  ...over,
});
const deferred = <T,>() => {
  let resolve!: (v: T) => void, reject!: (e: unknown) => void;
  const promise = new Promise<T>((a, b) => { resolve = a; reject = b; });
  return { promise, resolve, reject };
};
const flush = () => vi.advanceTimersByTimeAsync(1);

beforeEach(async () => {
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
  for (const f of Object.values(gh)) f.mockReset();
  lr.fetchLocalBlobs.mockReset().mockResolvedValue(new Map());
  lr.contentOid.mockReset().mockReturnValue(null);
  gh.currentOids.mockResolvedValue({ baseOid: 'b', headOid: 'h' });
  gh.fetchBlobs.mockResolvedValue(new Map());
  gh.ensurePendingReview.mockResolvedValue('R');
  gh.fetchChecks.mockReturnValue(new Promise(() => {}));
  gh.fetchConversation.mockReturnValue(new Promise(() => {}));
});
afterEach(() => vi.useRealTimers());

async function loaded(p = pr()) {
  gh.loadPr.mockResolvedValue(p);
  await load(ref);
}

test('paths that shadow Object.prototype keys load and track state', async () => {
  await loaded(pr({ threads: [thread('t1', 'constructor')] }));
  const s = useStore.getState();
  expect(s.error).toBeNull();
  expect(s.threadsByPath['constructor']).toHaveLength(1);
  expect(s.collapsed['constructor']).toBeUndefined();
});

test('toggling back within the debounce sends nothing', async () => {
  await loaded();
  markViewed(['a.ts'], true);
  markViewed(['a.ts'], false);
  await vi.advanceTimersByTimeAsync(200);
  expect(gh.setViewed).not.toHaveBeenCalled();
  expect(useStore.getState().viewed['a.ts']).toBe('UNVIEWED');
});

test('a failed write rolls back to the GitHub-confirmed state', async () => {
  await loaded();
  gh.setViewed.mockResolvedValue([{ path: 'a.ts', ok: false }]);
  markViewed(['a.ts'], true);
  await vi.advanceTimersByTimeAsync(200);
  await flush();
  expect(useStore.getState().viewed['a.ts']).toBe('UNVIEWED');
});

test('a second toggle waits for the in-flight write of the same path', async () => {
  await loaded();
  const first = deferred<Array<{ path: string; ok: boolean }>>();
  gh.setViewed.mockReturnValueOnce(first.promise).mockResolvedValueOnce([{ path: 'a.ts', ok: true }]);
  markViewed(['a.ts'], true);
  await vi.advanceTimersByTimeAsync(200);
  markViewed(['a.ts'], false);
  await vi.advanceTimersByTimeAsync(200);
  expect(gh.setViewed).toHaveBeenCalledTimes(1);
  first.resolve([{ path: 'a.ts', ok: true }]);
  await flush();
  await vi.advanceTimersByTimeAsync(200);
  expect(gh.setViewed).toHaveBeenCalledTimes(2);
  expect(gh.setViewed.mock.calls[1][1]).toEqual([{ path: 'a.ts', viewed: false }]);
  expect(useStore.getState().viewed['a.ts']).toBe('UNVIEWED');
});

test('a refresh that raced a comment write does not drop the new thread', async () => {
  await loaded();
  const add = deferred<Thread>();
  gh.addThread.mockReturnValue(add.promise);
  const refreshed = deferred<unknown>();
  gh.refreshPr.mockReturnValue(refreshed.promise);
  const creating = createThread({ path: 'a.ts', body: 'hi', subjectType: 'LINE', line: 1, side: 'RIGHT' });
  const r = refresh();
  await flush();
  add.resolve(thread('T'));
  await creating;
  refreshed.resolve({ changed: false, threads: [], viewed: {}, pendingReviewId: null });
  await r;
  const s = useStore.getState();
  expect(s.threads.map(t => t.id)).toEqual(['T']);
  expect(s.pendingReviewId).toBe('R');
});

test('a temp thread is not duplicated when a refresh already brought in the real one', async () => {
  await loaded();
  const add = deferred<Thread>();
  gh.addThread.mockReturnValue(add.promise);
  const creating = createThread({ path: 'a.ts', body: 'hi', subjectType: 'LINE', line: 1, side: 'RIGHT' });
  await flush();
  useStore.setState(s => ({ threads: [...s.threads, thread('T')] }));
  add.resolve(thread('T'));
  await creating;
  expect(useStore.getState().threads.map(t => t.id)).toEqual(['T']);
});

test('a failed delete restores only that comment', async () => {
  await loaded(pr({ threads: [thread('A')] }));
  const del = deferred<void>();
  gh.deleteComment.mockReturnValue(del.promise);
  const removing = removeComment('A-c');
  useStore.setState(s => ({ threads: [...s.threads, thread('B')] }));
  del.reject(new Error('nope'));
  await removing;
  expect(useStore.getState().threads.map(t => t.id).sort()).toEqual(['A', 'B']);
});

test('a refresh that predates a successful viewed write does not reset the confirmed state', async () => {
  await loaded();
  const refreshed = deferred<unknown>();
  gh.refreshPr.mockReturnValue(refreshed.promise);
  gh.setViewed.mockResolvedValue([{ path: 'a.ts', ok: true }]);
  const r = refresh();
  markViewed(['a.ts'], true);
  await vi.advanceTimersByTimeAsync(200);
  refreshed.resolve({ changed: false, threads: [], viewed: { 'a.ts': 'UNVIEWED' }, pendingReviewId: null });
  await r;
  expect(useStore.getState().viewed['a.ts']).toBe('VIEWED');
  markViewed(['a.ts'], false);
  await vi.advanceTimersByTimeAsync(200);
  expect(gh.setViewed).toHaveBeenLastCalledWith('PR', [{ path: 'a.ts', viewed: false }]);
});

test('reloading the same PR sends a queued viewed toggle instead of dropping it', async () => {
  await loaded();
  gh.setViewed.mockResolvedValue([{ path: 'a.ts', ok: true }]);
  markViewed(['a.ts'], true);
  await loaded(pr({ files: pr().files.map(f => ({ ...f, viewed: 'UNVIEWED' as const })) }));
  await vi.advanceTimersByTimeAsync(200);
  expect(gh.setViewed).toHaveBeenCalledWith('PR', [{ path: 'a.ts', viewed: true }]);
  expect(useStore.getState().viewed['a.ts']).toBe('VIEWED');
});

test('a refresh started before a newer load is dropped', async () => {
  await loaded(pr({ threads: [thread('A')] }));
  const refreshed = deferred<unknown>();
  gh.refreshPr.mockReturnValue(refreshed.promise);
  const r = refresh();
  await loaded(pr({ threads: [thread('A'), thread('B')] }));
  refreshed.resolve({ changed: false, threads: [thread('A')], viewed: {}, pendingReviewId: null });
  await r;
  expect(useStore.getState().threads.map(t => t.id)).toEqual(['A', 'B']);
});

test('a snapshot of a new head replaces threads even while a write is in flight, then reconciles', async () => {

  await loaded(pr({ threads: [thread('A')] }));
  const resolving = deferred<void>();
  gh.resolveThread.mockReturnValue(resolving.promise);
  const { setResolved } = await import('./store.ts');
  const w = setResolved('A', true);
  const moved = { ...thread('A'), line: 9 };
  gh.currentOids.mockResolvedValue({ baseOid: 'b', headOid: 'h2' });
  gh.refreshPr.mockResolvedValue({ changed: false, threads: [moved], viewed: {}, pendingReviewId: null });
  await loaded(pr({ headOid: 'h2', threads: [moved] }));
  expect(useStore.getState().threads[0].line).toBe(9);
  resolving.resolve();
  await w;
  await vi.advanceTimersByTimeAsync(400);
  expect(gh.refreshPr).toHaveBeenCalled();
});

test('a refresh requested while another runs is not lost', async () => {
  await loaded();
  const first = deferred<unknown>();
  gh.refreshPr.mockReturnValueOnce(first.promise).mockResolvedValue({ changed: false, threads: [], viewed: {}, pendingReviewId: null });
  const r = refresh();
  void refresh();
  first.resolve({ changed: false, threads: [], viewed: {}, pendingReviewId: null });
  await r;
  await vi.advanceTimersByTimeAsync(10);
  expect(gh.refreshPr).toHaveBeenCalledTimes(2);
});

test('a refresh from before a reload cannot mark the reloaded PR stale', async () => {
  await loaded();
  const old = deferred<unknown>();
  gh.refreshPr.mockReturnValue(old.promise);
  const r = refresh();
  const fresh = deferred<PrData>();
  gh.loadPr.mockReturnValue(fresh.promise);
  const reloading = load(ref);
  old.resolve({ changed: true, baseOid: 'b', headOid: 'h2' });
  await r;
  gh.currentOids.mockResolvedValue({ baseOid: 'b', headOid: 'h2' });
  fresh.resolve(pr({ headOid: 'h2' }));
  await reloading;
  expect(useStore.getState().stale).toBe(false);
});

test('a new revision on reload overrides a viewed mark that completed during the reload', async () => {
  await loaded();
  const write = deferred<Array<{ path: string; ok: boolean }>>();
  gh.setViewed.mockReturnValue(write.promise);
  markViewed(['a.ts'], true);
  await vi.advanceTimersByTimeAsync(200);
  const fresh = deferred<PrData>();
  gh.loadPr.mockReturnValue(fresh.promise);
  gh.currentOids.mockResolvedValue({ baseOid: 'b', headOid: 'h2' });
  const reloading = load(ref);
  write.resolve([{ path: 'a.ts', ok: true }]);
  await flush();
  fresh.resolve(pr({ headOid: 'h2', files: pr().files.map(f => (f.path === 'a.ts' ? { ...f, viewed: 'DISMISSED' as const } : f)) }));
  await reloading;
  expect(useStore.getState().viewed['a.ts']).toBe('DISMISSED');
});

const ref2 = { kind: 'pr' as const, owner: 'o', repo: 'r', number: 2 };
const conv = (body: string) => ({ body, bodyHTML: '', createdAt: '', comments: [], reviews: [], truncated: false });

test('a pending review created for one PR is not installed on the next', async () => {
  await loaded();
  const created = deferred<string>();
  gh.ensurePendingReview.mockReturnValueOnce(created.promise);
  gh.addThread.mockResolvedValue(thread('real'));
  const done = createThread({ path: 'a.ts', body: 'hi', subjectType: 'LINE', line: 1, side: 'RIGHT' });
  gh.loadPr.mockResolvedValue(pr({ ref: ref2, id: 'PR2' }));
  await load(ref2);
  created.resolve('R-of-PR1');
  await done;
  const s = useStore.getState();
  expect(s.ref).toEqual(ref2);
  expect(s.pendingReviewId).toBeNull();
  expect(s.threads).toEqual([]);
});

test('A -> B -> A keeps the viewed write that is still in flight', async () => {
  await loaded();
  const write = deferred<Array<{ path: string; ok: boolean }>>();
  gh.setViewed.mockReturnValueOnce(write.promise);
  markViewed(['a.ts'], true);
  await vi.advanceTimersByTimeAsync(200);
  expect(gh.setViewed).toHaveBeenCalledTimes(1);
  gh.loadPr.mockResolvedValue(pr({ ref: ref2, id: 'PR2' }));
  await load(ref2);
  gh.loadPr.mockResolvedValue(pr());
  await load(ref);
  expect(useStore.getState().viewed['a.ts']).toBe('VIEWED');
  // a second toggle still waits for the first request
  markViewed(['a.ts'], false);
  await vi.advanceTimersByTimeAsync(200);
  expect(gh.setViewed).toHaveBeenCalledTimes(1);
  gh.setViewed.mockResolvedValue([{ path: 'a.ts', ok: true }]);
  write.resolve([{ path: 'a.ts', ok: true }]);
  await vi.advanceTimersByTimeAsync(200);
  expect(gh.setViewed).toHaveBeenCalledTimes(2);
  expect(gh.setViewed.mock.calls[1][1]).toEqual([{ path: 'a.ts', viewed: false }]);
});

test("a conversation fetched for the previous PR is dropped", async () => {
  const slow = deferred<ReturnType<typeof conv>>();
  gh.fetchConversation.mockReturnValueOnce(slow.promise).mockResolvedValueOnce(conv('B'));
  await loaded();
  gh.loadPr.mockResolvedValue(pr({ ref: ref2, id: 'PR2' }));
  await load(ref2);
  await flush();
  slow.resolve(conv('A'));
  await flush();
  expect(useStore.getState().conv?.body).toBe('B');
});

test('a conversation fetch that a finished write made stale is retried', async () => {
  const bFirst = deferred<ReturnType<typeof conv>>();
  gh.fetchConversation.mockResolvedValueOnce(conv('A')).mockReturnValueOnce(bFirst.promise).mockResolvedValueOnce(conv('B2'));
  await loaded();
  await flush();
  expect(useStore.getState().conv?.body).toBe('A');
  const write = deferred<unknown>();
  gh.addIssueComment.mockReturnValueOnce(write.promise);
  const posting = postComment('hi');
  gh.loadPr.mockResolvedValue(pr({ ref: ref2, id: 'PR2' }));
  await load(ref2);
  write.resolve({ id: 'IC', body: 'hi', bodyHTML: '', createdAt: '', author: null, url: '', viewerCanUpdate: true, viewerCanDelete: true });
  await posting;
  bFirst.resolve(conv('B1'));
  await flush();
  await flush();
  expect(useStore.getState().conv?.body).toBe('B2');
});

test("a failed viewed write corrects the recent count of a PR that is no longer open", async () => {
  mem.clear();
  await loaded();
  const write = deferred<Array<{ path: string; ok: boolean }>>();
  gh.setViewed.mockReturnValueOnce(write.promise);
  markViewed(['a.ts'], true);
  await vi.advanceTimersByTimeAsync(160);
  gh.loadPr.mockResolvedValue(pr({ ref: ref2, id: 'PR2' }));
  await load(ref2);
  write.resolve([{ path: 'a.ts', ok: false }]);
  await vi.advanceTimersByTimeAsync(400);
  expect(listRecent().find(e => e.ref.kind === 'pr' && e.ref.number === 1)?.viewed).toBe(0);
});

test('leaving a local review and coming back keeps one writer for it', async () => {
  const localRef = { kind: 'local' as const, repo: '/r', range: '' };
  lr.loadSource.mockImplementation(async (r: unknown) => pr({ ref: r as PrData['ref'], id: 'local:/r:' }));
  lr.opens = 0;
  await load(localRef);
  await flush();
  expect(await createThread({ path: 'a.ts', body: 'x', subjectType: 'FILE' })).toBe(true);
  await loaded(pr({ ref: ref2, id: 'PR2' }));
  await load(localRef);
  await flush();
  expect(await createThread({ path: 'a.ts', body: 'y', subjectType: 'FILE' })).toBe(true);
  expect(lr.opens).toBe(1);
  expect(lr.adds).toBe(2);
});

test('a local refresh that changes the diff closes open line comments, keeps file comments', async () => {
  const localRef = { kind: 'local' as const, repo: '/r2', range: '' };
  lr.loadSource.mockImplementation(async (r: unknown) => pr({ ref: r as PrData['ref'], id: 'local:/r2:', headOid: 'worktree:1' }));
  await load(localRef);
  await flush();
  openComposer('a.ts', { kind: 'line', a: { side: 'RIGHT', line: 1 }, b: { side: 'RIGHT', line: 1 } });
  openComposer('constructor', { kind: 'file' });
  lr.loadSource.mockImplementation(async (r: unknown) => pr({ ref: r as PrData['ref'], id: 'local:/r2:', headOid: 'worktree:2' }));
  await refresh(true);
  await flush();
  expect(useStore.getState().pr?.headOid).toBe('worktree:2');
  expect(Object.keys(useStore.getState().composers)).toEqual(['constructor']);
});

test('a local refresh started before a newer load finished does not install its older diff', async () => {
  const localRef = { kind: 'local' as const, repo: '/r3', range: '' };
  lr.loadSource.mockImplementation(async (r: unknown) => pr({ ref: r as PrData['ref'], id: 'local:/r3:', headOid: 'worktree:1' }));
  await load(localRef);
  await flush();
  const old = deferred<PrData>();
  lr.loadSource.mockReturnValueOnce(old.promise);
  const refreshing = refresh();
  lr.loadSource.mockImplementation(async (r: unknown) => pr({ ref: r as PrData['ref'], id: 'local:/r3:', headOid: 'worktree:3' }));
  await load(localRef);
  await flush();
  old.resolve(pr({ ref: localRef, id: 'local:/r3:', headOid: 'worktree:2' }));
  await refreshing;
  await flush();
  expect(useStore.getState().pr?.headOid).toBe('worktree:3');
});

const OID = 'c'.repeat(40);
const blobOf = (text: string) => ({ text, binary: false, truncated: false, missing: false });

test("a copy's unchanged source can be opened; a rename's old path cannot", async () => {
  const localRef = { kind: 'local' as const, repo: '/r4', range: '' };
  lr.contentOid.mockReturnValue(OID);
  lr.loadSource.mockImplementation(async (r: unknown) => pr({
    ref: r as PrData['ref'], id: 'local:/r4:', headOid: 'worktree:1', files: [
      { path: 'copy.ts', previousPath: 'src.ts', status: 'copied', additions: 0, deletions: 0, viewed: 'UNVIEWED' },
      { path: 'new.ts', previousPath: 'old.ts', status: 'renamed', additions: 0, deletions: 0, viewed: 'UNVIEWED' },
    ],
  }));
  await load(localRef);
  await flush();
  openPaths(['src.ts', 'old.ts', 'copy.ts']);
  expect(useStore.getState().opened).toEqual(['src.ts']);
});

test('closing an opened file drops its open comment box', async () => {
  const localRef = { kind: 'local' as const, repo: '/r5', range: '' };
  lr.contentOid.mockReturnValue(OID);
  lr.loadSource.mockImplementation(async (r: unknown) => pr({ ref: r as PrData['ref'], id: 'local:/r5:', headOid: 'worktree:1' }));
  await load(localRef);
  await flush();
  openPaths(['x.ts']);
  openComposer('x.ts', { kind: 'line', a: { side: 'RIGHT', line: 1 }, b: { side: 'RIGHT', line: 1 } });
  closeOpened('x.ts');
  expect(useStore.getState().composers['x.ts']).toBeUndefined();
});

test("a file fetch from a review left behind cannot overwrite the next review's contents", async () => {
  lr.contentOid.mockReturnValue(OID);
  lr.loadSource.mockImplementation(async (r: unknown) => pr({ ref: r as PrData['ref'], headOid: 'worktree:1' }));
  await load({ kind: 'local', repo: '/r6', range: '' });
  await flush();
  const old = deferred<Map<string, unknown>>();
  lr.fetchLocalBlobs.mockReturnValueOnce(old.promise);
  openPaths(['x.ts']);
  await load({ kind: 'local', repo: '/r7', range: '' });
  await flush();
  lr.fetchLocalBlobs.mockResolvedValueOnce(new Map([[`${OID}:x.ts`, blobOf('new')]]));
  openPaths(['x.ts']);
  await flush();
  old.reject(new Error('gone'));
  await flush();
  expect(useStore.getState().blobs['x.ts']).toEqual(blobOf('new'));
});

test('expanding all lines toggles per file', () => {
  expand('a', 3, 5);
  setExpandedAll(['a', 'b'], true);
  expect(expandedAll(useStore.getState(), 'a') && expandedAll(useStore.getState(), 'b')).toBe(true);
  setExpandedAll(['a'], false);
  expect(useStore.getState().expansions.a).toBeUndefined();
  expect(expandedAll(useStore.getState(), 'b')).toBe(true);
});

test('ignoring whitespace is remembered, and drops state kept by row index', () => {
  setExpandedAll(['b'], true);
  setExpandedAll(['a'], false);
  expand('a', 3, 5);
  setFolds('a', { 4: true });
  toggleWhitespace();
  const s = useStore.getState();
  expect(s.settings.ignoreWhitespace).toBe(true);
  expect(JSON.parse(mem.get('ghr:settings')!).ignoreWhitespace).toBe(true);
  expect(s.expansions.a).toBeUndefined();
  expect(expandedAll(s, 'b')).toBe(true);
  expect(s.folds.a).toBeUndefined();
  toggleWhitespace();
  expect(useStore.getState().settings.ignoreWhitespace).toBe(false);
});

test('a reaction shows at once, settles on GitHub\'s counts, and reverts on failure', async () => {
  const t = thread('T');
  t.comments[0] = { ...t.comments[0], state: 'SUBMITTED', reactions: [{ content: 'HEART', count: 1, viewerHasReacted: false }], canReact: true };
  await loaded(pr({ threads: [t] }));
  const reactions = () => useStore.getState().threads[0].comments[0].reactions;

  const ok = deferred<unknown>();
  gh.setReaction.mockReturnValueOnce(ok.promise);
  const p1 = toggleReaction('T-c', 'HEART');
  expect(reactions()).toEqual([{ content: 'HEART', count: 2, viewerHasReacted: true }]);
  expect(gh.setReaction).toHaveBeenCalledWith('T-c', 'HEART', true);
  ok.resolve([{ content: 'HEART', count: 5, viewerHasReacted: true }]);
  await p1;
  expect(reactions()).toEqual([{ content: 'HEART', count: 5, viewerHasReacted: true }]);

  gh.setReaction.mockRejectedValueOnce(new Error('nope'));
  await toggleReaction('T-c', 'EYES');
  expect(reactions()).toEqual([{ content: 'HEART', count: 5, viewerHasReacted: true }]);
  expect(useStore.getState().toasts.at(-1)?.text).toContain('Reaction failed');
});

test('pending export quotes the commented lines of a modified file', async () => {
  const patch = '@@ -1,3 +1,3 @@\n a\n-b\n+B\n c';
  await loaded(pr({ files: [{ path: 'm.rb', status: 'modified', additions: 1, deletions: 1, patch, viewed: 'UNVIEWED' }] }));
  useStore.setState({ threads: [{ ...thread('T', 'm.rb'), startLine: 1, line: 2 }, { ...thread('U', 'm.rb'), line: 2, side: 'LEFT' }] });
  const md = exportPendingPr('')!;
  expect(md).toContain('### m.rb:1-2\n```ruby\n a\n-b\n+B\n```');
  expect(md).toContain('### m.rb:2 (old)\n```ruby\n-b\n```');
});
