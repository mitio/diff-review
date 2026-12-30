import { memo, useEffect, useMemo, useRef, useState } from 'react';
import DOMPurify from 'dompurify';
import type { Comment, NewThread, Row, Thread } from '../types.ts';
import { createThread, draftKey, editComment, exportThreads, isLocalReview, pendingIn, removeComment, reply, setResolved, useStore } from './store.ts';
import { COPY_CONTEXT, Chevron, CopyButton, UserLink, contextTitle, relTime } from './bits.tsx';
import { plainBodyHtml, previewText, suggestionFence, type SuggestTarget } from '../lib/mdcode.ts';
import { newLines, quoteNewLines } from '../lib/anchor.ts';
import { EmojiTextarea } from './EmojiTextarea.tsx';
import { AddReaction, ReactionChips } from './Reactions.tsx';

DOMPurify.addHook('afterSanitizeAttributes', node => {
  if (node.tagName === 'A') {
    node.setAttribute('target', '_blank');
    node.setAttribute('rel', 'noreferrer');
  }
});

/** `key` is a full draftKey(), resolved when the editor mounts so a late save can't land on another PR. */
const loadDraft = (key: string) => {
  try { return localStorage.getItem(key); } catch { return null; }
};
const saveDraft = (key: string, v: string) => {
  try {
    if (v) localStorage.setItem(key, v);
    else localStorage.removeItem(key);
  } catch { /* ignore */ }
};

export const hasDraft = (draftId: string) => !!loadDraft(draftKey(draftId));

/** `suggest`: the commented lines, offered as a ```suggestion block to edit. */
export function Editor({ draftId, initial, placeholder, submitLabel, onSubmit, onCancel, autoFocus = true, suggest }: {
  draftId: string;
  suggest?: string[] | null;
  autoFocus?: boolean;
  initial?: string;
  placeholder?: string;
  submitLabel: string;
  onSubmit: (body: string) => Promise<boolean>;
  onCancel: () => void;
}) {
  const [key] = useState(() => draftKey(draftId));
  const [text, setText] = useState(() => loadDraft(key) ?? initial ?? '');
  const latest = useRef(text);
  latest.current = text;
  const [sending, setSending] = useState(false);
  const ref = useRef<HTMLTextAreaElement>(null);
  useEffect(() => {
    if (!autoFocus) return;
    const el = ref.current!;
    el.focus({ preventScroll: true });
    el.setSelectionRange(el.value.length, el.value.length);
    el.scrollIntoView({ block: 'nearest' });
  }, []);
  const send = async () => {
    const body = text.trim();
    if (!body || sending) return;
    setSending(true);
    saveDraft(key, '');
    const ok = await onSubmit(body);
    setSending(false);
    if (!ok) saveDraft(key, text);
    else if (latest.current === text) setText('');
  };
  const insertSuggestion = () => {
    const el = ref.current;
    if (!el || !suggest) return;
    const before = text.slice(0, el.selectionEnd);
    const after = text.slice(el.selectionEnd);
    const fence = suggestionFence(suggest);
    const lead = before && !before.endsWith('\n') ? '\n' : '';
    const next = `${before}${lead}${fence}${after.startsWith('\n') ? '' : '\n'}${after}`;
    setText(next);
    saveDraft(key, next);
    // the caret goes to the end of the suggested lines, ready to edit them
    const caret = before.length + lead.length + fence.lastIndexOf('\n');
    requestAnimationFrame(() => { el.focus(); el.setSelectionRange(caret, caret); });
  };
  return (
    <div className="composer" onClick={e => e.stopPropagation()}>
      <EmojiTextarea
        ref={ref}
        value={text}
        placeholder={placeholder ?? 'Leave a comment (Markdown). ⌘↵ to add, Esc to cancel'}
        onChange={e => {
          setText(e.target.value);
          saveDraft(key, e.target.value);
        }}
        onKeyDown={e => {
          if (e.key === 'Enter' && (e.metaKey || e.ctrlKey)) {
            e.preventDefault();
            void send();
          } else if (suggest && e.key === 'g' && (e.metaKey || e.ctrlKey)) {
            e.preventDefault();
            insertSuggestion();
          } else if (e.key === 'Escape') {
            e.preventDefault();
            if (!text.trim() || text === initial) saveDraft(key, '');
            onCancel();
          }
        }}
      />
      <div className="row">
        {suggest && (
          <button className="small" title="Insert the lines as a suggested change to edit (⌘G)" onClick={insertSuggestion}>
            Suggest change
          </button>
        )}
        <span className="faint">⌘↵ to {submitLabel.toLowerCase()} · Esc to cancel</span>
        <span className="spacer" />
        <button onClick={onCancel}>Cancel</button>
        <button className="primary" disabled={!text.trim() || sending} onClick={() => void send()}>{submitLabel}</button>
      </div>
    </div>
  );
}

