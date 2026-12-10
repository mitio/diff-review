// Command diff-review is a fast local UI for reviewing diffs: GitHub pull requests, commits and compares, local git
// changes and pasted diffs.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/mitio/diff-review/internal/export"
	"github.com/mitio/diff-review/internal/refs"
	"github.com/mitio/diff-review/internal/server"
	"github.com/mitio/diff-review/internal/update"
	"github.com/mitio/diff-review/internal/web"
)

// Set at build time with -ldflags "-X main.version=vX.Y.Z"; updateBase only for end-to-end tests of updating.
var version, updateBase = "dev", ""

const usage = `diff-review [<range>]           review a local git diff in the current repo ('' = uncommitted incl. untracked)
diff-review -c|--commit <rev>   one commit (<rev>^!)
diff-review <file.diff|.patch>  review a diff file;  ` + "`-`" + ` reads stdin (git diff | diff-review -)
diff-review <github-url>        PR / commit / compare URL
diff-review export [<same args>] [--all]   print the review's comments as Markdown to stdout
diff-review --print             print the URL instead of opening it
diff-review server [status|start|stop|restart]
                                the background server (started on demand)
diff-review serve [--port <n>]  run the server in the foreground
diff-review update              update to the latest release now
diff-review version             print the version

-h, --help                     show help
--port <n>                     server port (default: PORT or 7777)
--all                          include resolved comments in export

A branch named like a command (update, version, serve, server, export) needs ` + "`--`" + `: diff-review -- update
Every start checks for a newer release and switches to it; DIFF_REVIEW_NO_UPDATE=1 turns that off.
`

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string) error {
	cmd, err := parseArgs(args, func(p string) bool { info, err := os.Stat(p); return err == nil && info.Mode().IsRegular() })
	if err != nil {
		return err
	}
	switch cmd.Action {
	case "help":
		fmt.Print(usage)
		return nil
	case "version":
		fmt.Println("diff-review " + version)
		return nil
	case "update":
		return updateNow()
	}
	selfUpdate()
	port := cmd.Port
	if port == 0 {
		if port, err = envPort(); err != nil {
			return err
		}
	}
	switch cmd.Action {
	case "serve":
		return serve(port)
	case "server":
		return serverOp(cmd.Op, port)
	}
	return review(cmd, port)
}

func envPort() (int, error) {
	value := os.Getenv("PORT")
	if value == "" {
		return 7777, nil
	}
	return parsePort(value)
}

func updater() *update.Updater { return &update.Updater{Current: version, BaseURL: updateBase} }

// updatesOff for dev builds and when DIFF_REVIEW_NO_UPDATE=1.
func updatesOff() bool {
	return os.Getenv("DIFF_REVIEW_NO_UPDATE") == "1" || !update.Newer("v999.0.0", version)
}

// selfUpdate does a quick check for a newer release and, if there is one, installs it and re-runs this command with it.
func selfUpdate() {
	if updatesOff() || os.Getenv("DIFF_REVIEW_CHECKED") == "1" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	tag, err := updater().Check(ctx)
	cancel()
	if err != nil || tag == "" {
		return
	}
	if recentlyFailed(tag) {
		return
	}
	if err := install(tag); errors.Is(err, errCancelled) {
		fmt.Fprintf(os.Stderr, "diff-review: update cancelled, staying on %s\n", version)
		return
	} else if err != nil {
		fmt.Fprintf(os.Stderr, "diff-review: update failed, staying on %s (retrying in a day, or run `diff-review update`): %v\n", version, err)
		markFailed(tag)
		return
	}
	if err := reexec(); err != nil {
		fmt.Fprintf(os.Stderr, "diff-review: updated; could not restart: %v\n", err)
	}
}

func failedPath() string { return filepath.Join(server.DefaultStateDir(), "update-failed") }

// recentlyFailed: an update to tag failed in the last day, so don't download it again yet.
func recentlyFailed(tag string) bool {
	data, err := os.ReadFile(failedPath())
	if err != nil || strings.TrimSpace(string(data)) != tag {
		return false
	}
	info, err := os.Stat(failedPath())
	return err == nil && time.Since(info.ModTime()) < 24*time.Hour
}

