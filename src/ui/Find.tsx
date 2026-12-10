import { useEffect, useRef } from 'react';
import { create } from 'zustand';
import { findAll, MAX_MATCHES, type FindSource, type Match } from '../lib/find.ts';
import { Chevron } from './bits.tsx';
import { mainEl } from './nav.ts';
import { useStore } from './store.ts';

/**
 * Find in the diff. Chunks far from the viewport aren't in the DOM, so the browser's find misses them: this
 * searches the rows themselves, mounts the chunk of the match it goes to, and paints matches with CSS highlights.
 */

const sources = new Map<string, FindSource>();
let sourcesTimer = 0;

/** DiffBody publishes what it shows; the returned cleanup withdraws it. */
export function publishFind(path: string, src: FindSource) {
  sources.set(path, src);
  sourcesChanged();
  return () => {
    if (sources.get(path) === src) sources.delete(path);
    sourcesChanged();
  };
}

function sourcesChanged() {
  if (!useFind.getState().open) return;
  clearTimeout(sourcesTimer);
  sourcesTimer = window.setTimeout(() => search(false), 150);
}

interface FindState { open: boolean; query: string; matchCase: boolean; matches: Match[]; cur: number }
const useFind = create<FindState>(() => ({ open: false, query: '', matchCase: false, matches: [], cur: -1 }));

const fileEls = () => [...(mainEl()?.querySelectorAll<HTMLElement>('.file[data-path]') ?? [])];
const fileEl = (path: string) => mainEl()?.querySelector<HTMLElement>(`.file[data-path="${CSS.escape(path)}"]`) ?? null;
const cellsOf = (path: string, idx: number) => [...(fileEl(path)?.querySelectorAll<HTMLElement>(`td.code[data-idx="${idx}"]`) ?? [])];

/** Where a match is on screen now: its line if rendered, else its chunk's placeholder. */
function topOf(m: Match): number | null {
  const cell = cellsOf(m.path, m.idx)[0];
  if (cell) return cell.getBoundingClientRect().top;
  const k = sources.get(m.path)?.chunkOf.get(m.idx);
  const chunk = k == null ? null : fileEl(m.path)?.querySelector(`[data-chunk="${k}"]`);
  return chunk ? chunk.getBoundingClientRect().top : null;
}

/** Re-runs the search; `fresh` (a new query) starts at the first match below the top of the view. */
function search(fresh: boolean) {
  const { query, matchCase, matches: old, cur } = useFind.getState();
  const order = fileEls().map(el => el.dataset.path!);
  const matches = findAll(query, order, sources, matchCase);
  let next = -1;
  if (matches.length) {
    if (fresh) {
      const top = (mainEl()?.getBoundingClientRect().top ?? 0) + 40;
      const fileTop = new Map(order.map((p, i) => [p, i]));
      const curFile = fileTop.get(useStore.getState().current ?? '') ?? 0;
      next = matches.findIndex(m => {
        const f = fileTop.get(m.path) ?? 0;
        if (f !== curFile) return f > curFile;
        const t = topOf(m);
        return t != null && t >= top;
      });
      if (next < 0) next = 0;
    } else {
      const was = old[cur];
      next = was ? matches.findIndex(m => m.path === was.path && m.idx === was.idx && m.start === was.start) : -1;
      if (next < 0) next = Math.min(Math.max(cur, 0), matches.length - 1);
    }
  }
  useFind.setState({ matches, cur: next });
  if (fresh && next >= 0) reveal(matches[next]);
  else paintSoon();
}

let revealId = 0;
const stopReveal = () => { revealId++; };
const listening = new WeakSet<HTMLElement>();

/**
 * Scrolls the match to the middle of the view. Its chunk mounts once near the view, and blocks above may change
 * height as they render, so it keeps correcting until the line holds still or the user scrolls.
 */
function reveal(m: Match) {
  const main = mainEl();
  if (!main) return;
  if (!listening.has(main)) {
    listening.add(main);
    for (const ev of ['wheel', 'mousedown', 'touchstart']) main.addEventListener(ev, stopReveal, { passive: true });
  }
  const id = ++revealId;
  const until = performance.now() + 2000;
  let still = 0;
  const tick = () => {
    if (id !== revealId || performance.now() > until) return;
    const mr = main.getBoundingClientRect();
    const file = fileEl(m.path);
    if (!file) return;
    const fr = file.getBoundingClientRect();
    // a file off screen isn't laid out (content-visibility), so nothing inside it has a position yet
    const laidOut = fr.top < mr.bottom && fr.bottom > mr.top;
    const cell = laidOut ? cellsOf(m.path, m.idx)[0] : undefined;
    let delta: number;
    if (!laidOut) {
      delta = fr.top - mr.top;
    } else if (cell) {
      const r = cell.getBoundingClientRect();
      delta = r.top + r.height / 2 - (mr.top + mr.height / 2);
    } else {
      const k = sources.get(m.path)?.chunkOf.get(m.idx);
      const chunk = k == null ? null : file.querySelector<HTMLElement>(`[data-chunk="${k}"]`);
      if (!chunk) return;
      delta = chunk.getBoundingClientRect().top - mr.top - 40;
    }
    if (Math.abs(delta) > 1) {
      main.scrollTop += delta;
      still = 0;
    } else if (cell && ++still >= 3) {
      return;
    }
    if (cell) {
      useStore.setState({ current: m.path });
      paintSoon();
    }
    requestAnimationFrame(tick);
  };
  tick();
}

