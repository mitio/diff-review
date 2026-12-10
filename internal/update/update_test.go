package update

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestNewer(t *testing.T) {
	cases := []struct {
		release, current string
		want             bool
	}{
		{"v1.2.4", "v1.2.3", true}, {"v1.10.0", "v1.9.9", true}, {"v2.0.0", "v1.99.99", true},
		{"v1.2.3", "v1.2.3", false}, {"v1.2.2", "v1.2.3", false},
		{"v1.2.3", "v1.2.3-rc.1", true}, {"v1.2.3-rc.1", "v1.2.3", false}, {"v1.2.3-rc.2", "v1.2.3-rc.1", true},
		{"v9.9.9", "dev", false}, {"latest", "v1.0.0", false},
	}
	for _, c := range cases {
		if got := Newer(c.release, c.current); got != c.want {
			t.Errorf("Newer(%q, %q) = %v, want %v", c.release, c.current, got, c.want)
		}
	}
}

type release struct {
	tag, binary, gz, sums string
	missing               bool
}

func serve(t *testing.T, r release) string {
	t.Helper()
	asset := Asset(runtime.GOOS, runtime.GOARCH)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case "/o/r/releases/latest":
			if r.missing {
				http.NotFound(w, req)
				return
			}
			w.Header().Set("Location", "https://example.test/o/r/releases/tag/"+r.tag)
			w.WriteHeader(http.StatusFound)
		case "/o/r/releases/download/" + r.tag + "/SHA256SUMS":
			_, _ = w.Write([]byte(r.sums))
		case "/o/r/releases/download/" + r.tag + "/" + asset:
			_, _ = w.Write([]byte(r.binary))
		case "/o/r/releases/download/" + r.tag + "/" + asset + ".gz":
			_, _ = w.Write([]byte(r.gz))
		default:
			http.NotFound(w, req)
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func script(version string) string { return "#!/bin/sh\necho 'diff-review " + version + "'\n" }

func sum(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

func gz(s string) string {
	var b bytes.Buffer
	w := gzip.NewWriter(&b)
	_, _ = w.Write([]byte(s))
	_ = w.Close()
	return b.String()
}

func newUpdater(t *testing.T, base string) (*Updater, string) {
	t.Helper()
	exe := filepath.Join(t.TempDir(), "diff-review")
	if err := os.WriteFile(exe, []byte(script("v1.0.0")), 0o755); err != nil {
		t.Fatal(err)
	}
	return &Updater{Current: "v1.0.0", Repo: "o/r", BaseURL: base, Exe: exe, Attest: func(context.Context, string) error { return nil }}, exe
}

func TestCheckAndApply(t *testing.T) {
	bin := script("v1.1.0")
	asset := Asset(runtime.GOOS, runtime.GOARCH)
	u, exe := newUpdater(t, serve(t, release{tag: "v1.1.0", binary: bin, sums: sum("other") + "  other\n" + sum(bin) + "  " + asset + "\n"}))
	tag, err := u.Check(context.Background())
	if err != nil || tag != "v1.1.0" {
		t.Fatalf("Check = %q, %v", tag, err)
	}
	if err := u.Apply(context.Background(), tag); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(exe); string(got) != bin {
		t.Fatalf("exe not replaced: %q", got)
	}
	if info, _ := os.Stat(exe); info.Mode().Perm() != 0o755 {
		t.Errorf("mode = %v", info.Mode())
	}
	if leftovers, _ := filepath.Glob(filepath.Join(filepath.Dir(exe), ".diff-review-update-*")); len(leftovers) > 0 {
		t.Errorf("temp files left: %v", leftovers)
	}
}

func TestApplyPrefersGzip(t *testing.T) {
	bin := script("v1.1.0")
	asset := Asset(runtime.GOOS, runtime.GOARCH)
	// the plain binary is listed but not served: only the .gz can succeed
	u, exe := newUpdater(t, serve(t, release{tag: "v1.1.0", gz: gz(bin), sums: sum(bin) + "  " + asset + "\n" + sum(gz(bin)) + "  " + asset + ".gz\n"}))
	var steps []string
	u.Progress = func(e Event) {
		switch {
		case e.Done:
			steps = append(steps, e.Stage+" done")
		case e.Bytes == 0:
			steps = append(steps, e.Stage)
		}
	}
	if err := u.Apply(context.Background(), "v1.1.0"); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(exe); string(got) != bin {
		t.Fatalf("exe not replaced: %q", got)
	}
	want := "download,download done,provenance,provenance done,check,check done,install,install done"
	if got := strings.Join(steps, ","); got != want {
		t.Errorf("progress = %s\nwant %s", got, want)
	}
}

func TestApplyWithoutProvenance(t *testing.T) {
	bin := script("v1.1.0")
	u, exe := newUpdater(t, serve(t, release{tag: "v1.1.0", binary: bin, sums: sum(bin) + "  " + Asset(runtime.GOOS, runtime.GOARCH) + "\n"}))
	u.Attest = func(context.Context, string) error { return &SkipError{"gh is not installed"} }
	skipped := ""
	u.Progress = func(e Event) {
		if e.Skipped != "" {
			skipped = e.Skipped
		}
	}
	if err := u.Apply(context.Background(), "v1.1.0"); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(exe); string(got) != bin || skipped != "gh is not installed" {
		t.Errorf("exe %q, skipped %q", got, skipped)
	}
}

func TestCheckFindsNothingNewer(t *testing.T) {
	u, _ := newUpdater(t, serve(t, release{tag: "v1.0.0"}))
	if tag, err := u.Check(context.Background()); err != nil || tag != "" {
		t.Errorf("Check = %q, %v", tag, err)
	}
	u, _ = newUpdater(t, serve(t, release{missing: true}))
	if _, err := u.Check(context.Background()); err == nil {
		t.Error("no release: want error")
	}
}

func TestApplyRefusesBadDownloads(t *testing.T) {
	asset := Asset(runtime.GOOS, runtime.GOARCH)
	good := script("v1.1.0")
	cases := map[string]struct {
		r      release
		attest error
		want   string
	}{
		"checksum mismatch":      {release{tag: "v1.1.0", binary: good + "tampered", sums: sum(good) + "  " + asset + "\n"}, nil, "checksum mismatch"},
		"not in sums":            {release{tag: "v1.1.0", binary: good, sums: sum(good) + "  diff-review-plan9-mips\n"}, nil, "not in SHA256SUMS"},
		"wrong version":          {release{tag: "v1.1.0", binary: script("v6.6.6"), sums: sum(script("v6.6.6")) + "  " + asset + "\n"}, nil, "does not run as expected"},
		"gzip of another binary": {release{tag: "v1.1.0", gz: gz(good + "x"), sums: sum(good) + "  " + asset + "\n" + sum(gz(good+"x")) + "  " + asset + ".gz\n"}, nil, "after decompressing"},
		"corrupt gzip":           {release{tag: "v1.1.0", gz: gz(good)[:20], sums: sum(gz(good)[:20]) + "  " + asset + ".gz\n"}, nil, "unexpected EOF"},
		"gzip checksum mismatch": {release{tag: "v1.1.0", gz: gz(good + "x"), sums: sum(gz(good)) + "  " + asset + ".gz\n"}, nil, "checksum mismatch"},
		"attestation fails":      {release{tag: "v1.1.0", binary: good, sums: sum(good) + "  " + asset + "\n"}, errors.New("no attestation"), "provenance check failed"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			u, exe := newUpdater(t, serve(t, c.r))
			if c.attest != nil {
				u.Attest = func(context.Context, string) error { return c.attest }
			}
			err := u.Apply(context.Background(), "v1.1.0")
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("Apply error = %v, want %q", err, c.want)
			}
			if got, _ := os.ReadFile(exe); string(got) != script("v1.0.0") {
				t.Errorf("exe changed: %q", got)
			}
		})
	}
}
