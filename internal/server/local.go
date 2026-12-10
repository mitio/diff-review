package server

import (
	"bytes"
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
)

type BlobResult struct {
	Text      *string `json:"text"`
	Binary    bool    `json:"binary"`
	Truncated bool    `json:"truncated"`
	Missing   bool    `json:"missing"`
}

type author struct {
	Name  string `json:"name"`
	Email string `json:"email"`
}

type LocalDiff struct {
	Root         string  `json:"root"`
	Range        string  `json:"range"`
	BaseOid      string  `json:"baseOid"`
	HeadOid      string  `json:"headOid"`
	MergeBaseOid string  `json:"mergeBaseOid"`
	Title        string  `json:"title"`
	Author       *author `json:"author"`
	Diff         string  `json:"diff"`
}

const emptyTree = "4b825dc642cb6eb9a060e54bf8d69288fbee4904"

func missingBlob() BlobResult   { return BlobResult{Missing: true} }
func truncatedBlob() BlobResult { return BlobResult{Truncated: true} }

func blob(data []byte) BlobResult {
	if len(data) > 5*mb {
		return truncatedBlob()
	}
	if bytes.IndexByte(data[:min(len(data), 8000)], 0) >= 0 {
		return BlobResult{Binary: true}
	}
	text := string(data)
	return BlobResult{Text: &text}
}

func hashHex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// gitBlobOid is the id git gives a blob with this content (no filters applied).
func gitBlobOid(data []byte) string {
	h := sha1.New()
	fmt.Fprintf(h, "blob %d\x00", len(data))
	h.Write(data)
	return hex.EncodeToString(h.Sum(nil))
}

type exitError struct{ code int }

func (e *exitError) Error() string { return "git exited with " + strconv.Itoa(e.code) }

// git runs git in root; with diffExit, exit code 1 (differences found) is not an error.
func git(ctx context.Context, root string, args []string, diffExit bool) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", root, "-c", "core.quotepath=off", "-c", "core.fsmonitor=false"}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0")
	var stdout limitedBuffer
	stdout.limit = 256 * mb
	cmd.Stdout = &stdout
	err := cmd.Run()
	if stdout.overflow {
		return nil, errors.New("git output too large")
	}
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			if diffExit && ee.ExitCode() == 1 {
				return stdout.Bytes(), nil
			}
			return nil, &exitError{ee.ExitCode()}
		}
		return nil, err
	}
	return stdout.Bytes(), nil
}

type limitedBuffer struct {
	bytes.Buffer
	limit    int
	overflow bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if b.Len()+len(p) > b.limit {
		b.overflow = true
		return 0, errors.New("output too large")
	}
	return b.Buffer.Write(p)
}

func repoRoot(ctx context.Context, repo any) (string, error) {
	s, ok := repo.(string)
	if !ok || !filepath.IsAbs(s) {
		return "", fail(http.StatusBadRequest, "repo must be absolute")
	}
	notRepo := fail(http.StatusNotFound, "Not a git repository root")
	root, err := filepath.EvalSymlinks(s)
	if err != nil {
		return "", notRepo
	}
	top, err := git(ctx, root, []string{"rev-parse", "--show-toplevel"}, false)
	if err != nil {
		return "", notRepo
	}
	topReal, err := filepath.EvalSymlinks(strings.TrimSpace(string(top)))
	// like Node's realpath, accept the case-insensitive macOS file system's other spellings
	if err != nil || topReal != root && !(runtime.GOOS == "darwin" && strings.EqualFold(topReal, root)) {
		return "", notRepo
	}
	return topReal, nil
}

var revisionChars = regexp.MustCompile(`^[A-Za-z0-9_./~^@{}:+-]{1,200}$`)

func revision(ctx context.Context, root, rev string) (string, error) {
	invalid := fail(http.StatusBadRequest, "Invalid revision")
	if !revisionChars.MatchString(rev) || strings.HasPrefix(rev, "-") {
		return "", invalid
	}
	out, err := git(ctx, root, []string{"rev-parse", "--verify", "--quiet", "--end-of-options", rev + "^{commit}"}, false)
	if err != nil {
		return "", invalid
	}
	return strings.TrimSpace(string(out)), nil
}

