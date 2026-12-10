// Package server is the local HTTP server: the embedded UI, local git reviews and a GitHub API proxy that keeps
// the token out of the browser.
package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const mb = 1024 * 1024

type Options struct {
	Port    int
	Dev     bool
	Version string
	// StateDir defaults to DefaultStateDir().
	StateDir string
	Dist     fs.FS
	// GetToken defaults to DefaultToken.
	GetToken func(context.Context) (string, error)
	// APIBase defaults to https://api.github.com.
	APIBase string
	Client  *http.Client
	// OnShutdown is called by POST /api/shutdown; without it the route is 404.
	OnShutdown func()
	// OnRequest is called for every request (used to restart only when idle).
	OnRequest func()
}

type app struct {
	opts      Options
	startedAt string
	stateDir  string
	hosts     map[string]bool
	origins   map[string]bool
	snapMu    sync.Mutex
	snapshots []snapshot
	writeMu   sync.Mutex
	tokenMu   sync.Mutex
	token     *tokenCall
}

type snapshot struct {
	key   string
	blobs map[string]BlobResult
}

type tokenCall struct {
	done  chan struct{}
	value string
	err   error
}

type apiError struct {
	status  int
	message string
}

func (e *apiError) Error() string { return e.message }

func fail(status int, message string) error { return &apiError{status, message} }

var (
	errBodyTooLarge = errors.New("body-too-large")
	errSyntax       = errors.New("invalid JSON")
)

func DefaultStateDir() string {
	if dir := os.Getenv("DIFF_REVIEW_STATE_DIR"); dir != "" {
		return dir
	}
	base := os.Getenv("XDG_STATE_HOME")
	if base == "" {
		home, _ := os.UserHomeDir()
		base = filepath.Join(home, ".local", "state")
	}
	return filepath.Join(base, "diff-review")
}

func New(opts Options) http.Handler {
	if opts.StateDir == "" {
		opts.StateDir = DefaultStateDir()
	}
	if opts.GetToken == nil {
		opts.GetToken = DefaultToken
	}
	if opts.APIBase == "" {
		opts.APIBase = "https://api.github.com"
	}
	if opts.Client == nil {
		opts.Client = &http.Client{Timeout: 60 * time.Second}
	}
	if opts.Version == "" {
		opts.Version = "dev"
	}
	a := &app{opts: opts, startedAt: isoNow(), stateDir: opts.StateDir, hosts: map[string]bool{}, origins: map[string]bool{}}
	for _, host := range []string{"127.0.0.1:" + strconv.Itoa(opts.Port), "localhost:" + strconv.Itoa(opts.Port)} {
		a.hosts[host] = true
		a.origins["http://"+host] = true
	}
	if opts.Dev {
		a.origins["http://localhost:5173"] = true
		a.origins["http://127.0.0.1:5173"] = true
	}
	return a
}

func isoNow() string { return time.Now().UTC().Format("2006-01-02T15:04:05.000Z") }

func (a *app) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if a.opts.OnRequest != nil {
		a.opts.OnRequest()
	}
	if err := a.handle(w, r); err != nil {
		var ae *apiError
		status, message := http.StatusInternalServerError, "Request failed"
		switch {
		case errors.As(err, &ae):
			status, message = ae.status, ae.message
		case errors.Is(err, errSyntax):
			status = http.StatusBadRequest
		case errors.Is(err, errBodyTooLarge):
			status = http.StatusRequestEntityTooLarge
		}
		writeJSON(w, status, map[string]string{"message": message})
	}
}

func send(w http.ResponseWriter, status int, body []byte, contentType string) {
	h := w.Header()
	h.Set("Content-Type", contentType)
	if strings.HasPrefix(contentType, "text/html") {
		h.Set("Content-Security-Policy", "frame-ancestors 'none'")
		h.Set("X-Frame-Options", "DENY")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
	}
	h.Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

func marshal(value any) []byte {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(value); err != nil {
		panic(err)
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n"))
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	send(w, status, marshal(value), "application/json; charset=utf-8")
}

// readBody reads at most limit bytes of valid JSON and returns it compacted.
func readBody(r *http.Request, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, errBodyTooLarge
	}
	var out bytes.Buffer
	if err := json.Compact(&out, data); err != nil {
		return nil, errSyntax
	}
	return out.Bytes(), nil
}

func decodeBody(r *http.Request, limit int64) (any, error) {
	data, err := readBody(r, limit)
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, errSyntax
	}
	return v, nil
}

func (a *app) handle(w http.ResponseWriter, r *http.Request) error {
	if !a.hosts[r.Host] || r.Method == http.MethodOptions {
		send(w, http.StatusForbidden, []byte("Forbidden"), "text/plain; charset=utf-8")
		return nil
	}
	rawPath := r.RequestURI
	if strings.HasPrefix(rawPath, "/api/") {
		origin, hasOrigin := r.Header["Origin"]
		if r.Header.Get("X-Ghr") != "1" || (hasOrigin && !a.origins[strings.Join(origin, ", ")]) {
			send(w, http.StatusForbidden, []byte("Forbidden"), "text/plain; charset=utf-8")
			return nil
		}
		if handled, err := a.localRoutes(w, r, rawPath); handled || err != nil {
			return err
		}
		return a.github(w, r, rawPath)
	}
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"message": "Method not allowed"})
		return nil
	}
	return a.static(w, rawPath)
}

