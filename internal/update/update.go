// Package update replaces the running binary with the latest GitHub release, verified against its SHA256SUMS
// (and its build provenance attestation when gh is installed).
package update

import (
	"bufio"
	"bytes"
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
	Attest func(ctx context.Context, path string) error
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

func (u *Updater) download(ctx context.Context, url string, limit int64, w io.Writer) error {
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
	n, err := io.Copy(w, io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return err
	}
	if n > limit {
		return fmt.Errorf("download %s: too large", url)
	}
	return nil
}

func executable() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(exe)
}

// Apply downloads tag's binary for this platform, verifies it and atomically replaces the executable with it.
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
	var sums bytes.Buffer
	if err := u.download(ctx, base+"SHA256SUMS", 1<<20, &sums); err != nil {
		return err
	}
	want := ""
	scanner := bufio.NewScanner(&sums)
	for scanner.Scan() {
		if fields := strings.Fields(scanner.Text()); len(fields) == 2 && strings.TrimPrefix(fields[1], "*") == asset {
			want = strings.ToLower(fields[0])
		}
	}
	if len(want) != 64 {
		return fmt.Errorf("%s is not in SHA256SUMS of %s", asset, tag)
	}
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
	hash := sha256.New()
	err = u.download(ctx, base+asset, 200<<20, io.MultiWriter(tmp, hash))
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if got := hex.EncodeToString(hash.Sum(nil)); got != want {
		return fmt.Errorf("checksum mismatch for %s %s: got %s, want %s", asset, tag, got, want)
	}
	if err := os.Chmod(tmp.Name(), 0o755); err != nil {
		return err
	}
	if err := u.Attest(ctx, tmp.Name()); err != nil {
		return fmt.Errorf("provenance check failed for %s: %w", tag, err)
	}
	check := exec.CommandContext(ctx, tmp.Name(), "version")
	check.Env = append(os.Environ(), "DIFF_REVIEW_NO_UPDATE=1")
	out, err := check.Output()
	if err != nil || strings.TrimSpace(string(out)) != "diff-review "+tag {
		return fmt.Errorf("downloaded %s does not run as expected: %q", tag, strings.TrimSpace(string(out)))
	}
	return os.Rename(tmp.Name(), exe)
}

// ghAttest checks the GitHub build provenance attestation with gh. Without a gh that can check (not installed, not
// logged in, too old for `attestation`) it warns and relies on the checksum alone.
func ghAttest(repo string) func(context.Context, string) error {
	return func(ctx context.Context, path string) error {
		gh, err := exec.LookPath("gh")
		if err != nil {
			return nil
		}
		out, err := exec.CommandContext(ctx, gh, "attestation", "verify", path, "--repo", repo,
			"--signer-workflow", repo+"/.github/workflows/release.yml").CombinedOutput()
		if err == nil {
			return nil
		}
		text := strings.TrimSpace(string(out))
		var ee *exec.ExitError
		if errors.As(err, &ee) && (ee.ExitCode() == 4 || strings.Contains(text, "unknown command") || strings.Contains(text, "unknown flag")) {
			fmt.Fprintf(os.Stderr, "diff-review: gh cannot check build provenance (%s); relying on SHA256SUMS\n", firstLine(text))
			return nil
		}
		return errors.New(text)
	}
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return line
}