func markFailed(tag string) {
	if os.MkdirAll(filepath.Dir(failedPath()), 0o700) == nil {
		_ = os.WriteFile(failedPath(), []byte(tag+"\n"), 0o600)
	}
}

var errCancelled = errors.New("update cancelled")

// install applies tag, showing its progress on stderr; ctrl+c cancels it with errCancelled.
func install(tag string) error {
	interrupt, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	ctx, cancel := context.WithTimeout(interrupt, 2*time.Minute)
	defer cancel()
	fmt.Fprintf(os.Stderr, "diff-review: updating %s → %s (ctrl+c to cancel)\n", version, tag)
	start := time.Now()
	p := newProgress(os.Stderr)
	u := updater()
	u.Progress = p.event
	err := u.Apply(ctx, tag)
	p.close()
	if err == nil {
		fmt.Fprintf(os.Stderr, "diff-review: updated to %s in %s\n", tag, duration(time.Since(start)))
	} else if interrupt.Err() != nil {
		err = errCancelled
	}
	return err
}

// reexec replaces this process with the (updated) executable, same arguments, without checking again.
func reexec() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		return err
	}
	return syscall.Exec(exe, os.Args, withEnv("DIFF_REVIEW_CHECKED", "1"))
}

func withEnv(key, value string) []string {
	env := slices.DeleteFunc(os.Environ(), func(kv string) bool { return strings.HasPrefix(kv, key+"=") })
	return append(env, key+"="+value)
}

// updateNow installs the latest release and restarts a running server with it.
func updateNow() error {
	if version == "dev" {
		return errors.New("a dev build does not update; install a release")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	u := updater()
	tag, err := u.Latest(ctx)
	if err != nil {
		return err
	}
	if !update.Newer(tag, version) {
		fmt.Printf("diff-review %s is the latest\n", version)
		return nil
	}
	cancel()
	if err := install(tag); err != nil {
		return err
	}
	port, err := envPort()
	if err != nil {
		return err
	}
	if info, _ := probe(port); info == nil {
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	restart := exec.Command(exe, "server", "restart")
	restart.Stdout, restart.Stderr = os.Stdout, os.Stderr
	restart.Env = withEnv("DIFF_REVIEW_CHECKED", "1")
	return restart.Run()
}

// serve runs the server in the foreground. It keeps checking for updates and, after installing one, restarts into
// it once nobody has used it for a while.
func serve(port int) error {
	var lastRequest atomic.Int64
	lastRequest.Store(time.Now().UnixNano())
	httpServer := &http.Server{Addr: "127.0.0.1:" + strconv.Itoa(port), ReadHeaderTimeout: 10 * time.Second}
	stop := make(chan struct{}, 1)
	httpServer.Handler = server.New(server.Options{
		Port: port, Dev: os.Getenv("GHR_DEV") == "1", Version: version, Dist: web.Dist(),
		OnShutdown: func() { stop <- struct{}{} },
		OnRequest:  func() { lastRequest.Store(time.Now().UnixNano()) },
	})
	restart := make(chan struct{}, 1)
	if !updatesOff() {
		go watchUpdates(&lastRequest, restart)
	}
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGINT, syscall.SIGTERM)
	errs := make(chan error, 1)
	go func() { errs <- httpServer.ListenAndServe() }()
	fmt.Printf("diff-review %s on http://127.0.0.1:%d\n", version, port)
	shutdown := func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = httpServer.Shutdown(ctx)
	}
	select {
	case err := <-errs:
		return err
	case <-stop:
		fmt.Println("diff-review stopping")
		shutdown()
	case <-signals:
		shutdown()
	case <-restart:
		fmt.Println("diff-review restarting into the update")
		shutdown()
		return reexec()
	}
	return nil
}

