import type { Conversation, IssueComment, ReviewSummary } from '../types.ts';

export type ConversationItem = { kind: 'comment'; at: string; c: IssueComment } | { kind: 'review'; at: string; r: ReviewSummary };

/** Comments and reviews by date. Reviews that only carry inline comments are left out: those show in the diff. */
export function conversationItems(conv: Conversation, newestFirst: boolean): ConversationItem[] {
  const items: ConversationItem[] = [
    ...conv.comments.map(c => ({ kind: 'comment' as const, at: c.createdAt, c })),
    ...conv.reviews.filter(r => r.body.trim() || r.state !== 'COMMENTED').map(r => ({ kind: 'review' as const, at: r.submittedAt, r })),
  ];
  items.sort((a, b) => a.at.localeCompare(b.at));
  return newestFirst ? items.reverse() : items;
}
