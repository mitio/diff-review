/** One file's searchable lines: row texts in display order, and the lazy chunk each row renders in. */
export interface FindSource {
  texts: string[];
  /** row indexes in display order */
  order: number[];
  chunkOf: Map<number, number>;
}

export interface Match { path: string; idx: number; start: number; end: number }

export const MAX_MATCHES = 10_000;

const escapeRe = (s: string) => s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');

/** Every occurrence of `query` in the files, in `paths` order; stops at MAX_MATCHES. */
export function findAll(query: string, paths: string[], sources: Map<string, FindSource>, matchCase: boolean): Match[] {
  if (!query) return [];
  const re = new RegExp(escapeRe(query), matchCase ? 'g' : 'gi');
  const out: Match[] = [];
  for (const path of paths) {
    const src = sources.get(path);
    if (!src) continue;
    for (const idx of src.order) {
      const text = src.texts[idx];
      re.lastIndex = 0;
      for (let m = re.exec(text); m; m = re.exec(text)) {
        out.push({ path, idx, start: m.index, end: m.index + m[0].length });
        if (out.length >= MAX_MATCHES) return out;
      }
    }
  }
  return out;
}
