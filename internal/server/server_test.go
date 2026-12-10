package server_test

import (
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/mitio/diff-review/internal/server"
)

const emptyTree = "4b825dc642cb6eb9a060e54bf8d69288fbee4904"

func TestMain(m *testing.M) {
	for _, kv := range os.Environ() {
		if name, _, _ := strings.Cut(kv, "="); strings.HasPrefix(name, "GIT_") {
			os.Unsetenv(name)
		}
	}
	os.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	os.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	os.Exit(m.Run())
}

var api = map[string]string{"X-Ghr": "1"}

func with(base map[string]string, kv ...string) map[string]string {
	out := maps.Clone(base)
	if out == nil {
		out = map[string]string{}
	}
	for i := 0; i < len(kv); i += 2 {
		out[kv[i]] = kv[i+1]
	}
	return out
}

func dist() fstest.MapFS {
	return fstest.MapFS{
		"index.html":    {Data: []byte("<html>app</html>")},
		"assets/app.js": {Data: []byte("app()")},
	}
}

type options struct {
	dev        bool
	stateDir   string
	dist       fs.FS
	getToken   func(context.Context) (string, error)
	api        http.HandlerFunc
	onShutdown func()
}

type client struct {
	t    *testing.T
	base string
	http *http.Client
}

type response struct {
	status int
	header http.Header
	body   string
}

func start(t *testing.T, o options) *client {
	t.Helper()
	if o.stateDir == "" {
		o.stateDir = filepath.Join(t.TempDir(), "state")
	}
	if o.dist == nil {
		o.dist = dist()
	}
	if o.getToken == nil {
		o.getToken = func(context.Context) (string, error) { return "token", nil }
	}
	if o.api == nil {
		o.api = func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "{}") }
	}
	gh := httptest.NewServer(o.api)
	t.Cleanup(gh.Close)
	srv := httptest.NewServer(server.New(server.Options{
		Port: 7777, Dev: o.dev, Version: "test", StateDir: o.stateDir, Dist: o.dist,
		GetToken: o.getToken, APIBase: gh.URL, OnShutdown: o.onShutdown,
	}))
	t.Cleanup(srv.Close)
	return &client{t, srv.URL, srv.Client()}
}

// do sends target verbatim as the request URI; a Host entry in headers replaces the default 127.0.0.1:7777.
func (c *client) do(method, target string, headers map[string]string, body string) response {
	c.t.Helper()
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, c.base, rd)
	if err != nil {
		c.t.Errorf("new request: %v", err)
		return response{}
	}
	req.URL.Opaque = target
	req.Host = "127.0.0.1:7777"
	for k, v := range headers {
		if k == "Host" {
			req.Host = v
		} else {
			req.Header.Set(k, v)
		}
	}
	res, err := c.http.Do(req)
	if err != nil {
		c.t.Errorf("%s %s: %v", method, target, err)
		return response{}
	}
	defer res.Body.Close()
	data, err := io.ReadAll(res.Body)
	if err != nil {
		c.t.Errorf("%s %s: read body: %v", method, target, err)
	}
	return response{res.StatusCode, res.Header, string(data)}
}

func (c *client) get(target string, headers map[string]string) response {
	c.t.Helper()
	return c.do(http.MethodGet, target, headers, "")
}

func (c *client) blobs(repo string, specs []map[string]string) map[string]any {
	c.t.Helper()
	return obj(c.t, c.do(http.MethodPost, "/api/local/blobs", api, mustJSON(c.t, map[string]any{"repo": repo, "specs": specs})))
}