var mimeTypes = map[string]string{
	".html": "text/html; charset=utf-8", ".htm": "text/html; charset=utf-8", ".js": "text/javascript; charset=utf-8",
	".mjs": "text/javascript; charset=utf-8", ".css": "text/css; charset=utf-8",
	".json": "application/json; charset=utf-8", ".map": "application/json; charset=utf-8",
	".svg": "image/svg+xml", ".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg",
	".gif": "image/gif", ".webp": "image/webp", ".avif": "image/avif", ".ico": "image/x-icon",
	".woff": "font/woff", ".woff2": "font/woff2", ".ttf": "font/ttf", ".otf": "font/otf",
	".txt": "text/plain; charset=utf-8", ".wasm": "application/wasm", ".webmanifest": "application/manifest+json",
}

func (a *app) static(w http.ResponseWriter, rawPath string) error {
	p, err := decodeURIComponent(strings.SplitN(rawPath, "?", 2)[0])
	if err != nil {
		send(w, http.StatusBadRequest, []byte("Invalid path"), "text/plain; charset=utf-8")
		return nil
	}
	if !strings.HasPrefix(p, "/") || strings.ContainsAny(p, "\\\x00") {
		send(w, http.StatusForbidden, []byte("Forbidden"), "text/plain; charset=utf-8")
		return nil
	}
	rel := path.Clean("." + p)
	if rel == ".." || strings.HasPrefix(rel, "../") {
		send(w, http.StatusForbidden, []byte("Forbidden"), "text/plain; charset=utf-8")
		return nil
	}
	body, found := a.staticFile(rel)
	contentType := mimeTypes[strings.ToLower(path.Ext(rel))]
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	if !found && strings.HasPrefix(p, "/assets/") {
		// a page from before an update asking for its old chunks; the SPA fallback would hand it HTML as JS
		w.Header().Set("Cache-Control", "no-cache")
		send(w, http.StatusNotFound, []byte("Not found"), "text/plain; charset=utf-8")
		return nil
	}
	if !found {
		if body, found = a.staticFile("index.html"); !found {
			send(w, http.StatusInternalServerError, []byte("run npm run build"), "text/plain; charset=utf-8")
			return nil
		}
		found = false
		contentType = mimeTypes[".html"]
	}
	if found && strings.HasPrefix(p, "/assets/") {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		w.Header().Set("Cache-Control", "no-cache")
	}
	send(w, http.StatusOK, body, contentType)
	return nil
}

func (a *app) staticFile(name string) ([]byte, bool) {
	if a.opts.Dist == nil || !fs.ValidPath(name) {
		return nil, false
	}
	info, err := fs.Stat(a.opts.Dist, name)
	if err != nil || !info.Mode().IsRegular() {
		return nil, false
	}
	data, err := fs.ReadFile(a.opts.Dist, name)
	return data, err == nil
}

// decodeURIComponent fails on malformed escapes and invalid UTF-8, like JavaScript's.
func decodeURIComponent(s string) (string, error) {
	if !strings.Contains(s, "%") {
		return s, nil
	}
	var out strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '%' {
			out.WriteByte(s[i])
			continue
		}
		if i+2 >= len(s) {
			return "", errors.New("malformed URI")
		}
		n, err := strconv.ParseUint(s[i+1:i+3], 16, 8)
		if err != nil {
			return "", errors.New("malformed URI")
		}
		out.WriteByte(byte(n))
		i += 2
	}
	if !utf8.ValidString(out.String()) {
		return "", errors.New("malformed URI")
	}
	return out.String(), nil
}

// allowedPath is the allowlist of GitHub REST paths the proxy forwards.
func allowedPath(p string, diff bool) bool {
	parts := strings.Split(p, "?")
	if len(parts) > 2 {
		return false
	}
	base, query, hasQuery := parts[0], "", len(parts) == 2
	if hasQuery {
		query = parts[1]
	}
	if diff && hasQuery {
		return false
	}
	m := repoPath.FindStringSubmatch(base)
	if m == nil || m[1] == "." || m[1] == ".." || m[2] == "." || m[2] == ".." {
		return false
	}
	tail := m[3]
	if commitTail.MatchString(tail) {
		return !hasQuery || pageQuery.MatchString(query)
	}
	if treeTail.MatchString(tail) {
		return !diff && (!hasQuery || query == "recursive=1")
	}
	if hasQuery && !plainQuery.MatchString(query) {
		return false
	}
	if diff && pullTail.MatchString(tail) || !diff && pullFilesTail.MatchString(tail) {
		return true
	}
	if !strings.HasPrefix(tail, "compare/") {
		return false
	}
	refs := strings.Split(strings.TrimPrefix(tail, "compare/"), "...")
	return len(refs) == 2 && validRef(refs[0]) && validRef(refs[1])
}