func watchUpdates(lastRequest *atomic.Int64, restart chan<- struct{}) {
	const idle = 5 * time.Minute
	installed := false
	for {
		if !installed {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			u := updater()
			u.Progress = func(e update.Event) {
				if e.Skipped != "" {
					fmt.Fprintf(os.Stderr, "build provenance not checked: %s\n", e.Skipped)
				}
			}
			if tag, err := u.Check(ctx); err != nil {
				fmt.Fprintf(os.Stderr, "update check failed: %v\n", err)
			} else if tag != "" && !recentlyFailed(tag) {
				if err := u.Apply(ctx, tag); err != nil {
					fmt.Fprintf(os.Stderr, "update to %s failed: %v\n", tag, err)
					markFailed(tag)
				} else {
					fmt.Printf("installed %s; restarting once idle\n", tag)
					installed = true
				}
			}
			cancel()
		}
		if installed && time.Since(time.Unix(0, lastRequest.Load())) >= idle {
			restart <- struct{}{}
			return
		}
		if installed {
			time.Sleep(time.Minute)
		} else {
			time.Sleep(6 * time.Hour)
		}
	}
}

type serverInfo struct {
	Name      string `json:"name"`
	Version   string `json:"version"`
	Pid       int    `json:"pid"`
	StartedAt string `json:"startedAt"`
}

func baseURL(port int) string { return "http://127.0.0.1:" + strconv.Itoa(port) }

func logPath() string { return filepath.Join(server.DefaultStateDir(), "server.log") }

func apiRequest(method, url string, body []byte, timeout time.Duration) (*http.Response, error) {
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequest(method, url, reader)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-Ghr", "1")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return (&http.Client{Timeout: timeout}).Do(req)
}

// probe returns the diff-review server on this port, nil if nothing listens, or an error if something else does.
func probe(port int) (*serverInfo, error) {
	resp, err := apiRequest(http.MethodGet, baseURL(port)+"/api/ping", nil, time.Second)
	if err != nil {
		return nil, nil
	}
	defer resp.Body.Close()
	var info serverInfo
	if err := json.NewDecoder(resp.Body).Decode(&info); err != nil {
		return nil, fmt.Errorf("port %d is used by something else (an old gh-review server? stop it, or use --port)", port)
	}
	if info.Name != "diff-review" {
		return nil, fmt.Errorf("port %d is used by something else", port)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, nil
	}
	return &info, nil
}

// ensureServer starts the server unless one of this version already runs; an older or newer one is replaced.
func ensureServer(port int) (string, error) {
	info, err := probe(port)
	if err != nil {
		return "", err
	}
	if info != nil && info.Version == version {
		return baseURL(port), nil
	}
	if info != nil {
		if _, err := stopServer(port); err != nil {
			return "", err
		}
	}
	if err := os.MkdirAll(server.DefaultStateDir(), 0o700); err != nil {
		return "", err
	}
	log, err := os.OpenFile(logPath(), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return "", err
	}
	defer log.Close()
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	child := exec.Command(exe, "serve", "--port", strconv.Itoa(port))
	child.Stdout, child.Stderr = log, log
	child.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	// The CLI has just checked for updates; the server checks again on its own schedule.
	child.Env = withEnv("DIFF_REVIEW_CHECKED", "1")
	if err := child.Start(); err != nil {
		return "", fmt.Errorf("server failed to start; see %s", logPath())
	}
	_ = child.Process.Release()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); {
		time.Sleep(100 * time.Millisecond)
		if info, _ := probe(port); info != nil {
			return baseURL(port), nil
		}
	}
	return "", fmt.Errorf("server failed to start; see %s", logPath())
}

func stopServer(port int) (*serverInfo, error) {
	info, err := probe(port)
	if err != nil || info == nil {
		return nil, err
	}
	resp, err := apiRequest(http.MethodPost, baseURL(port)+"/api/shutdown", nil, 5*time.Second)
	if err != nil {
		return nil, err
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("this server predates `server stop`; stop it once with: kill $(lsof -ti tcp:%d -sTCP:LISTEN)", port)
	}
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		time.Sleep(100 * time.Millisecond)
		if running, _ := probe(port); running == nil {
			return info, nil
		}
	}
	return nil, fmt.Errorf("server on port %d did not stop", port)
}

func describe(port int, info *serverInfo) string {
	since := ""
	if t, err := time.Parse(time.RFC3339, info.StartedAt); err == nil {
		since = ", since " + t.Local().Format("2006-01-02 15:04:05")
	}
	return fmt.Sprintf("running %s on %s (pid %d%s)\nlog: %s\n", info.Version, baseURL(port), info.Pid, since, logPath())
}