func (c *client) localDiff(repo, rng string) response {
	c.t.Helper()
	return c.get("/api/local/diff?"+url.Values{"repo": {repo}, "range": {rng}}.Encode(), api)
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func decode[T any](t *testing.T, r response) T {
	t.Helper()
	var v T
	if err := json.Unmarshal([]byte(r.body), &v); err != nil {
		t.Fatalf("decode %q (status %d): %v", r.body, r.status, err)
	}
	return v
}

func obj(t *testing.T, r response) map[string]any {
	t.Helper()
	return decode[map[string]any](t, r)
}

func expectStatus(t *testing.T, r response, want int, context ...any) {
	t.Helper()
	if r.status != want {
		t.Errorf("%v: status %d, want %d (body %.200q)", context, r.status, want, r.body)
	}
}

// matchObject is vitest's toMatchObject: every key in want must match, nested objects partially.
func matchObject(t *testing.T, got any, want map[string]any) {
	t.Helper()
	g, ok := got.(map[string]any)
	if !ok {
		t.Errorf("got %#v, want an object matching %#v", got, want)
		return
	}
	for k, v := range want {
		if w, ok := v.(map[string]any); ok {
			matchObject(t, g[k], w)
		} else if !reflect.DeepEqual(g[k], v) {
			t.Errorf("%s: got %#v, want %#v", k, g[k], v)
		}
	}
}

func field(m any, keys ...string) any {
	for _, k := range keys {
		o, _ := m.(map[string]any)
		m = o[k]
	}
	return m
}

func write(t *testing.T, path string, data string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

func mkdir(t *testing.T, path string) {
	t.Helper()
	if err := os.Mkdir(path, 0o755); err != nil {
		t.Fatal(err)
	}
}

func realTempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func run(t *testing.T, name string, args ...string) string {
	t.Helper()
	out, err := exec.Command(name, args...).Output()
	if err != nil {
		stderr := ""
		if ee, ok := err.(*exec.ExitError); ok {
			stderr = string(ee.Stderr)
		}
		t.Fatalf("%s %v: %v %s", name, args, err, stderr)
	}
	return strings.TrimSpace(string(out))
}

func gitRepo(t *testing.T) (string, func(args ...string) string) {
	t.Helper()
	repo := realTempDir(t)
	run(t, "git", "init", "-b", "main", repo)
	return repo, func(args ...string) string {
		t.Helper()
		return run(t, "git", append([]string{"-C", repo, "-c", "user.name=Test", "-c", "user.email=test@example.com"}, args...)...)
	}
}

type apiCall struct {
	uri    string
	header http.Header
	body   string
}

// record wraps a fake GitHub API handler and keeps every request it gets.
func record(respond http.HandlerFunc) (http.HandlerFunc, func() []apiCall) {
	var mu sync.Mutex
	var calls []apiCall
	handler := func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		calls = append(calls, apiCall{r.RequestURI, r.Header.Clone(), string(body)})
		mu.Unlock()
		respond(w, r)
	}
	return handler, func() []apiCall {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(calls)
	}
}

func TestRequestGuards(t *testing.T) {
	t.Run("requires an exact trusted host on every path", func(t *testing.T) {
		c := start(t, options{})
		for _, host := range []string{"evil.test", "127.0.0.1", "localhost:7777.evil", "LOCALHOST:7777"} {
			expectStatus(t, c.get("/", map[string]string{"Host": host}), 403, host)
		}
		expectStatus(t, c.get("/", map[string]string{"Host": "localhost:7777"}), 200)
	})
	t.Run("requires x-ghr and rejects foreign origins without CORS headers", func(t *testing.T) {
		c := start(t, options{})
		expectStatus(t, c.get("/api/rest/repos/o/r/pulls/1", nil), 403)
		bad := c.get("/api/rest/repos/o/r/pulls/1", with(api, "Origin", "https://evil.test"))
		expectStatus(t, bad, 403)
		for name := range bad.header {
			if strings.HasPrefix(strings.ToLower(name), "access-control-") {
				t.Errorf("unexpected CORS header %s", name)
			}
		}
	})
	t.Run("allows dev origins only in dev", func(t *testing.T) {
		for _, dev := range []bool{false, true} {
			c := start(t, options{dev: dev})
			want := 403
			if dev {
				want = 200
			}
			for _, origin := range []string{"http://localhost:5173", "http://127.0.0.1:5173"} {
				expectStatus(t, c.get("/api/rest/repos/o/r/pulls/1", with(api, "Origin", origin)), want, dev, origin)
			}
			expectStatus(t, c.get("/api/rest/repos/o/r/pulls/1", with(api, "Origin", "http://localhost:7777")), 200, dev)
		}
	})
	t.Run("rejects OPTIONS everywhere", func(t *testing.T) {
		c := start(t, options{dev: true})
		for _, path := range []string{"/", "/api/graphql"} {
			expectStatus(t, c.do(http.MethodOptions, path, api, ""), 403, path)
		}
	})
}

func TestAllowlistsExactRESTPathsAndForwardsHeadersStatusBodyAndLinks(t *testing.T) {
	handler, calls := record(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Link", `<next>; rel="next"`)
		w.WriteHeader(202)
		io.WriteString(w, `{"ok":true}`)
	})
	c := start(t, options{api: handler})
	for _, path := range []string{"repos/o/r/pulls/1", "repos/o/r/pulls/1/files?per_page=100&page=2", "repos/a.b/r-name/compare/abcdef0...0123456?per_page=1"} {
		result := c.get("/api/rest/"+path, api)
		expectStatus(t, result, 202, path)
		if result.body != `{"ok":true}` {
			t.Errorf("%s: body %q", path, result.body)
		}
		if got := result.header.Get("Link"); got != `<next>; rel="next"` {
			t.Errorf("%s: link %q", path, got)
		}
	}
	first := calls()[0]
	if first.uri != "/repos/o/r/pulls/1" {
		t.Errorf("forwarded to %q", first.uri)
	}
	for name, want := range map[string]string{"Accept": "application/vnd.github+json", "X-Github-Api-Version": "2022-11-28", "User-Agent": "diff-review"} {
		if got := first.header.Get(name); got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
	for _, path := range []string{"repos/o/r/issues/1", "repos/o/r/pulls/1/comments", "repos/o/r/pulls/1?x=%2f", "repos/o/r/pulls/1/../2"} {
		expectStatus(t, c.get("/api/rest/"+path, api), 400, path)
	}
	expectStatus(t, c.do(http.MethodPost, "/api/rest/repos/o/r/pulls/1", api, ""), 405)
}

func TestRefreshesCachedTokenOnceAfter401AndPreservesGraphQLJSON(t *testing.T) {
	var tokenCalls atomic.Int32
	getToken := func(context.Context) (string, error) {
		switch tokenCalls.Add(1) {
		case 1:
			return "old", nil
		case 2:
			return "new", nil
		}
		return "", nil
	}
	var mu sync.Mutex
	var seen []string
	respond := func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		seen = append(seen, r.Header.Get("Authorization"))
		n := len(seen)
		mu.Unlock()
		if got := r.Header.Get("User-Agent"); got != "diff-review" {
			t.Errorf("user-agent %q", got)
		}
		if got := r.Header.Get("Content-Type"); got != "application/json" {
			t.Errorf("content-type %q", got)
		}
		var parsed any
		if err := json.Unmarshal(body, &parsed); err != nil || !reflect.DeepEqual(parsed, map[string]any{"query": "{viewer{login}}"}) {
			t.Errorf("body %q", body)
		}
		if n == 1 {
			w.WriteHeader(401)
		}
		io.WriteString(w, `{"data":{}}`)
	}
	c := start(t, options{getToken: getToken, api: respond})
	for range 2 {
		expectStatus(t, c.do(http.MethodPost, "/api/graphql", api, `{"query":"{viewer{login}}"}`), 200)
	}
	if want := []string{"bearer old", "bearer new", "bearer new"}; !slices.Equal(seen, want) {
		t.Errorf("authorization %q, want %q", seen, want)
	}
	if n := tokenCalls.Load(); n != 2 {
		t.Errorf("getToken called %d times, want 2", n)
	}
}