/** GitHub's wording: every PR comment goes into the viewer's pending review. */
function useReviewLabel() {
  const local = useStore(s => isLocalReview(s));
  const started = useStore(s => !!s.pendingReviewId);
  return local ? 'Add comment' : started ? 'Add review comment' : 'Start a review';
}

export function NewComment({ path, label, initial, target, suggest, onDone }: {
  path: string;
  suggest?: string[] | null;
  label?: string;
  initial?: string;
  target: NewThread;
  onDone: () => void;
}) {
  const submitLabel = useReviewLabel();
  return (
    <div className="thread">
      <div className="thead"><b>{label ?? 'Comment on file'}</b></div>
      <Editor
        draftId={`new:${path}:${target.subjectType}`}
        initial={initial}
        suggest={suggest}
        submitLabel={submitLabel}
        onSubmit={async body => {
          onDone();
          return createThread({ ...target, body });
        }}
        onCancel={onDone}
      />
    </div>
  );
}

/**
 * `path` is the commented file: its language highlights code blocks that name none. `target`: the lines a
 * ```suggestion replaces, for bodies GitHub didn't render.
 */
export const Body = memo(function Body({ c, path, target }: { c: Pick<Comment, 'body' | 'bodyHTML'>; path?: string; target?: SuggestTarget }) {
  const hl = useStore(s => s.settings.highlight);
  const ref = useRef<HTMLDivElement>(null);
  const html = useMemo(
    () => (c.bodyHTML ? DOMPurify.sanitize(c.bodyHTML) : plainBodyHtml(c.body, target)),
    [c.bodyHTML, c.body, target],
  );
  useEffect(() => { if (hl && ref.current) void highlightBlocks(ref.current, path); }, [html, path, hl]);
  // remounting on `hl` drops highlighting done in place
  return <div key={String(hl)} ref={ref} className={`md${c.bodyHTML ? '' : ' plain'}${hl ? '' : ' nohl'}`} dangerouslySetInnerHTML={{ __html: html }} />;
});

/** Highlights the code blocks GitHub left plain: no language, one it doesn't know, or a body it didn't render. */
async function highlightBlocks(root: HTMLElement, path: string | undefined) {
  const pres = [...root.querySelectorAll('pre')].filter(p => !p.querySelector('[class*="pl-"], [class*="hljs-"]'));
  const suggestions = [...root.querySelectorAll('.js-suggested-changes-blob[data-plain]')];
  if (!pres.length && !suggestions.length) return;
  const { highlightHtml, highlightLines, languageOf, resolveLang } = await import('../lib/highlight.ts');
  const lang = path && languageOf(path);
  for (const s of lang ? suggestions : []) {
    for (const kind of ['deletion', 'addition']) {
      const cells = [...s.querySelectorAll<HTMLElement>(`td.blob-code-${kind}`)];
      const out = highlightLines(cells.map(c => c.textContent ?? ''), lang!);
      if (out && s.isConnected) cells.forEach((c, i) => { c.innerHTML = out[i]; });
    }
  }
  for (const pre of pres) {
    const code = pre.querySelector('code') ?? pre;
    const out = highlightHtml(code.textContent ?? '', resolveLang(pre.getAttribute('lang'), path));
    if (out != null && pre.isConnected) code.innerHTML = out;
  }
}

function CommentView({ c, thread, lines, target }: { c: Comment; thread: Thread; lines: string[] | null; target?: SuggestTarget }) {
  const path = thread.path;
  const [editing, setEditing] = useState(false);
  const tmp = c.id.startsWith('tmp-');
  return (
    <div className={`comment${c.state === 'PENDING' ? ' pending' : ''}`}>
      <div className="meta">
        <UserLink user={c.author} />
        {c.url ? (
          <a className="faint" href={c.url} target="_blank" rel="noreferrer" title={c.createdAt}>{relTime(c.createdAt)}</a>
        ) : (
          <span className="faint">{tmp ? 'saving…' : relTime(c.createdAt)}</span>
        )}
        {c.state === 'PENDING' && <span className="chip pending" title="Only you can see this until you finish your review">Pending</span>}
        <span className="spacer" />
        {!tmp && <AddReaction subjectId={c.id} reactions={c.reactions} canReact={c.canReact} />}
        {!editing && !tmp && <CopyButton label={COPY_CONTEXT} title={contextTitle('this comment')} text={() => exportThreads([thread], c.id)} />}
        {c.viewerCanUpdate && !editing && <button className="small" onClick={() => setEditing(true)}>Edit</button>}
        {c.viewerCanDelete && !editing && (
          <button className="small danger" onClick={() => { if (confirm('Delete this comment?')) void removeComment(c.id); }}>
            Delete
          </button>
        )}
      </div>
      {editing ? (
        <Editor
          draftId={`edit:${c.id}`}
          initial={c.body}
          suggest={lines}
          submitLabel="Save"
          onSubmit={async body => {
            const ok = await editComment(c.id, body);
            if (ok) setEditing(false);
            return ok;
          }}
          onCancel={() => setEditing(false)}
        />
      ) : (
        <>
          <Body c={c} path={path} target={target} />
          <ReactionChips subjectId={c.id} reactions={c.reactions} />
        </>
      )}
    </div>
  );
}

