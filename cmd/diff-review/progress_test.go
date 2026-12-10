package main

import (
	"testing"
	"time"

	"github.com/mitio/diff-review/internal/update"
)

func TestLive(t *testing.T) {
	cases := []struct {
		stage       string
		elapsed     time.Duration
		bytes, size int64
		want        string
	}{
		{update.StageDownload, time.Second, 1_000_000, 4_000_000, "⠙ downloading  █████░░░░░░░░░░░░░░░  25%  1.0 MB/4.0 MB  1.0 MB/s  3s left"},
		{update.StageDownload, 100 * time.Millisecond, 0, 4_000_000, "⠙ downloading  ░░░░░░░░░░░░░░░░░░░░   0%  0.0 MB/4.0 MB"},
		{update.StageDownload, time.Second, 3_900_000, 4_000_000, "⠙ downloading  ███████████████████░  97%  3.9 MB/4.0 MB  3.9 MB/s  1s left"},
		{update.StageDownload, 2 * time.Second, 3_000_000, -1, "⠙ downloading  3.0 MB  1.5 MB/s"},
		{update.StageProvenance, 3200 * time.Millisecond, 0, 0, "⠙ checking build provenance with gh  3.2s"},
	}
	for _, c := range cases {
		if got := live(c.stage, 1, c.elapsed, c.bytes, c.size); got != c.want {
			t.Errorf("live(%s, %v, %d, %d)\n got %q\nwant %q", c.stage, c.elapsed, c.bytes, c.size, got, c.want)
		}
	}
	if got := duration(95 * time.Second); got != "1m35s" {
		t.Errorf("duration = %q", got)
	}
	if got := finished(update.Event{Stage: update.StageProvenance, Done: true, Skipped: "gh is not installed"}, 0); got != "  ! build provenance not checked (gh is not installed); relying on checksums" {
		t.Errorf("finished = %q", got)
	}
}