func TestRetriesA401OnlyOnce(t *testing.T) {
	handler, calls := record(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(401)
		io.WriteString(w, `{"message":"Bad credentials"}`)
	})
	c := start(t, options{api: handler})
	expectStatus(t, c.get("/api/rest/repos/o/r/pulls/1", api), 401)
	if n := len(calls()); n != 2 {
		t.Errorf("fetched %d times, want 2", n)
	}
}

func TestRejectsInvalidOrOversizedGraphQLJSON(t *testing.T) {
	c := start(t, options{})
	expectStatus(t, c.do(http.MethodPost, "/api/graphql", api, "{"), 400)
	expectStatus(t, c.do(http.MethodPost, "/api/graphql", api, mustJSON(t, map[string]string{"query": strings.Repeat("x", 1024*1024)})), 413)
}

func TestBlocksTraversal(t *testing.T) {
	// Dist is an fs.FS (embedded in the binary), so the TS symlink-in-dist case has no counterpart.
	c := start(t, options{})
	for _, path := range []string{"/../secret.txt", "/%2e%2e/secret.txt", "/assets/%2e%2e/%2e%2e/secret.txt", "/%5c..%5csecret.txt"} {
		result := c.get(path, nil)
		expectStatus(t, result, 403, path)
		if strings.Contains(result.body, "secret") {
			t.Errorf("%s: body %q", path, result.body)
		}
	}
}

func TestServesSPAFallbackWithHTMLSecurityAndNoCacheHeaders(t *testing.T) {
	c := start(t, options{})
	for _, path := range []string{"/", "/o/r/pull/1", "/index.html"} {
		result := c.get(path, nil)
		expectStatus(t, result, 200, path)
		if result.body != "<html>app</html>" {
			t.Errorf("%s: body %q", path, result.body)
		}
		if got := result.header.Get("Content-Type"); !strings.Contains(got, "text/html") {
			t.Errorf("%s: content-type %q", path, got)
		}
		for name, want := range map[string]string{
			"Cache-Control": "no-cache", "Content-Security-Policy": "frame-ancestors 'none'", "X-Frame-Options": "DENY",
			"X-Content-Type-Options": "nosniff", "Referrer-Policy": "no-referrer",
		} {
			if got := result.header.Get(name); got != want {
				t.Errorf("%s: %s %q, want %q", path, name, got, want)
			}
		}
	}
	if missing := c.get("/assets/missing.js", nil); missing.status != http.StatusNotFound || missing.header.Get("Cache-Control") != "no-cache" {
		t.Errorf("missing asset: %d, cache-control %q", missing.status, missing.header.Get("Cache-Control"))
	}
	asset := c.get("/assets/app.js", nil)
	if got := asset.header.Get("Cache-Control"); got != "public, max-age=31536000, immutable" {
		t.Errorf("asset cache-control %q", got)
	}
	if got := asset.header.Get("Content-Type"); !strings.Contains(got, "javascript") {
		t.Errorf("asset content-type %q", got)
	}
}

func TestAsksForABuildIfTheSPAEntryIsAbsent(t *testing.T) {
	d := dist()
	delete(d, "index.html")
	result := start(t, options{dist: d}).get("/any-route", nil)
	expectStatus(t, result, 500)
	if result.body != "run npm run build" {
		t.Errorf("body %q", result.body)
	}
}

func TestDiffEndpoint(t *testing.T) {
	t.Run("proxies only whole-PR diffs with the diff media type", func(t *testing.T) {
		handler, calls := record(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "diff --git a/x b/x") })
		c := start(t, options{api: handler})
		ok := c.get("/api/diff/repos/o/r/pulls/12", api)
		expectStatus(t, ok, 200)
		if ok.body != "diff --git a/x b/x" {
			t.Errorf("body %q", ok.body)
		}
		if got := calls()[0].header.Get("Accept"); got != "application/vnd.github.diff" {
			t.Errorf("accept %q", got)
		}
		expectStatus(t, c.get("/api/diff/repos/o/r/pulls/12/files", api), 400)
		expectStatus(t, c.get("/api/diff/repos/o/r/issues/12", api), 400)
		expectStatus(t, c.get("/api/diff/repos/o/r/pulls/12", nil), 403)
	})
}

