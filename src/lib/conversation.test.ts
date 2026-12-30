import { describe, expect, it } from 'vitest';
import type { Conversation, IssueComment, ReviewSummary } from '../types.ts';
import { conversationItems } from './conversation.ts';

const comment = (id: string, createdAt: string) => ({ id, createdAt, body: 'x' }) as IssueComment;
const review = (id: string, submittedAt: string, state: string, body = '') => ({ id, submittedAt, state, body }) as ReviewSummary;
const conv = (comments: IssueComment[], reviews: ReviewSummary[]) => ({ comments, reviews }) as Conversation;
const ids = (c: Conversation, newestFirst: boolean) => conversationItems(c, newestFirst).map(i => (i.kind === 'comment' ? i.c.id : i.r.id));

describe('conversationItems', () => {
  const c = conv([comment('c1', '2026-01-01T00:00:00Z'), comment('c3', '2026-01-03T00:00:00Z')], [review('r2', '2026-01-02T00:00:00Z', 'APPROVED')]);
  it('interleaves comments and reviews by date, either way round', () => {
    expect(ids(c, false)).toEqual(['c1', 'r2', 'c3']);
    expect(ids(c, true)).toEqual(['c3', 'r2', 'c1']);
  });
  it('mirrors the order of items with the same date', () => {
    const at = '2026-01-01T00:00:00Z';
    const same = conv([comment('a', at), comment('b', at)], []);
    expect(ids(same, false)).toEqual(['a', 'b']);
    expect(ids(same, true)).toEqual(['b', 'a']);
  });
  it('leaves out reviews that only carry inline comments', () => {
    const at = '2026-01-01T00:00:00Z';
    expect(ids(conv([], [review('empty', at, 'COMMENTED', ' \n'), review('text', at, 'COMMENTED', 'hi'), review('no', at, 'CHANGES_REQUESTED')]), false)).toEqual(['text', 'no']);
  });
});