func diskBlob(root, p string, budget int) (BlobResult, int, []byte) {
	full := p
	if !filepath.IsAbs(p) {
		full = filepath.Join(root, p)
	}
	actual, err := filepath.EvalSymlinks(full)
	sep := string(filepath.Separator)
	gitDir := filepath.Join(root, ".git")
	if err != nil || !strings.HasPrefix(actual, root+sep) || actual == gitDir || strings.HasPrefix(actual, gitDir+sep) {
		return missingBlob(), 0, nil
	}
	info, err := os.Stat(actual)
	if err != nil || !info.Mode().IsRegular() {
		return missingBlob(), 0, nil
	}
	if info.Size() > int64(min(5*mb, budget)) {
		return truncatedBlob(), 0, nil
	}
	data, err := os.ReadFile(actual)
	if err != nil {
		return missingBlob(), 0, nil
	}
	if len(data) > budget {
		return truncatedBlob(), 0, nil
	}
	return blob(data), len(data), data
}

// jsQuote quotes like JSON.stringify, as git paths with special characters are written in a diff header.
func jsQuote(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			if r < 0x20 {
				fmt.Fprintf(&b, `\u%04x`, r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}

func quotePath(p string) string {
	if strings.ContainsAny(p, "\"\\\n\r\t") {
		return jsQuote(p)
	}
	return p
}

var (
	rangeDots = regexp.MustCompile(`\.\.\.?`)
	indexLine = regexp.MustCompile(`(?m)^index [0-9a-f]+\.\.([0-9a-f]{40})`)
	diffArgs  = []string{"diff", "--no-color", "--no-ext-diff", "--no-textconv", "--src-prefix=a/", "--dst-prefix=b/", "--no-relative"}
)

func (a *app) localDiff(ctx context.Context, root, rng string) (*LocalDiff, error) {
	var left, right string
	title := "Uncommitted changes"
	if rng != "" {
		title = "Changes since " + rng
	}
	var who *author
	var err error
	switch {
	case strings.HasSuffix(rng, "^!"):
		if right, err = revision(ctx, root, strings.TrimSuffix(rng, "^!")); err != nil {
			return nil, err
		}
		out, err := git(ctx, root, []string{"rev-list", "--parents", "-n", "1", right}, false)
		if err != nil {
			return nil, err
		}
		parents := strings.Split(strings.TrimSpace(string(out)), " ")
		left = emptyTree
		if len(parents) > 1 {
			left = parents[1]
		}
		out, err = git(ctx, root, []string{"show", "-s", "--format=%s%x00%an%x00%ae", right}, false)
		if err != nil {
			return nil, err
		}
		meta := strings.Split(strings.TrimRight(string(out), " \t\r\n"), "\x00")
		for len(meta) < 3 {
			meta = append(meta, "")
		}
		title, who = meta[0], &author{Name: meta[1], Email: meta[2]}
	case strings.Contains(rng, ".."):
		dots := rangeDots.FindAllStringIndex(rng, -1)
		var l, op, r string
		if len(dots) == 1 {
			l, op, r = rng[:dots[0][0]], rng[dots[0][0]:dots[0][1]], rng[dots[0][1]:]
		}
		// like git, an empty side means HEAD (`main...` = `main...HEAD`)
		if len(dots) != 1 || (l == "" && r == "") {
			return nil, fail(http.StatusBadRequest, "Invalid range")
		}
		if left, err = revision(ctx, root, cmpOr(l, "HEAD")); err != nil {
			return nil, err
		}
		if right, err = revision(ctx, root, cmpOr(r, "HEAD")); err != nil {
			return nil, err
		}
		if op == "..." {
			out, err := git(ctx, root, []string{"merge-base", left, right}, false)
			if err != nil {
				return nil, fail(http.StatusBadRequest, "No merge base")
			}
			left = strings.TrimSpace(string(out))
		}
		title = "git diff " + rng
	case rng != "":
		if left, err = revision(ctx, root, rng); err != nil {
			return nil, err
		}
	default:
		if left, err = revision(ctx, root, "HEAD"); err != nil {
			if _, err := git(ctx, root, []string{"symbolic-ref", "HEAD"}, false); err != nil {
				return nil, fail(http.StatusBadRequest, "Invalid HEAD")
			}
			left = emptyTree
		}
	}
	diff, targets, err := buildDiff(ctx, root, left, right)
	if err != nil {
		return nil, err
	}
	result := &LocalDiff{Root: root, Range: rng, BaseOid: left, HeadOid: right, MergeBaseOid: left, Title: title, Author: who, Diff: diff}
	if right != "" {
		return result, nil
	}
	// A file read after the diff may have changed since. Keep only contents whose blob id is one the diff names;
	// the others stay on the patch view.
	oids := map[string]bool{}
	for _, m := range indexLine.FindAllStringSubmatch(diff, -1) {
		oids[m[1]] = true
	}
	snap := map[string]BlobResult{}
	used := 0
	for _, p := range targets {
		result, n, raw := diskBlob(root, p, 64*mb-used)
		if raw != nil && !oids[gitBlobOid(raw)] {
			result = missingBlob()
		} else {
			used += n
		}
		snap[p] = result
	}
	result.HeadOid = "worktree:" + hashHex([]byte(diff))[:16]
	a.storeSnapshot(root+"\x00"+result.HeadOid, snap)
	return result, nil
}

func cmpOr(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}

func (a *app) storeSnapshot(key string, blobs map[string]BlobResult) {
	a.snapMu.Lock()
	defer a.snapMu.Unlock()
	a.snapshots = slices.DeleteFunc(a.snapshots, func(s snapshot) bool { return s.key == key })
	a.snapshots = append(a.snapshots, snapshot{key, blobs})
	if len(a.snapshots) > 8 {
		a.snapshots = a.snapshots[len(a.snapshots)-8:]
	}
}

func (a *app) snapshotBlob(key, p string) (BlobResult, bool) {
	a.snapMu.Lock()
	defer a.snapMu.Unlock()
	for _, s := range a.snapshots {
		if s.key == key {
			b, ok := s.blobs[p]
			return b, ok
		}
	}
	return BlobResult{}, false
}

// buildDiff returns the diff and, for a working-tree diff, the paths whose disk contents the UI may ask for.
func buildDiff(ctx context.Context, root, left, right string) (string, []string, error) {
	args := append(slices.Clone(diffArgs), "--find-renames", "--full-index", left)
	if right != "" {
		args = append(args, right)
	}
	out, err := git(ctx, root, append(args, "--"), false)
	if err != nil {
		return "", nil, err
	}
	diff := string(out)
	if right != "" {
		return diff, nil, nil
	}
	var targets []string
	seen := map[string]bool{}
	addTarget := func(p string) {
		if !seen[p] {
			seen[p] = true
			targets = append(targets, p)
		}
	}
	tracked := map[string]bool{}
	out, err = git(ctx, root, append(slices.Clone(diffArgs), "--find-renames", "--name-status", "-z", left, "--"), false)
	if err != nil {
		return "", nil, err
	}
	names := strings.Split(string(out), "\x00")
	for i := 0; i < len(names)-1; {
		status, old := names[i], names[i+1]
		i += 2
		tracked[old] = true
		target := old
		if strings.HasPrefix(status, "R") || strings.HasPrefix(status, "C") {
			if i < len(names) {
				target = names[i]
			}
			i++
		}
		tracked[target] = true
		if status != "D" {
			addTarget(target)
		}
	}
	out, err = git(ctx, root, []string{"ls-files", "--others", "--exclude-standard", "-z"}, false)
	if err != nil {
		return "", nil, err
	}
	untracked := slices.DeleteFunc(strings.Split(string(out), "\x00"), func(s string) bool { return s == "" })
	if len(untracked) > 1000 {
		untracked = untracked[:1000]
	}
	var b strings.Builder
	b.WriteString(diff)
	for _, p := range untracked {
		if tracked[p] {
			continue
		}
		info, err := os.Lstat(filepath.Join(root, p))
		if err != nil {
			return "", nil, err
		}
		addTarget(p)
		qa, qb := quotePath("a/"+p), quotePath("b/"+p)
		if info.Size() > 5*mb {
			// the content's oid makes a replaced large file a different change
			oid, err := git(ctx, root, []string{"hash-object", "--", p}, false)
			if err != nil {
				return "", nil, err
			}
			mode := "100644"
			if info.Mode()&0o111 != 0 {
				mode = "100755"
			}
			fmt.Fprintf(&b, "diff --git %s %s\nnew file mode %s\nindex %s..%s\nBinary files /dev/null and %s differ\n", qa, qb, mode, strings.Repeat("0", 40), strings.TrimSpace(string(oid)), qb)
			continue
		}
		added, err := git(ctx, root, append(slices.Clone(diffArgs), "--full-index", "--no-index", "--", "/dev/null", p), true)
		if err != nil {
			return "", nil, err
		}
		rest := ""
		if nl := bytes.IndexByte(added, '\n'); nl >= 0 {
			rest = string(added[nl:])
		} else if len(added) > 0 {
			rest = string(added[len(added)-1:])
		}
		b.WriteString("diff --git " + qa + " " + qb + rest)
	}
	return b.String(), targets, nil
}

var (
	oid40     = regexp.MustCompile(`(?i)^[0-9a-f]{40}$`)
	pasteID   = regexp.MustCompile(`^[a-f0-9]{64}$`)
	reviewKey = regexp.MustCompile(`^[a-f0-9]{64}\.json$`)
)

func (a *app) reviewPath(key string) string {
	return filepath.Join(a.stateDir, "reviews", hashHex([]byte(key))+".json")
}

func (a *app) readDoc(key string) ([]byte, error) {
	data, err := os.ReadFile(a.reviewPath(key))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !json.Valid(data) {
		return nil, errSyntax
	}
	return data, nil
}

func (a *app) localRoutes(w http.ResponseWriter, r *http.Request, rawPath string) (bool, error) {
	u, err := url.Parse(rawPath)
	if err != nil {
		return true, fail(http.StatusBadRequest, "Invalid path")
	}
	p, q, ctx := u.EscapedPath(), u.Query(), r.Context()
	method := func(expected string) error {
		if r.Method != expected {
			return fail(http.StatusMethodNotAllowed, "Method not allowed")
		}
		return nil
	}
	switch {
	case p == "/api/ping":
		if err := method(http.MethodGet); err != nil {
			return true, err
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "name": "diff-review", "version": a.opts.Version, "pid": os.Getpid(), "startedAt": a.startedAt})
	case p == "/api/shutdown" && a.opts.OnShutdown != nil:
		if err := method(http.MethodPost); err != nil {
			return true, err
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
		go a.opts.OnShutdown()
	case p == "/api/local/diff":
		if err := method(http.MethodGet); err != nil {
			return true, err
		}
		root, err := repoRoot(ctx, queryValue(q, "repo"))
		if err != nil {
			return true, err
		}
		result, err := a.localDiff(ctx, root, q.Get("range"))
		if err != nil {
			return true, err
		}
		writeJSON(w, http.StatusOK, result)
	case p == "/api/local/files":
		if err := method(http.MethodGet); err != nil {
			return true, err
		}
		rev := q.Get("rev")
		if !oid40.MatchString(rev) {
			return true, fail(http.StatusBadRequest, "Invalid revision")
		}
		root, err := repoRoot(ctx, queryValue(q, "repo"))
		if err != nil {
			return true, err
		}
		tree, err := git(ctx, root, []string{"ls-tree", "-r", "-z", "--full-tree", rev}, false)
		if err != nil {
			return true, fail(http.StatusNotFound, "Unknown revision")
		}
		paths := []string{}
		for _, entry := range strings.Split(string(tree), "\x00") {
			meta, name, ok := strings.Cut(entry, "\t")
			if fields := strings.Split(meta, " "); ok && len(fields) > 1 && fields[1] == "blob" {
				paths = append(paths, name)
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{"paths": paths})
	case p == "/api/local/blobs":
		return true, a.blobs(w, r)
	case p == "/api/paste":
		if err := method(http.MethodPost); err != nil {
			return true, err
		}
		input, err := decodeBody(r, 50*mb)
		if err != nil {
			return true, err
		}
		obj, _ := input.(map[string]any)
		diff, ok := obj["diff"].(string)
		if !ok {
			return true, fail(http.StatusBadRequest, "Invalid diff")
		}
		id := hashHex([]byte(diff))
		if err := os.MkdirAll(filepath.Join(a.stateDir, "pastes"), 0o700); err != nil {
			return true, err
		}
		if err := os.WriteFile(filepath.Join(a.stateDir, "pastes", id+".diff"), []byte(diff), 0o600); err != nil {
			return true, err
		}
		writeJSON(w, http.StatusOK, map[string]string{"id": id})
	case strings.HasPrefix(p, "/api/paste/"):
		if err := method(http.MethodGet); err != nil {
			return true, err
		}
		id := strings.TrimPrefix(p, "/api/paste/")
		if !pasteID.MatchString(id) {
			return true, fail(http.StatusBadRequest, "Invalid paste id")
		}
		data, err := os.ReadFile(filepath.Join(a.stateDir, "pastes", id+".diff"))
		if errors.Is(err, fs.ErrNotExist) {
			return true, fail(http.StatusNotFound, "Paste not found")
		}
		if err != nil {
			return true, err
		}
		send(w, http.StatusOK, data, "text/plain; charset=utf-8")
	case p == "/api/state":
		return true, a.state(w, r, q)
	case p == "/api/states":
		if err := method(http.MethodGet); err != nil {
			return true, err
		}
		return true, a.states(w)
	default:
		return false, nil
	}
	return true, nil
}

// queryValue is nil when the parameter is absent, like URLSearchParams.get.
func queryValue(q url.Values, key string) any {
	if !q.Has(key) {
		return nil
	}
	return q.Get(key)
}

func (a *app) blobs(w http.ResponseWriter, r *http.Request) error {
	if r.Method != http.MethodPost {
		return fail(http.StatusMethodNotAllowed, "Method not allowed")
	}
	input, err := decodeBody(r, 5*mb)
	if err != nil {
		return err
	}
	obj, _ := input.(map[string]any)
	specs, ok := obj["specs"].([]any)
	if !ok || len(specs) > 200 {
		return fail(http.StatusBadRequest, "Invalid specs")
	}
	root, err := repoRoot(r.Context(), obj["repo"])
	if err != nil {
		return err
	}
	results := map[string]BlobResult{}
	for _, raw := range specs {
		spec, _ := raw.(map[string]any)
		commit, okCommit := spec["commit"].(string)
		p, okPath := spec["path"].(string)
		if !okCommit || !okPath || strings.Contains(p, "\x00") || !(oid40.MatchString(commit) || strings.HasPrefix(commit, "worktree:")) {
			return fail(http.StatusBadRequest, "Invalid blob spec")
		}
		result := missingBlob()
		if strings.HasPrefix(commit, "worktree:") {
			if b, ok := a.snapshotBlob(root+"\x00"+commit, p); ok {
				result = b
			}
		} else {
			object := commit + ":" + p
			if size, err := git(r.Context(), root, []string{"cat-file", "-s", object}, false); err == nil {
				if n, err := strconv.Atoi(strings.TrimSpace(string(size))); err == nil {
					if n > 5*mb {
						result = truncatedBlob()
					} else if data, err := git(r.Context(), root, []string{"cat-file", "blob", object}, false); err == nil {
						result = blob(data)
					}
				}
			}
		}
		results[commit+":"+p] = result
	}
	writeJSON(w, http.StatusOK, results)
	return nil
}

func isObject(v any) bool {
	_, ok := v.(map[string]any)
	return ok
}

func (a *app) state(w http.ResponseWriter, r *http.Request, q url.Values) error {
	key := q.Get("key")
	if key == "" {
		return fail(http.StatusBadRequest, "Missing key")
	}
	if r.Method == http.MethodGet {
		doc, err := a.readDoc(key)
		if err != nil {
			return err
		}
		if doc == nil {
			return fail(http.StatusNotFound, "State not found")
		}
		send(w, http.StatusOK, doc, "application/json; charset=utf-8")
		return nil
	}
	if r.Method != http.MethodPut {
		return fail(http.StatusMethodNotAllowed, "Method not allowed")
	}
	input, err := decodeBody(r, 5*mb)
	if err != nil {
		return err
	}
	obj, _ := input.(map[string]any)
	doc, _ := obj["doc"].(map[string]any)
	_, threadsOK := doc["threads"].([]any)
	base, baseOK := safeInteger(obj["baseVersion"])
	if doc == nil || !threadsOK || !isObject(doc["viewed"]) || !isObject(doc["ref"]) || !baseOK || base < 0 {
		return fail(http.StatusBadRequest, "Invalid review document")
	}
	a.writeMu.Lock()
	defer a.writeMu.Unlock()
	storedRaw, err := a.readDoc(key)
	if err != nil {
		return err
	}
	stored := 0.0
	if storedRaw != nil {
		var s struct {
			Version *float64 `json:"version"`
		}
		_ = json.Unmarshal(storedRaw, &s)
		if s.Version != nil {
			stored = *s.Version
		}
	}
	if base != stored {
		storedDoc := json.RawMessage("null")
		if storedRaw != nil {
			storedDoc = storedRaw
		}
		writeJSON(w, http.StatusConflict, map[string]any{"doc": storedDoc})
		return nil
	}
	doc["key"], doc["version"], doc["updatedAt"] = key, base+1, isoNow()
	target := a.reviewPath(key)
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		return err
	}
	temp, err := os.CreateTemp(filepath.Dir(target), filepath.Base(target)+".*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	if _, err := temp.Write(marshal(doc)); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	if err := os.Rename(temp.Name(), target); err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]any{"version": base + 1})
	return nil
}

func safeInteger(v any) (float64, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	f, err := n.Float64()
	if err != nil || f != math.Trunc(f) || math.Abs(f) > 1<<53-1 {
		return 0, false
	}
	return f, true
}

type summaryRow struct {
	Key       string          `json:"key"`
	Ref       json.RawMessage `json:"ref"`
	Title     string          `json:"title"`
	UpdatedAt string          `json:"updatedAt"`
	Threads   int             `json:"threads"`
	Open      int             `json:"open"`
	Viewed    int             `json:"viewed"`
}

func (a *app) states(w http.ResponseWriter) error {
	rows := []summaryRow{}
	entries, err := os.ReadDir(filepath.Join(a.stateDir, "reviews"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	for _, entry := range entries {
		if !reviewKey.MatchString(entry.Name()) {
			continue
		}
		data, err := os.ReadFile(filepath.Join(a.stateDir, "reviews", entry.Name()))
		if err != nil {
			continue
		}
		var doc struct {
			Key       string          `json:"key"`
			Ref       json.RawMessage `json:"ref"`
			Title     string          `json:"title"`
			UpdatedAt string          `json:"updatedAt"`
			Viewed    map[string]any  `json:"viewed"`
			Threads   []struct {
				Resolved bool `json:"resolved"`
			} `json:"threads"`
		}
		// Skip unreadable reviews.
		if json.Unmarshal(data, &doc) != nil || doc.Threads == nil {
			continue
		}
		open := 0
		for _, t := range doc.Threads {
			if !t.Resolved {
				open++
			}
		}
		rows = append(rows, summaryRow{doc.Key, doc.Ref, doc.Title, doc.UpdatedAt, len(doc.Threads), open, len(doc.Viewed)})
	}
	slices.SortStableFunc(rows, func(x, y summaryRow) int { return strings.Compare(y.UpdatedAt, x.UpdatedAt) })
	writeJSON(w, http.StatusOK, rows)
	return nil
}