func TestReportsItsIdentityAndAcceptsCommitAndBranchComparePaths(t *testing.T) {
	c := start(t, options{})
	matchObject(t, obj(t, c.get("/api/ping", api)), map[string]any{"ok": true, "name": "diff-review"})
	for _, prefix := range []string{"rest", "diff"} {
		for _, path := range []string{"commits/abcdef0", "compare/feature/a...release/b"} {
			expectStatus(t, c.get("/api/"+prefix+"/repos/o/r/"+path, api), 200, prefix, path)
		}
		expectStatus(t, c.get("/api/"+prefix+"/repos/o/r/compare/../../x", api), 400, prefix)
	}
}

func TestRoundtripsPastesAndSerializesReviewVersions(t *testing.T) {
	c := start(t, options{})
	call := func(path, method string, data any) response {
		body := ""
		if data != nil {
			body = mustJSON(t, data)
		}
		return c.do(method, path, api, body)
	}
	id := obj(t, call("/api/paste", "POST", map[string]any{"diff": "diff text"}))["id"].(string)
	if got := call("/api/paste/"+id, "GET", nil).body; got != "diff text" {
		t.Errorf("paste %q", got)
	}
	expectStatus(t, call("/api/state?key=k", "GET", nil), 404)
	doc := map[string]any{"ref": map[string]any{"kind": "paste", "id": id}, "title": "Test", "viewed": map[string]any{"x": "hash"}, "threads": []any{}}
	statuses := make([]int, 2)
	var wg sync.WaitGroup
	for i := range statuses {
		wg.Go(func() {
			statuses[i] = call("/api/state?key=k", "PUT", map[string]any{"doc": doc, "baseVersion": 0}).status
		})
	}
	wg.Wait()
	slices.Sort(statuses)
	if !slices.Equal(statuses, []int{200, 409}) {
		t.Errorf("statuses %v", statuses)
	}
	if got := obj(t, call("/api/state?key=k", "PUT", map[string]any{"doc": doc, "baseVersion": 1})); !reflect.DeepEqual(got, map[string]any{"version": 2.0}) {
		t.Errorf("second write %v", got)
	}
	rows := decode[[]any](t, call("/api/states", "GET", nil))
	if len(rows) != 1 {
		t.Fatalf("rows %v", rows)
	}
	matchObject(t, rows[0], map[string]any{"key": "k", "threads": 0.0, "open": 0.0, "viewed": 1.0})
}

func TestDiffsStagedUntrackedUnbornAndRemovedFromIndexPathsAndSnapshotsBlobs(t *testing.T) {
	repo, git := gitRepo(t)
	c := start(t, options{})
	diff := func(rng string) response { return c.localDiff(repo, rng) }
	write(t, filepath.Join(repo, "new file.txt"), "first\n")
	unborn := obj(t, diff(""))
	if unborn["baseOid"] != emptyTree {
		t.Errorf("baseOid %v", unborn["baseOid"])
	}
	for _, want := range []string{"diff --git a/new file.txt b/new file.txt", "+++ b/new file.txt"} {
		if !strings.Contains(unborn["diff"].(string), want) {
			t.Errorf("unborn diff lacks %q:\n%s", want, unborn["diff"])
		}
	}
	git("add", ".")
	git("commit", "-m", "Root subject")
	root := git("rev-parse", "HEAD")
	matchObject(t, obj(t, diff("HEAD^!")), map[string]any{"baseOid": emptyTree, "headOid": root, "title": "Root subject", "author": map[string]any{"name": "Test", "email": "test@example.com"}})
	write(t, filepath.Join(repo, "new file.txt"), "staged\n")
	git("add", ".")
	write(t, filepath.Join(repo, "binary"), "\x01\x00\x02")
	snapshot := obj(t, diff(""))
	for _, want := range []string{"+staged", "Binary files /dev/null and b/binary differ"} {
		if !strings.Contains(snapshot["diff"].(string), want) {
			t.Errorf("snapshot diff lacks %q:\n%s", want, snapshot["diff"])
		}
	}
	write(t, filepath.Join(repo, "new file.txt"), "later\n")
	head := snapshot["headOid"].(string)
	blobs := c.blobs(repo, []map[string]string{{"commit": root, "path": "new file.txt"}, {"commit": head, "path": "new file.txt"}, {"commit": head, "path": "binary"}, {"commit": root, "path": "missing"}})
	if got := field(blobs, root+":new file.txt", "text"); got != "first\n" {
		t.Errorf("root blob %#v", got)
	}
	if got := field(blobs, head+":new file.txt", "text"); got != "staged\n" {
		t.Errorf("snapshot blob %#v", got)
	}
	matchObject(t, blobs[head+":binary"], map[string]any{"binary": true, "text": nil})
	if got := field(blobs, root+":missing", "missing"); got != true {
		t.Errorf("missing blob %#v", got)
	}
	git("rm", "--cached", "-f", "new file.txt")
	header := regexp.MustCompile(`(?m)^diff --git a/new file.txt b/new file.txt$`)
	if n := len(header.FindAllString(obj(t, diff(""))["diff"].(string), -1)); n != 1 {
		t.Errorf("%d headers for the removed-from-index file, want 1", n)
	}
	for _, rng := range []string{"-HEAD", "HEAD;id", "HEAD bad", "HEAD..-HEAD"} {
		expectStatus(t, diff(rng), 400, rng)
	}
	mkdir(t, filepath.Join(repo, "sub"))
	bad := c.get("/api/local/diff?repo="+url.QueryEscape(filepath.Join(repo, "sub")), api)
	expectStatus(t, bad, 404)
	if got := obj(t, bad)["message"]; got != "Not a git repository root" {
		t.Errorf("message %v", got)
	}
}

