package main

import (
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/mitio/diff-review/internal/update"
)

// progress shows an update's progress: finished steps as lines and, on a terminal, a live line with a spinner.
type progress struct {
	out   io.Writer
	tty   bool
	mu    sync.Mutex
	stage string
	since time.Time
	bytes int64
	size  int64
	frame int
	stop  chan struct{}
	done  chan struct{}
}

func isTerminal(f *os.File) bool {
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0 && os.Getenv("TERM") != "dumb"
}

func newProgress(f *os.File) *progress {
	p := &progress{out: f, tty: isTerminal(f), stop: make(chan struct{}), done: make(chan struct{})}
	if p.tty {
		go p.loop()
	} else {
		close(p.done)
	}
	return p
}

func (p *progress) loop() {
	defer close(p.done)
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-p.stop:
			p.mu.Lock()
			fmt.Fprint(p.out, "\r\x1b[K")
			p.mu.Unlock()
			return
		case <-tick.C:
			p.mu.Lock()
			if p.stage != "" {
				p.frame++
				fmt.Fprint(p.out, "\r\x1b[K"+live(p.stage, p.frame, time.Since(p.since), p.bytes, p.size))
			}
			p.mu.Unlock()
		}
	}
}

func (p *progress) close() {
	select {
	case <-p.done:
	default:
		close(p.stop)
		<-p.done
	}
}

func (p *progress) event(e update.Event) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if e.Done {
		if line := finished(e, time.Since(p.since)); line != "" {
			if p.tty {
				line = "\r\x1b[K" + line
			}
			fmt.Fprintln(p.out, line)
		}
		p.stage = ""
		return
	}
	if e.Stage != p.stage {
		p.stage, p.since = e.Stage, time.Now()
	}
	p.bytes, p.size = e.Bytes, e.Size
}

var spinner = []rune("⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏")

func live(stage string, frame int, elapsed time.Duration, bytes, size int64) string {
	s := string(spinner[frame%len(spinner)]) + " "
	switch stage {
	case update.StageDownload:
		s += "downloading  "
		rate := float64(bytes) / elapsed.Seconds()
		if size > 0 {
			const width = 20
			filled := int(int64(width) * min(bytes, size) / size)
			s += fmt.Sprintf("%s%s %3d%%  %s/%s", strings.Repeat("█", filled), strings.Repeat("░", width-filled),
				100*min(bytes, size)/size, mb(bytes), mb(size))
		} else {
			s += mb(bytes)
		}
		if elapsed >= 300*time.Millisecond && rate > 0 {
			s += "  " + mb(int64(rate)) + "/s"
			if size > 0 {
				s += "  " + duration(time.Duration(float64(size-min(bytes, size))/rate*float64(time.Second))) + " left"
			}
		}
		return s
	case update.StageProvenance:
		s += "checking build provenance with gh"
	case update.StageCheck:
		s += "checking that it runs"
	case update.StageInstall:
		s += "installing"
	}
	return s + "  " + duration(elapsed)
}

func finished(e update.Event, took time.Duration) string {
	switch e.Stage {
	case update.StageDownload:
		return fmt.Sprintf("  ✓ downloaded %s in %s, checksums match", mb(e.Size), duration(took))
	case update.StageProvenance:
		if e.Skipped != "" {
			return "  ! build provenance not checked (" + e.Skipped + "); relying on checksums"
		}
		return "  ✓ build provenance verified in " + duration(took)
	case update.StageInstall:
		return "  ✓ installed"
	}
	return ""
}

func mb(n int64) string { return fmt.Sprintf("%.1f MB", float64(n)/1e6) }

func duration(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%.1fs", d.Seconds())
	}
	return fmt.Sprintf("%dm%02ds", int(d.Minutes()), int(d.Seconds())%60)
}
