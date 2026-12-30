# diff-review

A fast local UI for reviewing diffs: GitHub pull requests, commits and compares, local git changes and pasted diffs.
It uses your `gh` login, and the token never leaves the local server.

![Reviewing pmndrs/zustand#3583: expanding lines, split view, Overview, Conversation newest and oldest first, review threads, Copy in context, find in the diff, going to a file, an emoji in a comment, the keyboard help](docs/demo.gif)

```sh
curl -fsSL https://raw.githubusercontent.com/mitio/diff-review/main/install.sh | sh
diff-review          # or `dr`: starts the background server and opens http://127.0.0.1:7777
```

One binary for macOS and Linux (arm64, amd64) with the UI built in; it needs `git`, and for GitHub reviews an
authenticated [GitHub CLI](https://cli.github.com/) (`gh auth login`) or `GH_TOKEN`. The installer puts it in
`~/.local/bin` and checks it against the release's SHA-256 sums and, if `gh` is installed, its build provenance.
Open a PR, commit or compare by replacing `https://github.com` with `http://127.0.0.1:7777` in its URL, pasting it on
the home page, or using the bookmarklet there. The home page lists the last 50 reviews you opened, with live state,
CI and review decision for PRs.

**Updates are automatic.** Every start does a quick check (one request to github.com, no data sent) and, if there
is a newer release, downloads it gzipped, installs it the same verified way and re-runs your command with it; a
background server of another version is restarted with it. The server itself checks every 6 hours and restarts into an
update once it has been idle for 5 minutes. `diff-review update` updates (and restarts the server) now;
`DIFF_REVIEW_NO_UPDATE=1` turns automatic updates off. An update shows its progress, and ctrl+c cancels it and runs
your command on the current version.

## Local reviews (commits, compares, local and pasted diffs)

Everything except PRs is reviewed locally: comments and viewed state never go to GitHub. They are stored as JSON in
`~/.local/state/diff-review` (`$XDG_STATE_HOME` or `$DIFF_REVIEW_STATE_DIR` override it). Any line can take a comment.
**Comments** in the top bar copies or downloads them as Markdown (file:line, the quoted code, your comment), ready to
hand to an agent. A file that changes after you marked it viewed shows "changed since viewed", and a comment whose
code changed is marked outdated (it moves with its code when it can).

```sh
diff-review                     # uncommitted changes in this repo, incl. untracked files
diff-review main...             # any git diff range: <rev>, a..b, a...b
diff-review -c HEAD             # one commit
git diff | diff-review -        # a diff from stdin; or: diff-review fix.patch
diff-review <github url>        # a PR, commit or compare
diff-review export [same args]  # print the comments as Markdown (--all includes resolved)
diff-review server [status|start|stop|restart]   # the background server (`serve` runs it in the foreground)
diff-review update | version
```

The CLI starts the server if it isn't running (log: `~/.local/state/diff-review/server.log`) and opens the browser;
`--print` prints the URL instead. A local diff refreshes on window focus, so you can keep it open while an agent works.

## Pull requests

- **Draft review:** click a line number to comment, drag or shift-click for a range, ⌘↵ adds the comment to your pending
  review, and pending comments are marked until you submit. **Finish review** (`f`) submits it (Comment / Approve /
  Request changes) or discards it. GitHub only accepts line
  comments inside its own diff hunks; clicking a line outside them starts a file comment that quotes the line.
- **Copy as Markdown** in Finish review copies your pending comments with the code they're on, earlier replies in each
  thread and the summary you typed, e.g. to check them with an AI before you submit.
- **Conversation** (`m` cycles Diff → Overview → Conversation): the PR description, then top-level comments and review summaries,
  newest first or oldest first. Comments posted there go out immediately, separately from your draft review.
- **Suggested changes** render as diffs. In a comment on new lines, **Suggest change** (⌘G) inserts the lines as a
  ` ```suggestion ` block to edit; it works in local reviews too.
- **Comments on / off** (`i`, or the comment button in the top bar) hides the threads in the diff; each commented
  line keeps a 💬 chip that shows just its threads, and the file header's 💬 chip shows the whole file's.
- **Reactions** on comments, review summaries and the description, as on GitHub (not on pending comments).
- **Viewed** state syncs with GitHub. **Hide** is local: per file, folder, category or glob (Overview → Hidden rules).
  Folder, category and glob rules apply to every PR in the repo.
- **Overview**: files grouped by category and by folder, with churn, viewed progress and bulk actions.
- **CI**: the checks of the head commit, failing first; the chip polls while checks are running.
- **Find** (`⌘F`) searches the diff's lines, including those not rendered yet on large diffs, and jumps to them.
  `⌘G`/`⇧⌘G` or Enter/⇧Enter step through matches; `⌘F` again in the bar opens the browser's own find.
- **Ignore whitespace** (`w`, or the button in the top bar) hides changes that are only whitespace, like `git diff -w`. Comments
  still go to the real lines. The +/− counts keep including whitespace.
- **Syntax highlighting** (`y` toggles; includes HCL / Terraform) runs in a web worker and never blocks scrolling.
- **The URL holds the view** (tab, focused group, filter, current file), so back/forward and links work.
  Unified/split, context and font size are preferences and stay as you set them.
- **Keys** (Shift applies a file key to all files): `↓ ↑`, `Space`/`⇧Space`, `J/K` half page and `g/G` scroll the view
  wherever focus is; `j/k` files, `t` go to any file, `/` filter, `m/M` views, `v` viewed +
  next, `x` collapse, `e` expand all lines, `z` outline, `c` file comment, `f` finish review, `s` split/unified,
  `[ ]` context, `- =` font, `y` highlighting, `w` whitespace, `i` comments, `h` home, `b` file list, `r` refresh, `?` help.
- **Comments** render GitHub's Markdown with syntax-highlighted code blocks, and `:` autocompletes emoji (fuzzy: `:thup` → 👍) and `@` people and teams (`@org/`) who can be mentioned in the repo.
- **Copy in context** on a comment copies it as Markdown with the PR, file, lines, code and the rest of its thread, ready
  to paste to an agent. **Copy thread** copies a whole thread, and **Copy comments** in a file's header copies its open
  threads. These work in local reviews too.

## Development

Needs Node 24+ (to build the UI) and Go. `npm run build` builds the UI into `internal/web/build/dist` and the binary
`./diff-review` (which embeds it); `npm start` builds and serves in the foreground. `npm run dev` runs the server
plus Vite with hot reload on :5173. `npm test` runs the TypeScript and Go tests, `npm run typecheck` runs `tsc` and
`go vet`. `testdata/*.json` holds golden results that both the TS UI code and its Go ports must produce.
Design and decisions: `docs/plan.md`, `docs/superpowers/specs/`.

Releases: run the **Release** workflow (it bumps the patch, minor or major version) or push a `vX.Y.Z` tag. It tests,
builds the four binaries and gzipped copies, writes `SHA256SUMS`, attests build provenance and publishes the GitHub
release; installed copies pick it up on their next start.

## How it stays fast

- A cached copy of the PR (IndexedDB) paints first; the fresh one replaces it in the background.
- GitHub's patch decides what is commentable; the rest of each file comes from the head blob, fetched in batches of
  40 through GraphQL and cached.
- Diffs render in 400-row chunks that mount near the viewport and unmount far from it.

## Security

The server binds to 127.0.0.1, holds the token, and only proxies an allowlist of GitHub endpoints. It rejects
requests without its own header or with a foreign `Host`/`Origin`, so other websites can't use it. Opening a local
review runs `git diff` in that repo, the same as running it yourself. Reviews, comments and pastes stay on disk in
`~/.local/state/diff-review`; nothing else leaves the machine.

The Go code uses only the standard library. Releases are built by GitHub Actions from a tagged commit, with
actions pinned to commit SHAs; CI runs the tests, `govulncheck`, `npm audit`, CodeQL and OpenSSF Scorecard.
Verify a binary yourself with `gh attestation verify <file> --repo mitio/diff-review`. Report vulnerabilities as
described in [SECURITY.md](SECURITY.md).

## License

MIT
