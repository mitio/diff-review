import type { HLJSApi, Language, Mode } from 'highlight.js';
import base from 'highlight.js/lib/languages/ruby';

const PAIRS: Array<[string, string]> = [['(', ')'], ['[', ']'], ['{', '}'], ['<', '>']];
const esc = (s: string) => s.replace(/[\\^$.*+?()[\]{}|/-]/g, '\\$&');

/** `open … close` where the same pair nests inside, as Ruby's %-literals allow: `%r{\p{L}{2}}`. */
function nesting(open: string, close: string, inner: Mode[]): Mode {
  return { begin: esc(open), end: esc(close), contains: ['self', ...inner] as Mode[] };
}

function* walk(m: Mode | Language, seen = new Set<object>()): Generator<Mode> {
  if (seen.has(m)) return;
  seen.add(m);
  yield m as Mode;
  for (const c of [...(m.contains ?? []), ...(m.variants ?? [])]) if (typeof c === 'object') yield* walk(c, seen);
}

/**
 * highlight.js's Ruby, fixed for %-literals: brackets nest (`%r{\A\p{L}{1,3}\z}`, `%w{a {b}}`), %r takes the
 * same delimiters, %i/%I/%s are literals, and a /regexp/ may follow `when`, `return`, `if` and friends.
 */
export default function ruby(hljs: HLJSApi): Language {
  const lang = base(hljs);
  const modes = [...walk(lang)];
  const str = modes.find(m => m.className === 'string' && m.variants?.some(v => String(v.begin) === String(/%[qQwWx]?\(/)));
  const re = modes.find(m => m.className === 'regexp' && m.variants?.some(v => String(v.begin) === String(/%r\{/)));
  const container = modes.find(m => m.contains?.includes(re!));
  if (!str || !re || !container) return lang;

  const strInner = str.contains as Mode[];
  str.variants = [
    ...str.variants!.filter(v => !/^\/%\[qQwWx\]\?/.test(String(v.begin))),
    ...PAIRS.map(([o, c]) => ({ begin: `%[qQwWxiIs]?${esc(o)}`, end: esc(c), contains: [...strInner, nesting(o, c, strInner)] })),
    { begin: /%[qQwWxiIs]?([!|/#~^:%@"'-])/, end: /([!|/#~^:%@"'-])/, 'on:begin': sameEnd.begin, 'on:end': sameEnd.end },
  ];

  const reInner = re.contains as Mode[];
  re.variants = [
    { begin: '/', end: '/[a-z]*' },
    ...PAIRS.map(([o, c]) => ({ begin: `%r${esc(o)}`, end: `${esc(c)}[a-z]*`, contains: [...reInner, nesting(o, c, reInner)] })),
    { begin: /%r([!|/#~^:%@"'-])/, end: /([!|/#~^:%@"'-])[a-z]*/, 'on:begin': sameEnd.begin, 'on:end': sameEnd.end },
  ];
  container.begin = `(${hljs.RE_STARTERS_RE}|\\b(?:unless|if|elsif|when|while|until|return|and|or|not|then)\\b)\\s*`;
  container.keywords = 'unless if elsif when while until return and or not then';
  return lang;
}

/** hljs.END_SAME_AS_BEGIN's callbacks: the end must repeat the delimiter the begin captured. */
const sameEnd = {
  begin: (m: RegExpMatchArray, resp: { data: Record<string, unknown> }) => { resp.data._delim = m[1]; },
  end: (m: RegExpMatchArray, resp: { data: Record<string, unknown>; ignoreMatch: () => void }) => {
    if (resp.data._delim !== m[1]) resp.ignoreMatch();
  },
};
