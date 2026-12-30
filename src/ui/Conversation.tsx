import { useMemo, useRef, useState, type ReactNode } from 'react';
import type { IssueComment, ReviewSummary, User } from '../types.ts';
import { conversationItems } from '../lib/conversation.ts';
import { editIssueComment, exportConversation, postComment, removeIssueComment, updateSettings, useStore } from './store.ts';
import { Body, Editor, hasDraft } from './Thread.tsx';
import { COPY_CONTEXT, CopyButton, ReviewIcon, UserLink, contextTitle, relTime } from './bits.tsx';
import { AddReaction, ReactionChips } from './Reactions.tsx';

const REVIEW_LABEL: Record<string, string> = {
  APPROVED: 'approved', CHANGES_REQUESTED: 'requested changes', COMMENTED: 'reviewed', DISMISSED: 'review dismissed',
};
const reviewLabel = (r: ReviewSummary) => REVIEW_LABEL[r.state] ?? r.state.toLowerCase();

export function Conversation() {
  const pr = useStore(s => s.pr)!;
  const conv = useStore(s => s.conv);
  const newestFirst = useStore(s => s.settings.newestFirst);
  const feed = useRef<HTMLDivElement>(null);
  const items = useMemo(() => (conv ? conversationItems(conv, newestFirst) : []), [conv, newestFirst]);
  if (!conv) return <div className="center faint">Loading conversation…</div>;
  const composer = <Composer key={pr.id} viewer={pr.viewer} />;
  const older = conv.truncated && (
    <div className="older faint">
      Older comments are not shown. <a href={pr.url} target="_blank" rel="noreferrer">See them on GitHub ↗</a>
    </div>
  );
  return (
    <div className="conversation">
      <Entry user={pr.author}>
        <div className="thead">
          <UserLink user={pr.author} avatar={false} />
          <span className="muted" title={conv.createdAt}>opened {relTime(conv.createdAt)}</span>
          <span className="spacer" />
          {items.length > 0 && <button className="small" title="Skip the description" onClick={() => feed.current?.scrollIntoView({ block: 'start' })}>Go to comments</button>}
          <AddReaction subjectId={pr.id} reactions={conv.reactions} canReact={conv.canReact} />
          {conv.body.trim() && <CopyButton label={COPY_CONTEXT} title={contextTitle('the description')} text={() => exportConversation('Description', pr.author, conv.body)} />}
        </div>
        <div className="comment">
          {conv.body.trim() ? <Body c={conv} /> : <div className="faint">No description.</div>}
          <ReactionChips subjectId={pr.id} reactions={conv.reactions} />
        </div>
      </Entry>
      <div className="feedbar" ref={feed}>
        <b>{items.length ? 'Comments and reviews' : 'No comments yet'}</b>
        {items.length > 0 && <span className="muted">{items.length}</span>}
        <span className="spacer" />
        {items.length > 1 && (
          <span className="seg">
            <button className={`small${newestFirst ? ' on' : ''}`} aria-pressed={newestFirst} onClick={() => updateSettings({ newestFirst: true })}>Newest first</button>
            <button className={`small${newestFirst ? '' : ' on'}`} aria-pressed={!newestFirst} onClick={() => updateSettings({ newestFirst: false })}>Oldest first</button>
          </span>
        )}
      </div>
      {newestFirst ? composer : older}
      {items.map(it => (it.kind === 'comment' ? <IssueCommentView key={it.c.id} c={it.c} /> : <ReviewView key={it.r.id} r={it.r} />))}
      {newestFirst ? older : composer}
    </div>
  );
}

/** A box on the timeline, with its author's avatar in the gutter. */
function Entry({ user, children }: { user: User | null; children: ReactNode }) {
  return (
    <div className="entry">
      <span className="gutter">
        {user && <a href={`https://github.com/${user.login}`} target="_blank" rel="noreferrer" tabIndex={-1} aria-hidden="true"><img className="avatar" src={user.avatarUrl} alt="" loading="lazy" /></a>}
      </span>
      <div className="thread">{children}</div>
    </div>
  );
}