function step(dir: 1 | -1) {
  const { matches, cur } = useFind.getState();
  if (!matches.length) return;
  const next = (cur + dir + matches.length) % matches.length;
  useFind.setState({ cur: next });
  reveal(matches[next]);
}

const hlSupported = typeof CSS !== 'undefined' && 'highlights' in CSS;

/** A Range over `start..end` of a cell's text, skipping into its text nodes. */
function rangeIn(cell: HTMLElement, start: number, end: number): Range | null {
  const walk = document.createTreeWalker(cell, NodeFilter.SHOW_TEXT);
  const range = document.createRange();
  let at = 0, began = false;
  for (let n = walk.nextNode() as Text | null; n; n = walk.nextNode() as Text | null) {
    const len = n.data.length;
    if (!began && start < at + len) {
      range.setStart(n, start - at);
      began = true;
    }
    if (began && end <= at + len) {
      range.setEnd(n, end - at);
      return range;
    }
    at += len;
  }
  return null;
}

/** Highlights the matches whose lines are in the DOM. */
function paint() {
  if (!hlSupported) return;
  const { open, matches, cur } = useFind.getState();
  const all = new Highlight();
  const current = new Highlight();
  if (open && matches.length) {
    const byLine = new Map<string, Match[]>();
    for (const m of matches) {
      const key = `${m.path}\n${m.idx}`;
      const a = byLine.get(key);
      if (a) a.push(m);
      else byLine.set(key, [m]);
    }
    const active = matches[cur];
    const paths = new Set(matches.map(m => m.path));
    for (const el of fileEls()) {
      const path = el.dataset.path!;
      if (!paths.has(path)) continue;
      for (const cell of el.querySelectorAll<HTMLElement>('td.code[data-idx]')) {
        for (const m of byLine.get(`${path}\n${cell.dataset.idx}`) ?? []) {
          const r = rangeIn(cell, m.start, m.end);
          if (r) (m === active ? current : all).add(r);
        }
      }
    }
  }
  CSS.highlights.set('find', all);
  CSS.highlights.set('find-current', current);
}

let paintFrame = 0;
function paintSoon() {
  cancelAnimationFrame(paintFrame);
  paintFrame = requestAnimationFrame(paint);
}

function openFind() {
  const sel = window.getSelection()?.toString() ?? '';
  const prefill = sel && !sel.includes('\n') && sel.length <= 200 ? sel : null;
  useFind.setState({ open: true, ...(prefill ? { query: prefill } : {}) });
  requestAnimationFrame(() => {
    const input = document.querySelector<HTMLInputElement>('.findbar input');
    input?.focus();
    input?.select();
  });
  search(true);
}

function closeFind() {
  useFind.setState({ open: false, matches: [], cur: -1 });
  paint();
}

export function FindBar() {
  const { open, query, matchCase, matches, cur } = useFind();
  const tab = useStore(s => s.tab);
  const inputRef = useRef<HTMLInputElement>(null);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (!(e.metaKey || e.ctrlKey) || e.altKey || useStore.getState().tab !== 'diff') return;
      const k = e.key.toLowerCase();
      if (k === 'f' && !e.shiftKey) {
        // a second ⌘F, from the bar, opens the browser's own find
        if (document.activeElement === inputRef.current) return;
        e.preventDefault();
        openFind();
      } else if (k === 'g' && useFind.getState().open) {
        e.preventDefault();
        step(e.shiftKey ? -1 : 1);
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, []);

  // lines mount, unmount and get highlighted as the view scrolls: repaint after the DOM settles
  useEffect(() => {
    const main = mainEl();
    if (!open || !main) return;
    const obs = new MutationObserver(paintSoon);
    obs.observe(main, { childList: true, subtree: true, characterData: true });
    return () => obs.disconnect();
  }, [open]);

  useEffect(() => { if (open && tab !== 'diff') closeFind(); }, [tab, open]);

  if (!open) return null;
  const count = !query ? '' : matches.length ? `${cur + 1} / ${matches.length >= MAX_MATCHES ? `${MAX_MATCHES}+` : matches.length}` : 'No results';
  return (
    <div className="findbar">
      <input
        ref={inputRef}
        type="text"
        value={query}
        placeholder="Find in diff"
        title={'Enter / ⇧Enter: next / previous · ⌘F again: the browser’s find'}
        data-1p-ignore
        onChange={e => {
          useFind.setState({ query: e.target.value });
          search(true);
        }}
        onKeyDown={e => {
          if (e.key === 'Enter') {
            e.preventDefault();
            step(e.shiftKey ? -1 : 1);
          } else if (e.key === 'Escape') {
            e.preventDefault();
            e.stopPropagation();
            closeFind();
          }
        }}
      />
      <span className="count faint">{count}</span>
      <button
        className={`small${matchCase ? ' on' : ''}`}
        title="Match case"
        onClick={() => {
          useFind.setState({ matchCase: !matchCase });
          search(true);
        }}
      >
        Aa
      </button>
      <button className="small icon up" title="Previous (⇧Enter)" disabled={!matches.length} onClick={() => step(-1)}><Chevron open /></button>
      <button className="small icon" title="Next (Enter)" disabled={!matches.length} onClick={() => step(1)}><Chevron open /></button>
      <button className="small" title="Close (Esc)" onClick={closeFind}>Close</button>
    </div>
  );
}
