// Package update replaces the running binary with the latest GitHub release, verified against its SHA256SUMS
// (and its build provenance attestation when gh is installed).
package update

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const Repo = "mitio/diff-review"

type Updater struct {
	Current string
	Repo    string
	// BaseURL defaults to https://github.com.
	BaseURL string
	Client  *http.Client
	// Exe is the file to replace; defaults to the running executable.
	Exe string
	// Attest verifies a downloaded binary's provenance; defaults to `gh attestation verify` when gh is installed.
	// A *SkipError from it means provenance could not be checked, which is not fatal.
	Attest func(ctx context.Context, path string) error
	// Progress, when set, is told what Apply is doing.
	Progress func(Event)
}

// Apply's stages, in order.
const (
	StageDownload   = "download"
	StageProvenance = "provenance"
	StageCheck      = "check"
	StageInstall    = "install"
)

// Event is a stage starting, download progress (Bytes of Size, which is -1 when unknown), or a stage ending (Done).
type Event struct {
	Stage       string
	Bytes, Size int64
	Done        bool
	// Skipped says why provenance was not checked.
	Skipped string
}

// SkipError is returned by Attest when it cannot check provenance at all.
type SkipError struct{ Reason string }

func (e *SkipError) Error() string { return "build provenance not checked: " + e.Reason }

func (u *Updater) report(e Event) {
	if u.Progress != nil {
		u.Progress(e)
	}
}

type progressWriter struct {
	w     io.Writer
	n     int64
	size  int64
	stage string
	u     *Updater
}

func (p *progressWriter) Write(b []byte) (int, error) {
	n, err := p.w.Write(b)
	p.n += int64(n)
	p.u.report(Event{Stage: p.stage, Bytes: p.n, Size: p.size})
	return n, err
}

// Asset is the release file name for a platform.
func Asset(goos, goarch string) string { return "diff-review-" + goos + "-" + goarch }

func (u *Updater) defaults() {
	if u.Repo == "" {
		u.Repo = Repo
	}
	if u.BaseURL == "" {
		u.BaseURL = "https://github.com"
	}
	if u.Client == nil {
		u.Client = &http.Client{Timeout: 5 * time.Minute}
	}
	if u.Attest == nil {
		u.Attest = ghAttest(u.Repo)
	}
}

var tagPath = regexp.MustCompile(`/releases/tag/(v\d+\.\d+\.\d+[0-9A-Za-z.+-]*)$`)

// Latest reads the latest release's tag from github.com's redirect, which needs no API quota.
func (u *Updater) Latest(ctx context.Context) (string, error) {
	u.defaults()
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, u.BaseURL+"/"+u.Repo+"/releases/latest", nil)
	if err != nil {
		return "", err
	}
	client := *u.Client
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	resp.Body.Close()
	m := tagPath.FindStringSubmatch(resp.Header.Get("Location"))
	if m == nil {
		return "", fmt.Errorf("no release found (HTTP %d)", resp.StatusCode)
	}
	return m[1], nil
}

type semver struct {
	nums [3]int
	pre  string
}

func parse(v string) (semver, bool) {
	v = strings.TrimPrefix(v, "v")
	v, _, _ = strings.Cut(v, "+")
	core, pre, _ := strings.Cut(v, "-")
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return semver{}, false
	}
	var s semver
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return semver{}, false
		}
		s.nums[i] = n
	}
	s.pre = pre
	return s, true
}

// Newer reports whether release is a newer version than current; an unparsable current (a dev build) never updates.
func Newer(release, current string) bool {
	r, ok1 := parse(release)
	c, ok2 := parse(current)
	if !ok1 || !ok2 {
		return false
	}
	for i := range 3 {
		if r.nums[i] != c.nums[i] {
			return r.nums[i] > c.nums[i]
		}
	}
	// a release outranks its own pre-releases; pre-releases compare as strings
	if r.pre == "" || c.pre == "" {
		return r.pre == "" && c.pre != ""
	}
	return r.pre > c.pre
}

// Check returns the latest tag if it is newer than the running version, or "".
func (u *Updater) Check(ctx context.Context) (string, error) {
	tag, err := u.Latest(ctx)
	if err != nil || !Newer(tag, u.Current) {
		return "", err
	}
	return tag, nil
}

// download reports its progress as stage, unless stage is "".
func (u *Updater) download(ctx context.Context, url string, limit int64, w io.Writer, stage string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := u.Client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download %s: HTTP %d", url, resp.StatusCode)
	}
	if stage != "" {
		w = &progressWriter{w: w, size: resp.ContentLength, stage: stage, u: u}
		u.report(Event{Stage: stage, Size: resp.ContentLength})
	}
	n, err := io.Copy(w, io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return err
	}
	if n > limit {
		return fmt.Errorf("download %s: too large", url)
	}
	return nil
}

const maxSize = 200 << 20

func hexSum(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func gunzip(b []byte) ([]byte, error) {
	r, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	n, err := io.Copy(&out, io.LimitReader(r, maxSize+1))
	if err != nil {
		return nil, err
	}
	if n > maxSize {
		return nil, errors.New("too large")
	}
	return out.Bytes(), nil
}

func executable() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(exe)
}