func TestResolvesTwoDotMergeBaseAndFirstParentCommitRanges(t *testing.T) {
	repo, git := gitRepo(t)
	c := start(t, options{})
	diff := func(rng string) map[string]any { return obj(t, c.localDiff(repo, rng)) }
	commit := func(name, content string) string {
		write(t, filepath.Join(repo, name), content)
		git("add", ".")
		git("commit", "-m", strings.TrimSuffix(content, "\n"))
		return git("rev-parse", "HEAD")
	}
	base := commit("a", "base\n")
	git("checkout", "-b", "branch")
	branch := commit("b", "branch\n")
	matchObject(t, diff("HEAD^!"), map[string]any{"baseOid": base, "headOid": branch})
	git("checkout", "main")
	main := commit("c", "main\n")
	matchObject(t, diff("main..branch"), map[string]any{"baseOid": main, "headOid": branch})
	matchObject(t, diff("main...branch"), map[string]any{"baseOid": base, "mergeBaseOid": base, "headOid": branch})
	git("checkout", "branch")
	matchObject(t, diff("main..."), map[string]any{"baseOid": base, "headOid": branch})
	matchObject(t, diff("main.."), map[string]any{"baseOid": main, "headOid": branch})
	git("checkout", "main")
	git("merge", "--no-ff", "branch", "-m", "merge")
	matchObject(t, diff("HEAD^!"), map[string]any{"baseOid": main, "headOid": git("rev-parse", "HEAD"), "title": "merge"})
}

func TestAllowsExactlyOneConcurrentWriteAtAGivenVersion(t *testing.T) {
	c := start(t, options{})
	doc := map[string]any{"ref": map[string]any{"kind": "paste", "id": strings.Repeat("a", 64)}, "title": "Concurrent", "viewed": map[string]any{}, "threads": []any{}}
	put := func(baseVersion int) response {
		return c.do(http.MethodPut, "/api/state?key=concurrent", api, mustJSON(t, map[string]any{"doc": doc, "baseVersion": baseVersion}))
	}
	results := make([]response, 2)
	var wg sync.WaitGroup
	for i := range results {
		wg.Go(func() { results[i] = put(0) })
	}
	wg.Wait()
	slices.SortFunc(results, func(a, b response) int { return a.status - b.status })
	if results[0].status != 200 || results[1].status != 409 {
		t.Fatalf("statuses %d, %d", results[0].status, results[1].status)
	}
	if got := field(obj(t, results[1]), "doc", "version"); got != 1.0 {
		t.Errorf("conflict doc version %#v", got)
	}
	if got := obj(t, put(1)); !reflect.DeepEqual(got, map[string]any{"version": 2.0}) {
		t.Errorf("second write %v", got)
	}
}

func TestHandlesUnbornHEADRootCommitsAndUntrackedPathsWithSpacesOrEscapes(t *testing.T) {
	repo, git := gitRepo(t)
	c := start(t, options{})
	diff := func(rng string) map[string]any {
		t.Helper()
		result := c.localDiff(repo, rng)
		expectStatus(t, result, 200, rng)
		return obj(t, result)
	}
	matchObject(t, diff(""), map[string]any{"baseOid": emptyTree, "diff": "", "title": "Uncommitted changes"})
	write(t, filepath.Join(repo, "staged"), "staged\n")
	git("add", ".")
	mkdir(t, filepath.Join(repo, "a b"))
	paths := []string{"a b/file", "a b/has b/ inside", "tab\tfile", "line\nfile"}
	mkdir(t, filepath.Join(repo, "a b/has b"))
	for _, p := range paths {
		write(t, filepath.Join(repo, p), "untracked\n")
	}
	local := diff("")
	text := local["diff"].(string)
	if !strings.Contains(text, "+staged") {
		t.Errorf("diff lacks +staged:\n%s", text)
	}
	if n := strings.Count(text, "+untracked"); n != 4 {
		t.Errorf("%d untracked additions, want 4:\n%s", n, text)
	}
	head := local["headOid"].(string)
	var specs []map[string]string
	for _, p := range paths {
		specs = append(specs, map[string]string{"commit": head, "path": p})
	}
	blobs := c.blobs(repo, specs)
	for _, p := range paths {
		if got := field(blobs, head+":"+p, "text"); got != "untracked\n" {
			t.Errorf("%q: %#v", p, got)
		}
	}
	git("add", ".")
	git("commit", "-m", "Root subject")
	root := diff("HEAD^!")
	matchObject(t, root, map[string]any{"baseOid": emptyTree, "mergeBaseOid": emptyTree, "title": "Root subject", "author": map[string]any{"name": "Test", "email": "test@example.com"}})
	if h, _ := root["headOid"].(string); !regexp.MustCompile(`^[a-f0-9]{40}$`).MatchString(h) {
		t.Errorf("headOid %q", h)
	}
}