const DRAFT = 'conversation';
const COMPOSER_HINT = 'Comment on the PR. Posts immediately, separately from your review';
function Composer({ viewer }: { viewer: User }) {
  const [open, setOpen] = useState(() => hasDraft(DRAFT));
  const [focus, setFocus] = useState(false);
  return (
    <Entry user={viewer}>
      {open ? (
        <Editor
          autoFocus={focus}
          draftId={DRAFT}
          placeholder={`${COMPOSER_HINT} (Markdown)`}
          submitLabel="Comment"
          onSubmit={async body => {
            const ok = await postComment(body);
            // text typed while it was posting is a new draft
            if (ok && !hasDraft(DRAFT)) setOpen(false);
            return ok;
          }}
          onCancel={() => setOpen(false)}
        />
      ) : (
        <div className="composer">
          <input type="text" placeholder={COMPOSER_HINT} onFocus={() => { setFocus(true); setOpen(true); }} readOnly />
        </div>
      )}
    </Entry>
  );
}

function ReviewView({ r }: { r: ReviewSummary }) {
  const when = <a className="muted" href={r.url} target="_blank" rel="noreferrer" title={r.submittedAt}>{relTime(r.submittedAt)}</a>;
  if (!r.body.trim()) {
    return (
      <div className="entry event">
        <span className="gutter"><span className={`mark review-${r.state}`}><ReviewIcon state={r.state} /></span></span>
        <UserLink user={r.author} />
        <span>{reviewLabel(r)}</span>
        {when}
      </div>
    );
  }
  return (
    <Entry user={r.author}>
      <div className="thead">
        <UserLink user={r.author} avatar={false} />
        <span className={`chip review-${r.state}`}>{r.state !== 'COMMENTED' && <ReviewIcon state={r.state} />}{reviewLabel(r)}</span>
        {when}
        <span className="spacer" />
        <AddReaction subjectId={r.id} reactions={r.reactions} canReact={r.canReact} />
        <CopyButton label={COPY_CONTEXT} title={contextTitle('this review')} text={() => exportConversation(`Review (${reviewLabel(r)})`, r.author, r.body)} />
      </div>
      <div className="comment"><Body c={r} /><ReactionChips subjectId={r.id} reactions={r.reactions} /></div>
    </Entry>
  );
}

function IssueCommentView({ c }: { c: IssueComment }) {
  const [editing, setEditing] = useState(false);
  const tmp = c.id.startsWith('tmp-');
  return (
    <Entry user={c.author}>
      <div className="thead">
        <UserLink user={c.author} avatar={false} />
        {c.url ? (
          <a className="muted" href={c.url} target="_blank" rel="noreferrer" title={c.createdAt}>{relTime(c.createdAt)}</a>
        ) : (
          <span className="muted">{tmp ? 'posting…' : relTime(c.createdAt)}</span>
        )}
        <span className="spacer" />
        {!tmp && <AddReaction subjectId={c.id} reactions={c.reactions} canReact={c.canReact} />}
        {!editing && !tmp && <CopyButton label={COPY_CONTEXT} title={contextTitle('this comment')} text={() => exportConversation('Comment', c.author, c.body)} />}
        {c.viewerCanUpdate && !editing && <button className="small" onClick={() => setEditing(true)}>Edit</button>}
        {c.viewerCanDelete && !editing && (
          <button className="small danger" onClick={() => { if (confirm('Delete this comment?')) void removeIssueComment(c.id); }}>
            Delete
          </button>
        )}
      </div>
      <div className="comment">
        {editing ? (
          <Editor
            draftId={`edit-issue:${c.id}`}
            initial={c.body}
            submitLabel="Save"
            onSubmit={async body => {
              const ok = await editIssueComment(c.id, body);
              if (ok) setEditing(false);
              return ok;
            }}
            onCancel={() => setEditing(false)}
          />
        ) : (
          <>
            <Body c={c} />
            <ReactionChips subjectId={c.id} reactions={c.reactions} />
          </>
        )}
      </div>
    </Entry>
  );
}