// Apply downloads tag's binary for this platform (gzipped when the release has it), verifies it and atomically replaces the executable with it.
func (u *Updater) Apply(ctx context.Context, tag string) error {
	u.defaults()
	exe := u.Exe
	if exe == "" {
		var err error
		if exe, err = executable(); err != nil {
			return err
		}
	}
	asset := Asset(runtime.GOOS, runtime.GOARCH)
	base := u.BaseURL + "/" + u.Repo + "/releases/download/" + tag + "/"
	var sumsFile bytes.Buffer
	if err := u.download(ctx, base+"SHA256SUMS", 1<<20, &sumsFile, ""); err != nil {
		return err
	}
	sums := map[string]string{}
	scanner := bufio.NewScanner(&sumsFile)
	for scanner.Scan() {
		if fields := strings.Fields(scanner.Text()); len(fields) == 2 && len(fields[0]) == 64 {
			sums[strings.TrimPrefix(fields[1], "*")] = strings.ToLower(fields[0])
		}
	}
	// releases since v0.2.0 also ship a gzipped copy of each binary
	name := asset
	if sums[asset+".gz"] != "" {
		name = asset + ".gz"
	}
	if sums[name] == "" {
		return fmt.Errorf("%s is not in SHA256SUMS of %s", asset, tag)
	}
	var data bytes.Buffer
	if err := u.download(ctx, base+name, maxSize, &data, StageDownload); err != nil {
		return err
	}
	if got := hexSum(data.Bytes()); got != sums[name] {
		return fmt.Errorf("checksum mismatch for %s %s: got %s, want %s", name, tag, got, sums[name])
	}
	binary := data.Bytes()
	if bytes.HasPrefix(binary, []byte{0x1f, 0x8b}) {
		var err error
		if binary, err = gunzip(binary); err != nil {
			return fmt.Errorf("%s %s: %w", name, tag, err)
		}
		if want := sums[asset]; want != "" && hexSum(binary) != want {
			return fmt.Errorf("checksum mismatch for %s %s after decompressing", asset, tag)
		}
	}
	u.report(Event{Stage: StageDownload, Bytes: int64(data.Len()), Size: int64(data.Len()), Done: true})
	// left behind by an interrupted update
	if stale, _ := filepath.Glob(filepath.Join(filepath.Dir(exe), ".diff-review-update-*")); len(stale) > 0 {
		for _, f := range stale {
			if info, err := os.Stat(f); err == nil && time.Since(info.ModTime()) > time.Hour {
				_ = os.Remove(f)
			}
		}
	}
	tmp, err := os.CreateTemp(filepath.Dir(exe), ".diff-review-update-*")
	if err != nil {
		return fmt.Errorf("cannot write next to %s: %w", exe, err)
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(binary)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o755); err != nil {
		return err
	}
	u.report(Event{Stage: StageProvenance})
	var skip *SkipError
	if err := u.Attest(ctx, tmp.Name()); errors.As(err, &skip) {
		u.report(Event{Stage: StageProvenance, Done: true, Skipped: skip.Reason})
	} else if err != nil {
		return fmt.Errorf("provenance check failed for %s: %w", tag, err)
	} else {
		u.report(Event{Stage: StageProvenance, Done: true})
	}
	u.report(Event{Stage: StageCheck})
	check := exec.CommandContext(ctx, tmp.Name(), "version")
	check.Env = append(os.Environ(), "DIFF_REVIEW_NO_UPDATE=1")
	out, err := check.Output()
	if err != nil || strings.TrimSpace(string(out)) != "diff-review "+tag {
		return fmt.Errorf("downloaded %s does not run as expected: %q", tag, strings.TrimSpace(string(out)))
	}
	u.report(Event{Stage: StageCheck, Done: true})
	u.report(Event{Stage: StageInstall})
	if err := os.Rename(tmp.Name(), exe); err != nil {
		return err
	}
	u.report(Event{Stage: StageInstall, Done: true})
	return nil
}

// ghAttest checks the GitHub build provenance attestation with gh. Without a gh that can check (not installed, not
// logged in, too old for `attestation`) it returns a *SkipError, and the checksum alone is relied on.
func ghAttest(repo string) func(context.Context, string) error {
	return func(ctx context.Context, path string) error {
		gh, err := exec.LookPath("gh")
		if err != nil {
			return &SkipError{"gh is not installed"}
		}
		out, err := exec.CommandContext(ctx, gh, "attestation", "verify", path, "--repo", repo,
			"--signer-workflow", repo+"/.github/workflows/release.yml").CombinedOutput()
		if err == nil {
			return nil
		}
		text := strings.TrimSpace(string(out))
		var ee *exec.ExitError
		if errors.As(err, &ee) && (ee.ExitCode() == 4 || strings.Contains(text, "unknown command") || strings.Contains(text, "unknown flag")) {
			return &SkipError{"gh cannot check it: " + firstLine(text)}
		}
		return errors.New(text)
	}
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return line
}
