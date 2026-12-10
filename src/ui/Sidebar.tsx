import { memo, useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import type { PrFile, TreeNode } from '../types.ts';
import { buildTree, categorize, CATEGORIES, CATEGORY_LABELS } from '../lib/categorize.ts';
import {
  addRule, closeOpened, fileHidden, pendingIn, openedFiles, isViewed, markViewed, matchesFilter, matchesFocus, toggleFileHidden, updateSettings, useStore,
  type Grouping,
} from './store.ts';
import { Chevron, MiniBar, StatusLetter } from './bits.tsx';
import { goToFile } from './nav.ts';
import { kbd } from './keys.ts';

export function Sidebar() {
  const pr = useStore(s => s.pr)!;
  const grouping = useStore(s => s.settings.grouping);
  const showHidden = useStore(s => s.settings.showHidden);
  const filter = useStore(s => s.filter);
  const focus = useStore(s => s.focus);
  const repoRules = useStore(s => s.repoRules);
  const prRules = useStore(s => s.prRules);
  const width = useStore(s => s.settings.sidebarWidth);
  const shown = useStore(s => s.settings.sidebar);

  const files = useMemo(() => {
    const rs = { repoRules, prRules };
    return pr.files.filter(f => (showHidden || !fileHidden(rs, f)) && matchesFilter(filter, f) && matchesFocus(focus, f));
  }, [pr, showHidden, filter, focus, repoRules, prRules]);
  const max = useMemo(() => Math.max(1, ...pr.files.map(f => f.additions + f.deletions)), [pr]);
  const hiddenCount = useMemo(() => pr.files.filter(f => fileHidden({ repoRules, prRules }, f)).length, [pr, repoRules, prRules]);

  let list: ReactNode;
  if (grouping === 'flat') {
    list = files.map(f => <FileRow key={f.path} f={f} max={max} depth={0} label={f.path} />);
  } else if (grouping === 'category') {
    list = CATEGORIES.map(c => {
      const fs = files.filter(f => categorize(f.path) === c);
      if (!fs.length) return null;
      return (
        <Group key={c} label={CATEGORY_LABELS[c]} files={fs} depth={0} dot={c} onHide={() => addRule({ kind: 'category', category: c })}>
          {fs.map(f => <FileRow key={f.path} f={f} max={max} depth={1} label={f.path} />)}
        </Group>
      );
    });
  } else {
    const tree = buildTree(files);
    list = tree.children.map(n => <TreeItem key={n.path} node={n} depth={0} max={max} />);
  }

  return (
    <aside className="sidebar" style={{ width }} hidden={!shown}>
      <div className="tools">
        <input
          id="file-filter"
          type="text"
          placeholder="Filter files  /"
          value={filter}
          data-1p-ignore
          onChange={e => useStore.setState({ filter: e.target.value })}
          onKeyDown={e => { if (e.key === 'Escape') { useStore.setState({ filter: '' }); (e.target as HTMLElement).blur(); } }}
        />
        <select value={grouping} onChange={e => updateSettings({ grouping: e.target.value as Grouping })} title="Group files">
          <option value="tree">Tree</option>
          <option value="category">Category</option>
          <option value="flat">Flat</option>
        </select>
        <label className="muted" title="Show hidden files" style={{ display: 'inline-flex', gap: 3, alignItems: 'center', fontSize: 12 }}>
          <input type="checkbox" checked={showHidden} onChange={e => updateSettings({ showHidden: e.target.checked })} />
          hidden{hiddenCount ? ` (${hiddenCount})` : ''}
        </label>
      </div>
      {focus && (
        <div className="tools">
          <span className="chip">only: {focus.key}</span>
          <button className="small" onClick={() => useStore.setState({ focus: null })}>clear</button>
        </div>
      )}
      <div className="list">
        {list}
        <OpenedList />
      </div>
      <Resizer />
    </aside>
  );
}

/** Files outside the diff opened with the file finder. */
function OpenedList() {
  const opened = useStore(s => s.opened);
  if (!opened.length) return null;
  return (
    <>
      <div className="frow grow" style={{ paddingLeft: 4, marginTop: 6 }}>
        <span className="fname muted" title={`Files outside the diff, opened with Go to file (${kbd('finder')})`}>Other files</span>
      </div>
      {openedFiles({ opened }).map(f => <OpenedRow key={f.path} f={f} />)}
    </>
  );
}

/** Keeps the current file's row in view as j / k or scrolling the diff move it. */
function useRevealWhenCurrent(current: boolean) {
  const ref = useRef<HTMLDivElement>(null);
  const shown = useStore(s => s.settings.sidebar);
  useEffect(() => {
    if (current && shown) ref.current?.scrollIntoView({ block: 'nearest' });
  }, [current, shown]);
  return ref;
}

function OpenedRow({ f }: { f: PrFile }) {
  const current = useStore(s => s.current === f.path);
  const nThreads = useStore(s => s.threadsByPath[f.path]?.length ?? 0);
  const nPending = useStore(s => pendingIn(s.threadsByPath[f.path]));
  const ref = useRevealWhenCurrent(current);
  return (
    <div ref={ref} className={`frow${current ? ' current' : ''}`} style={{ paddingLeft: 18 }} onClick={() => goToFile(f.path)} title={f.path}>
      <StatusLetter status={f.status} />
      <span className="fname">{f.path}</span>
      {nPending > 0 && <PendingCount n={nPending} />}
      {nThreads > 0 ? <span className="count">💬{nThreads}</span> : (
        <button className="link small" title="Close" onClick={e => { e.stopPropagation(); closeOpened(f.path); }}>×</button>
      )}
    </div>
  );
}

function PendingCount({ n }: { n: number }) {
  return <span className="count pending" title={`${n} pending comment${n === 1 ? '' : 's'}, visible only to you until you finish your review`}>✎{n}</span>;
}

function Resizer() {
  return (
    <div
      className="resizer"
      onPointerDown={e => {
        const startX = e.clientX;
        const startW = useStore.getState().settings.sidebarWidth;
        const move = (ev: PointerEvent) => {
          const w = Math.min(700, Math.max(180, startW + ev.clientX - startX));
          useStore.setState(s => ({ settings: { ...s.settings, sidebarWidth: w } }));
        };
        const up = () => {
          window.removeEventListener('pointermove', move);
          window.removeEventListener('pointerup', up);
          updateSettings({});
        };
        window.addEventListener('pointermove', move);
        window.addEventListener('pointerup', up);
      }}
    />
  );
}

function collectFiles(n: TreeNode, out: PrFile[] = []) {
  if (n.file) out.push(n.file);
  for (const c of n.children) collectFiles(c, out);
  return out;
}

function TreeItem({ node, depth, max }: { node: TreeNode; depth: number; max: number }) {
  if (node.file) return <FileRow f={node.file} max={max} depth={depth} label={node.name} />;
  const files = collectFiles(node);
  return (
    <Group label={node.name} files={files} depth={depth} onHide={() => addRule({ kind: 'glob', pattern: `${node.path}/**` })}>
      {node.children.map(c => <TreeItem key={c.path} node={c} depth={depth + 1} max={max} />)}
    </Group>
  );
}

function Group({ label, files, depth, children, dot, onHide }: {
  label: string; files: PrFile[]; depth: number; children: ReactNode; dot?: string; onHide: () => void;
}) {
  const [open, setOpen] = useState(true);
  const viewed = useStore(s => files.reduce((n, f) => n + (isViewed(s.viewed[f.path]) ? 1 : 0), 0));
  const all = viewed === files.length;
  return (
    <>
      <div className="frow grow" style={{ paddingLeft: 4 + depth * 12 }} onClick={() => setOpen(!open)}>
        <span className="caret"><Chevron open={open} /></span>
        <input
          type="checkbox"
          checked={all}
          ref={el => { if (el) el.indeterminate = viewed > 0 && !all; }}
          onClick={e => e.stopPropagation()}
          onChange={() => markViewed(files.map(f => f.path), !all)}
          title={all ? 'Mark all unviewed' : 'Mark all viewed'}
        />
        {dot && <span className="catdot" style={{ background: `var(--cat-${dot})` }} />}
        <span className="fname" title={label}>{label}</span>
        <span className="count">{viewed}/{files.length}</span>
        <button className="link small hide-link" title="Hide this group" onClick={e => { e.stopPropagation(); onHide(); }}>hide</button>
      </div>
      {open && children}
    </>
  );
}

const FileRow = memo(function FileRow({ f, max, depth, label }: { f: PrFile; max: number; depth: number; label: string }) {
  const v = useStore(s => s.viewed[f.path]);
  const current = useStore(s => s.current === f.path);
  const hidden = useStore(s => fileHidden(s, f));
  const nThreads = useStore(s => (s.threadsByPath[f.path]?.length ?? 0) + (f.previousPath ? s.threadsByPath[f.previousPath]?.length ?? 0 : 0));
  const nPending = useStore(s => pendingIn(s.threadsByPath[f.path]) + (f.previousPath ? pendingIn(s.threadsByPath[f.previousPath]) : 0));
  const ref = useRevealWhenCurrent(current);
  return (
    <div
      ref={ref}
      className={`frow${current ? ' current' : ''}${hidden ? ' hidden-file' : ''}${isViewed(v) ? ' viewed' : ''}`}
      style={{ paddingLeft: 18 + depth * 12 }}
      onClick={() => goToFile(f.path)}
      onAuxClick={e => { if (e.button === 1) toggleFileHidden(f); }}
      title={f.previousPath ? `${f.previousPath} → ${f.path}` : f.path}
    >
      <input
        type="checkbox"
        checked={isViewed(v)}
        onClick={e => e.stopPropagation()}
        onChange={e => markViewed([f.path], e.target.checked)}
      />
      <StatusLetter status={f.status} />
      <span className="fname">{label}</span>
      {v === 'DISMISSED' && <span className="warn" title="changed since viewed" style={{ color: 'var(--warn-fg)' }}>●</span>}
      {nPending > 0 && <PendingCount n={nPending} />}
      {nThreads > 0 && <span className="count">💬{nThreads}</span>}
      <MiniBar a={f.additions} d={f.deletions} max={max} />
    </div>
  );
});
