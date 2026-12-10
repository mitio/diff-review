import { expect, it } from 'vitest';
import { latest } from './Lazy.tsx';

it('keeps only the newest entry per target', () => {
  const a = {} as Element, b = {} as Element;
  const m = latest([
    { target: a, isIntersecting: false }, { target: b, isIntersecting: true },
    { target: a, isIntersecting: true }, { target: b, isIntersecting: false },
  ]);
  expect([...m]).toEqual([[a, true], [b, false]]);
});
