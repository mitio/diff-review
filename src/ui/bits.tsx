import { useEffect, useState } from 'react';
import type { PrFile, User } from '../types.ts';
import { toast } from './store.ts';

const LETTER: Record<PrFile['status'], string> = {
  added: 'A', removed: 'D', modified: 'M', renamed: 'R', copied: 'C', changed: 'M', unchanged: '·',
};

export function StatusLetter({ status }: { status: PrFile['status'] }) {
  const l = LETTER[status];
  return <span className={`status status-${l}`} title={status}>{l}</span>;
}

export function UserLink({ user, avatar = true }: { user: User | null; avatar?: boolean }) {
  if (!user) return <span className="user">ghost</span>;
  return (
    <a className="user" href={`https://github.com/${user.login}`} target="_blank" rel="noreferrer">
      {avatar && <img className="avatar" src={user.avatarUrl} alt="" loading="lazy" />}
      {user.login}
    </a>
  );
}

const REVIEW_ICON: Record<string, string> = {
  APPROVED: 'M3 8.5 6.5 12 13 4.5',
  CHANGES_REQUESTED: 'M8 2.5v7M4.5 6h7M4.5 13h7',
  DISMISSED: 'M4 4l8 8M12 4l-8 8',
};
export function ReviewIcon({ state }: { state: string }) {
  return (
    <svg viewBox="0 0 16 16" width="14" height="14" aria-hidden="true">
      <path d={REVIEW_ICON[state] ?? 'M3 8h10'} fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" />
    </svg>
  );
}

export function MiniBar({ a, d, max }: { a: number; d: number; max: number }) {
  const total = a + d;
  const w = max > 0 ? Math.max(total > 0 ? 2 : 0, Math.round((Math.log1p(total) / Math.log1p(max)) * 30)) : 0;
  const aw = total ? Math.round((w * a) / total) : 0;
  return (
    <span className="minibar" title={`+${a} −${d}`}>
      <i className="a" style={{ width: aw }} />
      <i className="d" style={{ width: w - aw }} />
    </span>
  );
}

export function relTime(iso: string) {
  const s = (Date.now() - Date.parse(iso)) / 1000;
  if (s < 60) return 'just now';
  if (s < 3600) return `${Math.floor(s / 60)}m ago`;
  if (s < 86400) return `${Math.floor(s / 3600)}h ago`;
  if (s < 86400 * 30) return `${Math.floor(s / 86400)}d ago`;
  return new Date(iso).toISOString().slice(0, 10);
}

/** Points right when closed, down when open. */
export function Chevron({ open }: { open: boolean }) {
  return (
    <svg className={`chev${open ? ' open' : ''}`} viewBox="0 0 16 16" width="12" height="12" aria-hidden="true">
      <path d="M6 3.5 10.5 8 6 12.5" fill="none" stroke="currentColor" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round" />
    </svg>
  );
}

export function HomeIcon() {
  return (
    <svg viewBox="0 0 16 16" width="14" height="14" aria-hidden="true">
      <path
        d="M2.25 6.75 8 2l5.75 4.75v6.5a.75.75 0 0 1-.75.75H10V9.5H6V14H3a.75.75 0 0 1-.75-.75Z"
        fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinejoin="round"
      />
    </svg>
  );
}

export function WhitespaceIcon() {
  return (
    <svg viewBox="0 0 16 16" width="14" height="14" aria-hidden="true">
      <path d="M2 7.5v4h12v-4M3.5 2l9 12" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" />
    </svg>
  );
}

export function CommentIcon() {
  return (
    <svg viewBox="0 0 16 16" width="14" height="14" aria-hidden="true">
      <path
        d="M2.75 2.5h10.5a.75.75 0 0 1 .75.75v7.5a.75.75 0 0 1-.75.75H8.5L5 14v-2.5H2.75a.75.75 0 0 1-.75-.75v-7.5a.75.75 0 0 1 .75-.75Z"
        fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinejoin="round"
      />
    </svg>
  );
}

/** Copies Markdown built on click. */
export function CopyButton({ text, label, title }: { text: () => string; label: string; title: string }) {
  const [done, setDone] = useState(false);
  useEffect(() => {
    if (!done) return;
    const t = setTimeout(() => setDone(false), 1200);
    return () => clearTimeout(t);
  }, [done]);
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(text());
      setDone(true);
    } catch (e) {
      toast(`Copy failed: ${e instanceof Error ? e.message : String(e)}`, true);
    }
  };
  return <button className="small" title={title} onClick={e => { e.stopPropagation(); void copy(); }}>{done ? 'Copied' : label}</button>;
}

export const COPY_CONTEXT = 'Copy in context';
export const contextTitle = (what: string) => `Copy ${what} as Markdown with its context: e.g. to paste to an agent`;