func serverOp(op string, port int) error {
	switch op {
	case "status":
		info, err := probe(port)
		if err != nil {
			return err
		}
		if info == nil {
			fmt.Printf("not running on port %d\n", port)
		} else {
			fmt.Print(describe(port, info))
		}
	case "stop":
		info, err := probe(port)
		if err != nil {
			return err
		}
		if info == nil {
			fmt.Printf("not running on port %d\n", port)
			return nil
		}
		if _, err := stopServer(port); err != nil {
			return err
		}
		fmt.Printf("stopped (pid %d)\n", info.Pid)
	default:
		if op == "restart" {
			if _, err := stopServer(port); err != nil {
				return err
			}
		}
		if _, err := ensureServer(port); err != nil {
			return err
		}
		info, err := probe(port)
		if err != nil || info == nil {
			return fmt.Errorf("server failed to start; see %s", logPath())
		}
		fmt.Print(describe(port, info))
	}
	return nil
}

var diffHeader = regexp.MustCompile(`(?m)^diff --git (?:"(?:[^"\\]|\\.)*"|a/.*?) ("(?:[^"\\]|\\.)*"|b/.*)$`)

func review(cmd command, port int) error {
	var ref refs.Ref
	switch cmd.Source.Kind {
	case "ref":
		ref = cmd.Source.Ref
	case "local":
		out, err := exec.Command("git", "rev-parse", "--show-toplevel").Output()
		if err != nil {
			return errors.New("not in a git repository")
		}
		repo, err := filepath.EvalSymlinks(strings.TrimSpace(string(out)))
		if err != nil {
			return errors.New("not in a git repository")
		}
		ref = refs.Ref{Kind: "local", Repo: repo, Range: cmd.Source.Range}
	default:
		var diff []byte
		var err error
		if cmd.Source.Kind == "file" {
			diff, err = os.ReadFile(cmd.Source.Path)
		} else {
			diff, err = io.ReadAll(os.Stdin)
		}
		if err != nil {
			return err
		}
		base, err := ensureServer(port)
		if err != nil {
			return err
		}
		body, _ := json.Marshal(map[string]string{"diff": string(diff)})
		resp, err := apiRequest(http.MethodPost, base+"/api/paste", body, time.Minute)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("paste failed: %d", resp.StatusCode)
		}
		var pasted struct {
			ID string `json:"id"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&pasted); err != nil {
			return err
		}
		ref = refs.Ref{Kind: "paste", ID: pasted.ID}
	}
	if cmd.Action == "export" && ref.Kind == "pr" {
		return errors.New("PR comments live on GitHub")
	}
	base, err := ensureServer(port)
	if err != nil {
		return err
	}
	if cmd.Action != "export" {
		target := base + refs.AppPath(ref)
		if cmd.Print {
			fmt.Println(target)
			return nil
		}
		opener := "xdg-open"
		if runtime.GOOS == "darwin" {
			opener = "open"
		}
		return exec.Command(opener, target).Run()
	}
	key := refs.Key(ref)
	resp, err := apiRequest(http.MethodGet, base+"/api/state?key="+url.QueryEscape(key), nil, 30*time.Second)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return fmt.Errorf("no comments stored for %s", key)
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("could not read comments: %d", resp.StatusCode)
	}
	var doc export.Doc
	if err := json.NewDecoder(resp.Body).Decode(&doc); err != nil {
		return err
	}
	fmt.Print(export.Markdown(doc, export.SourceLine(ref), fileOrder(base, ref), cmd.All))
	return nil
}

// fileOrder is the local diff's file order, or nil; it is optional.
func fileOrder(base string, ref refs.Ref) []string {
	if ref.Kind != "local" {
		return nil
	}
	q := url.Values{"repo": {ref.Repo}, "range": {ref.Range}}
	resp, err := apiRequest(http.MethodGet, base+"/api/local/diff?"+q.Encode(), nil, time.Minute)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	var local struct {
		Diff string `json:"diff"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&local) != nil {
		return nil
	}
	var order []string
	for _, m := range diffHeader.FindAllStringSubmatch(local.Diff, -1) {
		p := m[1]
		if strings.HasPrefix(p, `"`) {
			if json.Unmarshal([]byte(p), &p) != nil {
				return nil
			}
		}
		order = append(order, p[min(2, len(p)):])
	}
	return order
}