func TestEnforcesRouteMethodsJSONShapeAndSeparateBodyLimits(t *testing.T) {
	dir := t.TempDir()
	c := start(t, options{})
	for _, tc := range []struct{ path, method string }{
		{"/api/ping", "POST"}, {"/api/local/diff", "POST"}, {"/api/local/blobs", "GET"}, {"/api/local/files", "POST"},
		{"/api/paste", "GET"}, {"/api/state?key=k", "POST"}, {"/api/states", "PUT"},
	} {
		result := c.do(tc.method, tc.path, api, "")
		expectStatus(t, result, 405, tc.method, tc.path)
		if _, ok := obj(t, result)["message"]; !ok {
			t.Errorf("%s %s: no message in %q", tc.method, tc.path, result.body)
		}
	}
	for _, tc := range []struct{ path, method, body string }{
		{"/api/state?key=k", "PUT", "{}"}, {"/api/paste", "POST", "{"}, {"/api/local/blobs", "POST", `{"specs":null}`},
	} {
		expectStatus(t, c.do(tc.method, tc.path, api, tc.body), 400, tc.method, tc.path)
	}
	for _, tc := range []struct{ path, method string }{{"/api/state?key=k", "PUT"}, {"/api/local/blobs", "POST"}} {
		body := mustJSON(t, map[string]string{"diff": strings.Repeat("x", 5*1024*1024)})
		expectStatus(t, c.do(tc.method, tc.path, api, body), 413, tc.path)
	}
	expectStatus(t, c.do(http.MethodPost, "/api/paste", api, mustJSON(t, map[string]string{"diff": strings.Repeat("x", 6*1024*1024)})), 200)
	expectStatus(t, c.get("/api/paste/"+strings.Repeat("f", 64), api), 404)
	expectStatus(t, c.get("/api/paste/bad", api), 400)
	expectStatus(t, c.get("/api/local/diff?repo=relative", api), 400)
	expectStatus(t, c.get("/api/local/diff?repo="+url.QueryEscape(dir), api), 404)
}

func TestTruncatesLargeBlobsAndExcludesSymlinksOutsideTheRepository(t *testing.T) {
	repo, git := gitRepo(t)
	secret := filepath.Join(realTempDir(t), "secret.txt")
	write(t, secret, "secret")
	c := start(t, options{})
	large := strings.Repeat("a", 5*1024*1024+1)
	write(t, filepath.Join(repo, "large"), large)
	write(t, filepath.Join(repo, "binary"), "\x01\x00\x02")
	write(t, filepath.Join(repo, "small"), "base\n")
	git("add", ".")
	git("commit", "-m", "base")
	oid := git("rev-parse", "HEAD")
	write(t, filepath.Join(repo, "large"), large+"b")
	write(t, filepath.Join(repo, "untracked-large"), large)
	for target, link := range map[string]string{secret: "outside", filepath.Join(repo, ".git/config"): "git-config"} {
		if err := os.Symlink(target, filepath.Join(repo, link)); err != nil {
			t.Fatal(err)
		}
	}
	local := obj(t, c.get("/api/local/diff?repo="+url.QueryEscape(repo), api))
	if !strings.Contains(local["diff"].(string), "Binary files /dev/null and b/untracked-large differ") {
		t.Errorf("diff lacks the large untracked file")
	}
	head := local["headOid"].(string)
	specs := []map[string]string{{"commit": oid, "path": "large"}, {"commit": oid, "path": "binary"}, {"commit": oid, "path": "absent"}}
	for _, p := range []string{"large", "untracked-large", "outside", "git-config", "absent"} {
		specs = append(specs, map[string]string{"commit": head, "path": p})
	}
	specs = append(specs, map[string]string{"commit": "worktree:0000000000000000", "path": "small"})
	result := c.blobs(repo, specs)
	matchObject(t, result[oid+":large"], map[string]any{"truncated": true, "text": nil, "missing": false})
	matchObject(t, result[oid+":binary"], map[string]any{"binary": true, "text": nil})
	matchObject(t, result[oid+":absent"], map[string]any{"missing": true})
	for _, p := range []string{"large", "untracked-large"} {
		matchObject(t, result[head+":"+p], map[string]any{"truncated": true})
	}
	for _, p := range []string{"outside", "git-config", "absent"} {
		matchObject(t, result[head+":"+p], map[string]any{"missing": true})
	}
	matchObject(t, result["worktree:0000000000000000:small"], map[string]any{"missing": true})
}

