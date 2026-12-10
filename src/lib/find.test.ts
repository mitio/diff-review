import { describe, expect, it } from 'vitest';
import { findAll, MAX_MATCHES, type FindSource } from './find.ts';

const src = (texts: string[], order = texts.map((_, i) => i)): FindSource => ({ texts, order, chunkOf: new Map() });

describe('findAll', () => {
  it('finds every occurrence in file and display order, ignoring case by default', () => {
    const sources = new Map([['a', src(['x Foo foo', 'bar', 'FOO'], [2, 0, 1])], ['b', src(['foo'])]]);
    expect(findAll('foo', ['b', 'a'], sources, false)).toEqual([
      { path: 'b', idx: 0, start: 0, end: 3 },
      { path: 'a', idx: 2, start: 0, end: 3 },
      { path: 'a', idx: 0, start: 2, end: 5 },
      { path: 'a', idx: 0, start: 6, end: 9 },
    ]);
    expect(findAll('foo', ['a'], sources, true)).toEqual([{ path: 'a', idx: 0, start: 6, end: 9 }]);
  });
  it('takes the query literally and skips rows and files not shown', () => {
    const sources = new Map([['a', src(['a.b', 'axb', '(x)'], [0, 2])]]);
    expect(findAll('a.b', ['a', 'gone'], sources, false)).toHaveLength(1);
    expect(findAll('(x)', ['a'], sources, false)).toEqual([{ path: 'a', idx: 2, start: 0, end: 3 }]);
    expect(findAll('', ['a'], sources, false)).toEqual([]);
  });
  it('stops at the cap', () => {
    const sources = new Map([['a', src(['a'.repeat(MAX_MATCHES + 5)])]]);
    expect(findAll('a', ['a'], sources, false)).toHaveLength(MAX_MATCHES);
  });
});
