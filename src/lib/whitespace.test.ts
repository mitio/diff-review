import { describe, expect, it } from 'vitest';
import { execFileSync } from 'node:child_process';
import { mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { buildModel, parsePatch, validRange, type Anchor } from './diff.ts';
import { dimSpaces, ignoreWhitespace, patchRange, shownIndex } from './whitespace.ts';
import type { PrFile, Row } from '../types.ts';

const file: PrFile = { path: 'f', status: 'modified', additions: 1, deletions: 1, viewed: 'UNVIEWED' };
const R = (line: number): Anchor => ({ side: 'RIGHT', line });
const L = (line: number): Anchor => ({ side: 'LEFT', line });

function gitDiff(before: string, after: string, ...args: string[]) {
  const dir = mkdtempSync(join(tmpdir(), 'ghr-ws-'));
  try {
    writeFileSync(join(dir, 'old'), before);
    writeFileSync(join(dir, 'new'), after);
    try { return execFileSync('git', ['diff', '--no-index', ...args, 'old', 'new'], { cwd: dir, encoding: 'utf8' }); }
    catch (error) { return (error as { stdout: string }).stdout; }
  } finally { rmSync(dir, { recursive: true, force: true }); }
}
const real = (before: string, after: string) => buildModel(file, parsePatch(gitDiff(before, after)), after);
const bare = (rows: Row[]) => rows.map(({ hunk: _h, ...r }) => r);
const changes = (rows: Row[]) => rows.filter(r => r.kind !== 'ctx').map(r => (r.kind === 'add' ? '+' : '-') + r.text);

const pad = Array.from({ length: 12 }, (_, i) => `pad ${i}`).join('\n');

describe('ignoreWhitespace', () => {
  it.each([
    ['a block wrapped in an if', `${pad}\nfoo();\nif (a) {\n  b();\n}\nbar();\n${pad}\n`, `${pad}\nif (x) {\n  foo();\n  if (a) {\n    b();\n  }\n}\nbar();\n${pad}\n`],
    ['a reindent with one real change', `${pad}\n  one\n  two\n  three\n${pad}\n`, `${pad}\n\tone\n\t2\n\tthree\n${pad}\n`],
    ['spaces inside a line, trailing spaces and CRLF', `${pad}\nf(a,b)\nx\ny\nz\n`, `${pad}\nf(a, b)\nx  \ny\r\nZ\n`],
  ])('matches git diff -w: %s', (_, before, after) => {
    const shown = ignoreWhitespace(real(before, after));
    const git = parsePatch(gitDiff(before, after, '-w', '-U9999')).hunks.flatMap(h => h.rows);
    expect(bare(shown.rows)).toEqual(bare(git));
  });

  it('leaves only context when nothing else changed, keeping hunks commentable', () => {
    const shown = ignoreWhitespace(real('a\nb\nc\n', 'a\n  b\nc\n'));
    expect(shown.rows).toEqual([
      { kind: 'ctx', oldNo: 1, newNo: 1, text: 'a', hunk: 0 },
      { kind: 'ctx', oldNo: 2, newNo: 2, text: '  b', hunk: 0 },
      { kind: 'ctx', oldNo: 3, newNo: 3, text: 'c', hunk: 0 },
    ]);
  });

  it('returns the same model when there is nothing to ignore', () => {
    for (const [a, b] of [['a\nb\n', 'a\nc\n'], ['a\n', 'a\n\n'], ['a b\n', 'a\u00a0b\n']]) {
      const model = real(a, b);
      expect(ignoreWhitespace(model)).toBe(model);
    }
  });

  it('works per hunk when the full file is not loaded', () => {
    const model = buildModel(file, parsePatch('@@ -5 +5 @@\n-a\n+ a\n@@ -10 +10 @@\n-b\n+ c\n'), null);
    const shown = ignoreWhitespace(model);
    expect(shown.complete).toBe(false);
    expect(shown.rows).toEqual([{ kind: 'ctx', oldNo: 5, newNo: 5, text: ' a', hunk: 0 }, ...model.rows.slice(2)]);
  });

  it('works on rows without hunks (a diff made here)', () => {
    const rows: Row[] = [{ kind: 'ctx', oldNo: 1, newNo: 1, text: 'x' }, { kind: 'del', oldNo: 2, text: 'a' }, { kind: 'add', newNo: 2, text: '\ta' }];
    expect(changes(ignoreWhitespace({ rows, complete: true }).rows)).toEqual([]);
  });

  it('stays fast on a full rewrite', () => {
    const lines = (p: string) => Array.from({ length: 6000 }, (_, i) => (i % 50 ? `${p} ${i}` : `${p === 'a' ? '' : ' '}same ${i}`)).join('\n') + '\n';
    const model = real(lines('a'), lines('b'));
    const t = performance.now();
    ignoreWhitespace(model);
    expect(performance.now() - t).toBeLessThan(1500);
  });
});

describe('anchors with whitespace ignored', () => {
  const model = real('one\ntwo\nthree\n', '  one\n  three\n');
  const shown = ignoreWhitespace(model);

  it('finds where a line of the patch shows', () => {
    expect(changes(shown.rows)).toEqual(['-two']);
    const at = (kind: Row['kind'], text: string) => shownIndex(model, shown, model.rows.findIndex(r => r.kind === kind && r.text === text));
    expect([at('del', 'one'), at('add', '  one'), at('del', 'two'), at('add', '  three')]).toEqual([0, 0, 1, 2]);
    expect(shownIndex(model, shown, -1)).toBe(-1);
  });

  it('maps a selection to a range in the real patch', () => {
    const pick = (a: Anchor, b: Anchor) => {
      const r = validRange(shown, a, b);
      if (!r.ok) throw new Error(r.reason);
      const p = patchRange(model, shown, r);
      return { from: [p.startSide, p.startLine], to: [p.side, p.line], rows: model.rows.slice(p.startIdx, p.endIdx + 1).map(x => x.text) };
    };
    expect(pick(R(1), R(2))).toEqual({ from: ['RIGHT', 1], to: ['RIGHT', 2], rows: ['  one', '  three'] });
    // in the patch every deletion comes before the additions, so a mixed range would run backwards
    expect(pick(R(1), L(2))).toEqual({ from: ['LEFT', 1], to: ['LEFT', 2], rows: ['one', 'two'] });
    expect(pick(L(2), R(2))).toEqual({ from: ['LEFT', 2], to: ['LEFT', 3], rows: ['two', 'three'] });
  });
});

it('drops word highlights that cover only spaces', () => {
  expect(dimSpaces([{ text: '  ', changed: true }, { text: 'a', changed: true }, { text: '\u00a0', changed: true }]))
    .toEqual([{ text: '  ', changed: false }, { text: 'a', changed: true }, { text: '\u00a0', changed: true }]);
});