func TestListsReviewsNewestFirstCountsResolutionAndSkipsBrokenFiles(t *testing.T) {
	stateDir := filepath.Join(t.TempDir(), "state")
	c := start(t, options{stateDir: stateDir})
	save := func(key string) {
		doc := map[string]any{"title": key, "ref": map[string]any{"kind": "paste", "id": key}, "viewed": map[string]any{"a": "x", "b": "y"}, "threads": []any{map[string]any{"resolved": true}, map[string]any{"resolved": false}}}
		expectStatus(t, c.do(http.MethodPut, "/api/state?key="+key, api, mustJSON(t, map[string]any{"baseVersion": 0, "doc": doc})), 200, key)
	}
	save("old")
	time.Sleep(5 * time.Millisecond)
	save("new")
	write(t, filepath.Join(stateDir, "reviews", strings.Repeat("0", 64)+".json"), "{")
	rows := decode[[]map[string]any](t, c.get("/api/states", api))
	var keys []string
	for _, row := range rows {
		keys = append(keys, row["key"].(string))
	}
	if !slices.Equal(keys, []string{"new", "old"}) {
		t.Fatalf("keys %q", keys)
	}
	matchObject(t, rows[0], map[string]any{"threads": 2.0, "open": 1.0, "viewed": 2.0})
}

func TestKeepsOnlyTheEightLatestWorktreeSnapshots(t *testing.T) {
	repo, _ := gitRepo(t)
	c := start(t, options{})
	var heads []string
	for i := range 9 {
		write(t, filepath.Join(repo, "a"), string(rune('0'+i))+"\n")
		heads = append(heads, obj(t, c.get("/api/local/diff?repo="+url.QueryEscape(repo), api))["headOid"].(string))
	}
	var specs []map[string]string
	for _, h := range []string{heads[0], heads[1], heads[8]} {
		specs = append(specs, map[string]string{"commit": h, "path": "a"})
	}
	blobs := c.blobs(repo, specs)
	if got := field(blobs, heads[0]+":a", "missing"); got != true {
		t.Errorf("oldest snapshot %#v", blobs[heads[0]+":a"])
	}
	if got := field(blobs, heads[1]+":a", "text"); got != "1\n" {
		t.Errorf("second snapshot %#v", got)
	}
	if got := field(blobs, heads[8]+":a", "text"); got != "8\n" {
		t.Errorf("latest snapshot %#v", got)
	}
}

func TestReturnsMissingForUnknownWorktreeIdentifiers(t *testing.T) {
	repo, _ := gitRepo(t)
	c := start(t, options{})
	response := c.do(http.MethodPost, "/api/local/blobs", api, mustJSON(t, map[string]any{"repo": repo, "specs": []any{map[string]string{"commit": "worktree:unknown", "path": "a"}}}))
	expectStatus(t, response, 200)
	want := map[string]any{"text": nil, "binary": false, "truncated": false, "missing": true}
	if got := obj(t, response)["worktree:unknown:a"]; !reflect.DeepEqual(got, want) {
		t.Errorf("got %#v", got)
	}
}

func TestIgnoresPrefixConfigAndGivesLargeUntrackedFilesAContentIdentity(t *testing.T) {
	repo, git := gitRepo(t)
	c := start(t, options{})
	diff := func() map[string]any { return obj(t, c.localDiff(repo, "")) }
	write(t, filepath.Join(repo, "x"), "one\n")
	git("add", ".")
	git("commit", "-m", "x")
	git("config", "diff.mnemonicPrefix", "true")
	git("config", "diff.noprefix", "true")
	write(t, filepath.Join(repo, "x"), "two\n")
	big := filepath.Join(repo, "big.bin")
	write(t, big, strings.Repeat("\x01", 6*1024*1024))
	first := diff()
	for _, want := range []string{"diff --git a/x b/x", "+++ b/x"} {
		if !strings.Contains(first["diff"].(string), want) {
			t.Errorf("diff lacks %q", want)
		}
	}
	head := first["headOid"].(string)
	if got := field(c.blobs(repo, []map[string]string{{"commit": head, "path": "x"}}), head+":x", "text"); got != "two\n" {
		t.Errorf("blob %#v", got)
	}
	write(t, big, strings.Repeat("\x02", 6*1024*1024))
	second := diff()
	if second["headOid"] == first["headOid"] {
		t.Errorf("headOid unchanged after replacing the large file")
	}
	if !regexp.MustCompile(`(?m)^index 0{40}\.\.[0-9a-f]{40}$`).MatchString(second["diff"].(string)) {
		t.Errorf("no content index line:\n%s", second["diff"])
	}
}

func TestServesOnlySnapshotContentsTheDiffDescribesAndLargeUntrackedFilesCarryTheirMode(t *testing.T) {
	repo, git := gitRepo(t)
	c := start(t, options{})
	write(t, filepath.Join(repo, "x"), "one\n")
	git("add", ".")
	git("commit", "-m", "x")
	write(t, filepath.Join(repo, "x"), "two\n")
	git("config", "core.autocrlf", "true")
	write(t, filepath.Join(repo, "crlf"), "a\r\n")
	big := filepath.Join(repo, "big.bin")
	write(t, big, strings.Repeat("\x01", 6*1024*1024))
	diff := func() map[string]any { return obj(t, c.localDiff(repo, "")) }
	first := diff()
	head := first["headOid"].(string)
	blobs := c.blobs(repo, []map[string]string{{"commit": head, "path": "x"}, {"commit": head, "path": "crlf"}})
	if got := field(blobs, head+":x", "text"); got != "two\n" {
		t.Errorf("x %#v", got)
	}
	// git normalises CRLF before hashing, so the raw file is not what the diff describes: no contents for it
	if got := field(blobs, head+":crlf", "missing"); got != true {
		t.Errorf("crlf %#v", blobs[head+":crlf"])
	}
	if err := os.Chmod(big, 0o755); err != nil {
		t.Fatal(err)
	}
	second := diff()
	if second["headOid"] == first["headOid"] {
		t.Errorf("headOid unchanged after chmod")
	}
	if !strings.Contains(second["diff"].(string), "new file mode 100755") {
		t.Errorf("no executable mode in diff")
	}
}

