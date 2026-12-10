import { describe, expect, it } from 'vitest';
import { readFileSync } from 'node:fs';
import { appPath, parseReviewInput, refKey } from './refs';
import { exportMarkdown, sourceLine } from './export';

// testdata/*.json is shared with the Go ports (internal/refs, internal/export): both must produce the same results.
const load = (name: string) => JSON.parse(readFileSync(new URL(`../../testdata/${name}`, import.meta.url), 'utf8'));

describe('golden refs', () => {
  for (const c of load('refs.json')) {
    it(c.input || c.key, () => {
      if (c.input) expect(parseReviewInput(c.input)).toEqual(c.ref);
      if (c.ref) {
        expect(refKey(c.ref)).toBe(c.key);
        expect(appPath(c.ref, 'diff')).toBe(c.path);
        expect(sourceLine(c.ref)).toBe(c.source);
      }
    });
  }
});

describe('golden export', () => {
  for (const c of load('export.json')) {
    it(c.name, () => {
      expect(exportMarkdown(c.doc, { source: 'SRC', order: c.order ?? undefined, includeResolved: c.all })).toBe(c.markdown);
    });
  }
});
