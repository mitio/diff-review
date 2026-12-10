export interface Mention { handle: string; name: string; avatarUrl?: string; team?: boolean }

/** The `@token` being typed at the caret: `login` or `org/team`. */
export function mentionQuery(beforeCaret: string): string | null {
  const m = /(?:^|[\s([{])@([A-Za-z0-9][A-Za-z0-9-]*(?:\/[A-Za-z0-9_.-]*)?)$/.exec(beforeCaret);
  return m ? m[1] : null;
}

/** Handle prefix first, then a word of the name, then the rest; people in `boost` (e.g. the PR's participants) first within each. */
export function rankMentions(list: Mention[], q: string, boost: Set<string>): Mention[] {
  const lq = q.toLowerCase().split('/').pop()!;
  const tier = (m: Mention) => {
    const h = m.handle.toLowerCase().split('/').pop()!;
    const t = h.startsWith(lq) ? 0 : m.name.toLowerCase().split(/\s+/).some(w => w.startsWith(lq)) ? 1 : 2;
    return t * 2 + (boost.has(m.handle) ? 0 : 1);
  };
  return list.map((m, i) => ({ m, i, t: tier(m) })).sort((a, b) => a.t - b.t || a.i - b.i).map(x => x.m);
}
