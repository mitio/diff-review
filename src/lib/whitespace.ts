import { diffArrays } from 'diff';
import type { FileModel, Row, Seg } from '../types.ts';
import { anchorIndex, validRange, type Anchor, type RangeCheck } from './diff.ts';

/** What git's -w skips; a no-break space, say, still counts as a change. */
const squash = (text: string) => text.replace(/[ \t\r]+/g, '');

/** Changes at most this many lines apart are diffed together, like in one git hunk. */
const JOIN = 6;
/** Past this many edits a region keeps its original diff. */
const MAX_EDITS = 3000;

/** The diff as `git diff -w` shows it: lines that differ only in whitespace become context, with their new text. */
export function ignoreWhitespace(model: FileModel): FileModel {
  const { rows } = model;
  const out: Row[] = [];
  let same = true;
  for (let i = 0; i < rows.length;) {
    if (rows[i].kind === 'ctx') { out.push(rows[i++]); continue; }
    let end = i + 1;
    for (let j = end; j < rows.length && j - end <= JOIN && rows[j].hunk === rows[i].hunk; j++) if (rows[j].kind !== 'ctx') end = j + 1;
    // the lines after it, so a change can slide down onto them
    for (let k = 0; k < JOIN && rows[end]?.kind === 'ctx' && rows[end].hunk === rows[i].hunk; k++) end++;
    const region = rows.slice(i, end);
    const next = rediff(region);
    if (next) same = false;
    out.push(...(next ?? region));
    i = end;
  }
  return same ? model : { ...model, rows: out };
}

const edits = (rows: Row[]) => rows.reduce((n, r) => n + (r.kind === 'ctx' ? 0 : 1), 0);

/** Null when ignoring whitespace doesn't make the region's diff smaller. */
function rediff(region: Row[]): Row[] | null {
  const before = region.filter(r => r.kind !== 'add');
  const after = region.filter(r => r.kind !== 'del');
  const removed = new Set(region.filter(r => r.kind === 'del').map(r => squash(r.text)));
  if (!region.some(r => r.kind === 'add' && removed.has(squash(r.text)))) return null;
  const a = before.map(r => squash(r.text)), b = after.map(r => squash(r.text));
  const parts = diffArrays(a, b, { maxEditLength: MAX_EDITS });
  if (!parts) return null;
  const pairs: Pair[] = [];
  let o = 0, n = 0;
  for (const p of parts) for (let k = 0; k < p.value.length; k++) pairs.push([p.added ? null : o++, p.removed ? null : n++]);
  slideDown(pairs, a, b);

  const out: Row[] = [];
  let adds: Row[] = [];
  for (const [i, j] of pairs) {
    if (j === null) out.push(asChange(before[i!], 'del'));
    else if (i === null) adds.push(asChange(after[j], 'add'));
    else {
      out.push(...adds, { ...after[j], kind: 'ctx', oldNo: before[i].oldNo });
      adds = [];
    }
  }
  out.push(...adds);
  return edits(out) < edits(region) ? out : null;
}

/** Old and new line index; one is null on a deleted or added line. */
type Pair = [number | null, number | null];
const isCtx = (p: Pair) => p[0] !== null && p[1] !== null;

/** Moves runs of only additions or only deletions down as far as they go, as git does: when a block is wrapped, its outer `}` is the new one. */
function slideDown(pairs: Pair[], a: string[], b: string[]) {
  for (let last = pairs.length - 1; last >= 0; last--) {
    if (isCtx(pairs[last])) continue;
    let start = last;
    while (start > 0 && !isCtx(pairs[start - 1])) start--;
    const above = start;
    const side = pairs[last][0] === null ? 1 : 0;
    const text = side ? b : a;
    if (pairs.slice(start, last + 1).every(p => p[1 - side] === null)) {
      for (let next = last + 1; next < pairs.length && isCtx(pairs[next]) && text[pairs[start][side]!] === text[pairs[next][side]!]; start++, next++) {
        pairs[start][1 - side] = pairs[next][1 - side];
        pairs[next][1 - side] = null;
      }
    }
    last = above;
  }
}

function asChange(row: Row, kind: 'del' | 'add'): Row {
  if (row.kind === kind) return row;
  const { oldNo, newNo, ...rest } = row;
  return kind === 'del' ? { ...rest, kind, oldNo } : { ...rest, kind, newNo };
}

const anchorOf = (row: Row, side: Anchor['side']): Anchor => ({ side, line: (side === 'LEFT' ? row.oldNo : row.newNo)! });

/** Where row `idx` of the patch's model is in the model on screen. */
export function shownIndex(patch: FileModel, shown: FileModel, idx: number): number {
  if (patch === shown || idx < 0) return idx;
  const row = patch.rows[idx];
  return anchorIndex(shown, anchorOf(row, row.kind === 'del' ? 'LEFT' : 'RIGHT'));
}

type Range = Extract<RangeCheck, { ok: true }>;

/** A range picked on screen, as a range of the real patch, which is what GitHub checks and local quotes match. */
export function patchRange(patch: FileModel, shown: FileModel, r: Range): Range {
  if (patch === shown) return r;
  let a: Anchor = { side: r.startSide, line: r.startLine };
  let b: Anchor = { side: r.side, line: r.line };
  if (a.side !== b.side) {
    // a line shown as context may be a deletion plus an addition in the patch, in another order
    const from = shown.rows[r.startIdx], to = shown.rows[r.endIdx];
    if (from.kind === 'ctx') a = anchorOf(from, b.side);
    else if (to.kind === 'ctx') b = anchorOf(to, a.side);
  }
  const found = validRange(patch, a, b, true);
  return found.ok ? found : r;
}

/** Word highlights without those that cover only whitespace. */
export function dimSpaces(segs: Seg[]): Seg[] {
  return segs.map(s => (s.changed && !squash(s.text) ? { ...s, changed: false } : s));
}