/** `rows`: the file's diff rows, for the lines a suggestion replaces. */
export const ThreadView = memo(function ThreadView({ thread, showLocation, rows }: { thread: Thread; showLocation?: boolean; rows?: Row[] }) {
  const [open, setOpen] = useState(!thread.isResolved);
  const [replying, setReplying] = useState(false);
  const tmp = thread.id.startsWith('tmp-');
  const pendingReview = useStore(s => s.pendingReviewId);
  const replyLabel = useReviewLabel();
  const nPending = pendingIn([thread]);
  const first = thread.comments[0];
  const onNew = thread.subjectType === 'LINE' && thread.line != null && thread.side === 'RIGHT' && (thread.startSide ?? 'RIGHT') === 'RIGHT';
  const start = thread.startLine ?? thread.line ?? 0;
  const lines = useMemo(
    () => (onNew && rows && !thread.isOutdated ? newLines(rows, start, thread.line!) : null),
    [onNew, rows, thread.isOutdated, start, thread.line],
  );
  const target = useMemo(() => {
    const old = thread.quote ? quoteNewLines(thread.quote) : lines;
    return onNew && old ? { lines: old, start } : undefined;
  }, [onNew, thread.quote, lines, start]);
  const where = thread.subjectType === 'FILE'
    ? 'file'
    : thread.line != null
      ? `${thread.side === 'LEFT' ? 'old ' : ''}line ${thread.startLine && thread.startLine !== thread.line ? `${thread.startLine}–` : ''}${thread.line}`
      : `outdated · was line ${thread.originalLine ?? '?'}`;
  return (
    <div className={`thread${thread.isResolved ? ' resolved' : ''}${open ? '' : ' collapsed'}${nPending ? ' pending' : ''}`}>
      <div className="thead">
        <button className="link caret" title={open ? 'Collapse' : 'Expand'} onClick={() => setOpen(!open)}><Chevron open={open} /></button>
        {(showLocation || thread.isOutdated) && <span className="muted">{where}</span>}
        {thread.isOutdated && <span className="chip warn">outdated</span>}
        {thread.isResolved && <span className="chip">resolved</span>}
        {nPending > 0 && <span className="chip pending" title="Only you can see pending comments until you finish your review">{nPending === thread.comments.length ? 'Pending' : `${nPending} pending`}</span>}
        {!open && first && (
          <span className="muted" style={{ overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
            <b>{first.author?.login}</b>: {previewText(first.body).slice(0, 120)}
          </span>
        )}
        <span className="spacer" />
        <span className="faint">{thread.comments.length}</span>
        {thread.comments.length > 1 && !tmp && <CopyButton label="Copy thread" title={contextTitle('this thread')} text={() => exportThreads([thread])} />}
        {thread.viewerCanResolve && !thread.isResolved && (
          <button className="small" onClick={() => { setOpen(false); void setResolved(thread.id, true); }}>Resolve</button>
        )}
        {thread.viewerCanUnresolve && thread.isResolved && (
          <button className="small" onClick={() => { setOpen(true); void setResolved(thread.id, false); }}>Unresolve</button>
        )}
      </div>
      {open && thread.comments.map(c => <CommentView key={c.id} c={c} thread={thread} lines={lines} target={target} />)}
      {open && !tmp && (thread.viewerCanReply || pendingReview) && (
        replying ? (
          <Editor
            draftId={`reply:${thread.id}`}
            suggest={lines}
            submitLabel={replyLabel}
            onSubmit={async body => {
              setReplying(false);
              return reply(thread.id, body);
            }}
            onCancel={() => setReplying(false)}
          />
        ) : (
          <div className="composer">
            <input type="text" placeholder="Reply…" onFocus={() => setReplying(true)} readOnly />
          </div>
        )
      )}
    </div>
  );
});