func TestAllowsOnlyExactRESTTreePathsAndRecursiveQueries(t *testing.T) {
	handler, calls := record(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"tree":[]}`)
	})
	c := start(t, options{api: handler})
	tree := "repos/o/r/git/trees/" + strings.Repeat("Ab", 20)
	for _, suffix := range []string{"", "?recursive=1"} {
		expectStatus(t, c.get("/api/rest/"+tree+suffix, api), 200, suffix)
	}
	if n := len(calls()); n != 2 {
		t.Errorf("%d calls, want 2", n)
	}
	for _, suffix := range []string{"?", "?recursive=0", "?other=1", "?recursive=1&other=1", "?recursive=1&recursive=1"} {
		expectStatus(t, c.get("/api/rest/"+tree+suffix, api), 400, suffix)
	}
	expectStatus(t, c.get("/api/rest/repos/o/r/git/trees/abcdef0", api), 400)
	for _, suffix := range []string{"", "?recursive=1"} {
		expectStatus(t, c.get("/api/diff/"+tree+suffix, api), 400, "diff", suffix)
	}
	if n := len(calls()); n != 2 {
		t.Errorf("%d calls, want 2", n)
	}
}

func TestListsRawBlobPathsInGitOrderExcludingGitlinks(t *testing.T) {
	repo, git := gitRepo(t)
	dir := t.TempDir()
	c := start(t, options{})
	files := func(rev string) response {
		return c.get("/api/local/files?"+url.Values{"repo": {repo}, "rev": {rev}}.Encode(), api)
	}
	empty := files(emptyTree)
	expectStatus(t, empty, 200)
	if empty.body != `{"paths":[]}` {
		t.Errorf("empty tree %q", empty.body)
	}
	mkdir(t, filepath.Join(repo, "nested"))
	paths := []string{"a space.txt", "nested/tab\tfile", "z\nfile"}
	for _, p := range paths {
		write(t, filepath.Join(repo, p), "content")
	}
	git("add", ".")
	git("commit", "-m", "files")
	first := git("rev-parse", "HEAD")
	git("update-index", "--add", "--cacheinfo", "160000,"+first+",sub")
	git("commit", "-m", "gitlink")
	for _, rev := range []string{git("rev-parse", "HEAD"), git("rev-parse", "HEAD^{tree}")} {
		result := files(rev)
		expectStatus(t, result, 200, rev)
		if got := decode[map[string][]string](t, result)["paths"]; !slices.Equal(got, paths) {
			t.Errorf("%s: paths %q", rev, got)
		}
	}
	for _, rev := range []string{"", "HEAD", "abcdef0", strings.Repeat("-", 40), strings.Repeat("g", 40)} {
		result := files(rev)
		expectStatus(t, result, 400, rev)
		if result.body != `{"message":"Invalid revision"}` {
			t.Errorf("%q: body %q", rev, result.body)
		}
	}
	for _, rev := range []string{strings.Repeat("f", 40), git("rev-parse", "HEAD:a space.txt")} {
		result := files(rev)
		expectStatus(t, result, 404, rev)
		if result.body != `{"message":"Unknown revision"}` {
			t.Errorf("%q: body %q", rev, result.body)
		}
	}
	expectStatus(t, c.get("/api/local/files?repo=relative&rev="+first, api), 400)
	expectStatus(t, c.get("/api/local/files?"+url.Values{"repo": {dir}, "rev": {first}}.Encode(), api), 404)
}

func TestReportsItsPidAndShutsDownOnlyWhenTheProcessAllows(t *testing.T) {
	var calls atomic.Int32
	called := make(chan struct{}, 1)
	c := start(t, options{onShutdown: func() {
		calls.Add(1)
		called <- struct{}{}
	}})
	matchObject(t, obj(t, c.get("/api/ping", api)), map[string]any{"name": "diff-review", "pid": float64(os.Getpid())})
	expectStatus(t, c.get("/api/shutdown", api), 405)
	expectStatus(t, c.do(http.MethodPost, "/api/shutdown", nil, ""), 403)
	if n := calls.Load(); n != 0 {
		t.Fatalf("onShutdown called %d times before the allowed request", n)
	}
	expectStatus(t, c.do(http.MethodPost, "/api/shutdown", api, ""), 200)
	select {
	case <-called:
	case <-time.After(5 * time.Second):
		t.Fatal("onShutdown not called")
	}
	if n := calls.Load(); n != 1 {
		t.Errorf("onShutdown called %d times, want 1", n)
	}
	plain := start(t, options{})
	if result := plain.do(http.MethodPost, "/api/shutdown", api, ""); result.status == 200 {
		t.Errorf("shutdown without OnShutdown returned 200")
	}
}
