import { expect, it } from 'vitest';
import { mentionQuery, rankMentions } from './mentions.ts';

it('finds the @token at the caret', () => {
  expect(mentionQuery('hi @mit')).toBe('mit');
  expect(mentionQuery('@dext/pla')).toBe('dext/pla');
  expect(mentionQuery('(@a-b')).toBe('a-b');
  expect(mentionQuery('mail me@x')).toBeNull();
  expect(mentionQuery('@')).toBeNull();
  expect(mentionQuery('@mit done')).toBeNull();
});

it('ranks handle prefixes, then name words, boosted people first', () => {
  const list = [
    { handle: 'zdim', name: 'Z' }, { handle: 'other', name: 'Dimitar X' }, { handle: 'dimo', name: 'D' },
    { handle: 'dima', name: 'D' }, { handle: 'dext/dimension', name: 'Dimension', team: true },
  ];
  expect(rankMentions(list, 'dim', new Set(['dima'])).map(m => m.handle)).toEqual(['dima', 'dimo', 'dext/dimension', 'other', 'zdim']);
});
