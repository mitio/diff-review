import { describe, expect, it } from 'vitest';
import { tokenizeLines } from './highlight.ts';

/** `line` with each highlighted run as [class:text]. */
function marked(line: string) {
  let at = 0;
  return tokenizeLines(line, 'ruby')[0].map(([n, c]) => {
    const s = line.slice(at, (at += n));
    return c ? `[${c.replace('hljs-', '')}:${s}]` : s;
  }).join('');
}

describe('ruby', () => {
  it('nests brackets in %r and %-string literals', () => {
    expect(marked(String.raw`a = %r{\A[\p{L} .,'’\-&()/+]{1,100}\z} && 'x'`))
      .toBe(String.raw`a = [regexp:%r{\A[\p{L} .,'’\-&()/+]{1,100}\z}] && [string:'x']`);
    expect(marked(`c = %r((a|b)c) && 'x'`)).toBe(`c = [regexp:%r((a|b)c)] && [string:'x']`);
    expect(marked(`d = %r[[a-z]] && 'x'`)).toBe(`d = [regexp:%r[[a-z]]] && [string:'x']`);
    expect(marked(`o = %q{a {b} c'} && 'x'`)).toBe(`o = [string:%q{a {b} c'}] && [string:'x']`);
  });
  it('takes other %r delimiters and %i literals', () => {
    expect(marked(`l = %r<a{1}'> && 'x'`)).toBe(`l = [regexp:%r<a{1}'>] && [string:'x']`);
    expect(marked(`m = %r|a'| && 'x'`)).toBe(`m = [regexp:%r|a'|] && [string:'x']`);
    expect(marked(`p = %i[a b] && 'x'`)).toBe(`p = [string:%i[a b]] && [string:'x']`);
  });
  it('reads a /regexp/ after when, return and if', () => {
    expect(marked(`when /^a'/ then 'x'`)).toBe(`[keyword:when] [regexp:/^a'/] [keyword:then] [string:'x']`);
    expect(marked(`return /a'/ && 'x'`)).toBe(`[keyword:return] [regexp:/a'/] && [string:'x']`);
  });
  it('still reads division and interpolation', () => {
    expect(marked(`q = x / 2 + y / 3 && 'x'`)).toBe(`q = x / [number:2] + y / [number:3] && [string:'x']`);
    expect(marked(`s = %r{a#{b}'c}x && 'x'`)).toBe(`s = [regexp:%r{a][subst:#{b}][regexp:'c}x] && [string:'x']`);
  });
  it('keeps a %r literal from swallowing the lines after it', () => {
    const lines = tokenizeLines(String.raw`A = %r{\p{L}}` + `\ndef foo\nend`, 'ruby');
    expect(lines[1][0][1]).toBe('hljs-keyword');
  });
});