var (
	repoPath      = regexp.MustCompile(`^repos/([A-Za-z0-9_.-]+)/([A-Za-z0-9_.-]+)/(.*)$`)
	commitTail    = regexp.MustCompile(`(?i)^commits/[0-9a-f]{7,40}$`)
	pageQuery     = regexp.MustCompile(`^(?:page|per_page)=\d+(?:&(?:page|per_page)=\d+)*$`)
	treeTail      = regexp.MustCompile(`(?i)^git/trees/[0-9a-f]{40}$`)
	plainQuery    = regexp.MustCompile(`^[A-Za-z0-9_=&.-]*$`)
	pullTail      = regexp.MustCompile(`^pulls/\d+$`)
	pullFilesTail = regexp.MustCompile(`^pulls/\d+(/files)?$`)
	refChars      = regexp.MustCompile(`^[A-Za-z0-9_./-]{1,250}$`)
)

// validRef: a git ref or sha as GitHub accepts it in a compare URL (no `..`, no leading `-`).
func validRef(s string) bool {
	return refChars.MatchString(s) && !strings.HasPrefix(s, "-") && !strings.Contains(s, "..")
}

func (a *app) github(w http.ResponseWriter, r *http.Request, rawPath string) error {
	if rawPath == "/api/graphql" {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"message": "Method not allowed"})
			return nil
		}
		body, err := readBody(r, mb)
		if err != nil {
			status := http.StatusBadRequest
			if errors.Is(err, errBodyTooLarge) {
				status = http.StatusRequestEntityTooLarge
			}
			writeJSON(w, status, map[string]string{"message": "Invalid JSON body"})
			return nil
		}
		resp, err := a.proxy(r.Context(), http.MethodPost, a.opts.APIBase+"/graphql", body, map[string]string{"Content-Type": "application/json"})
		if err != nil {
			return err
		}
		send(w, resp.status, resp.body, "application/json; charset=utf-8")
		return nil
	}
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"message": "Method not allowed"})
		return nil
	}
	if p, ok := strings.CutPrefix(rawPath, "/api/diff/"); ok {
		if !allowedPath(p, true) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"message": "Invalid diff path"})
			return nil
		}
		resp, err := a.proxy(r.Context(), http.MethodGet, a.opts.APIBase+"/"+p, nil, map[string]string{"Accept": "application/vnd.github.diff", "X-GitHub-Api-Version": "2022-11-28"})
		if err != nil {
			return err
		}
		send(w, resp.status, resp.body, "text/plain; charset=utf-8")
		return nil
	}
	p, ok := strings.CutPrefix(rawPath, "/api/rest/")
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"message": "Not found"})
		return nil
	}
	if !allowedPath(p, false) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": "Invalid REST path"})
		return nil
	}
	resp, err := a.proxy(r.Context(), http.MethodGet, a.opts.APIBase+"/"+p, nil, map[string]string{"Accept": "application/vnd.github+json", "X-GitHub-Api-Version": "2022-11-28"})
	if err != nil {
		return err
	}
	if resp.link != "" {
		w.Header().Set("Link", resp.link)
	}
	send(w, resp.status, resp.body, "application/json; charset=utf-8")
	return nil
}

type proxied struct {
	status int
	body   []byte
	link   string
}

// cachedToken shares one token lookup between concurrent requests and forgets it if the lookup fails.
func (a *app) cachedToken(ctx context.Context) *tokenCall {
	a.tokenMu.Lock()
	defer a.tokenMu.Unlock()
	if a.token == nil {
		call := &tokenCall{done: make(chan struct{})}
		a.token = call
		go func() {
			call.value, call.err = a.opts.GetToken(context.WithoutCancel(ctx))
			if call.err != nil {
				a.tokenMu.Lock()
				if a.token == call {
					a.token = nil
				}
				a.tokenMu.Unlock()
			}
			close(call.done)
		}()
	}
	return a.token
}

func (c *tokenCall) wait(ctx context.Context) (string, error) {
	select {
	case <-c.done:
		return c.value, c.err
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

func (a *app) proxy(ctx context.Context, method, url string, body []byte, headers map[string]string) (*proxied, error) {
	do := func(call *tokenCall) (*http.Response, error) {
		token, err := call.wait(ctx)
		if err != nil {
			return nil, err
		}
		var reader io.Reader
		if body != nil {
			reader = bytes.NewReader(body)
		}
		req, err := http.NewRequestWithContext(ctx, method, url, reader)
		if err != nil {
			return nil, err
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		req.Header.Set("Authorization", "bearer "+token)
		req.Header.Set("User-Agent", "diff-review")
		return a.opts.Client.Do(req)
	}
	original := a.cachedToken(ctx)
	resp, err := do(original)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusUnauthorized {
		_ = resp.Body.Close()
		a.tokenMu.Lock()
		if a.token == original {
			a.token = nil
		}
		a.tokenMu.Unlock()
		if resp, err = do(a.cachedToken(ctx)); err != nil {
			return nil, err
		}
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	return &proxied{status: resp.StatusCode, body: data, link: resp.Header.Get("Link")}, nil
}
