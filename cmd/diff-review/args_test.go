package main

import (
	"testing"
)

func isFile(p string) bool { return p == "x.patch" }

func mustParse(t *testing.T, args ...string) command {
	t.Helper()
	cmd, err := parseArgs(args, isFile)
	if err != nil {
		t.Fatalf("parseArgs(%q): %v", args, err)
	}
	return cmd
}

func TestServerSubcommands(t *testing.T) {
	if cmd := mustParse(t, "server"); cmd.Action != "server" || cmd.Op != "status" || cmd.Port != 0 {
		t.Errorf("server: %+v", cmd)
	}
	if cmd := mustParse(t, "server", "restart", "--port", "7800"); cmd.Op != "restart" || cmd.Port != 7800 {
		t.Errorf("server restart: %+v", cmd)
	}
	if _, err := parseArgs([]string{"server", "stop", "now"}, isFile); err == nil || err.Error() != "unknown server argument: now" {
		t.Errorf("server stop now: %v", err)
	}
	if cmd := mustParse(t, "serve", "--port", "7801"); cmd.Action != "serve" || cmd.Port != 7801 {
		t.Errorf("serve: %+v", cmd)
	}
	for _, args := range [][]string{{"serve", "start"}, {"version", "x"}, {"update", "now"}} {
		if _, err := parseArgs(args, isFile); err == nil {
			t.Errorf("parseArgs(%q) accepted", args)
		}
	}
	for args, action := range map[string]string{"version": "version", "--version": "version", "update": "update"} {
		if cmd := mustParse(t, args); cmd.Action != action {
			t.Errorf("%s: %+v", args, cmd)
		}
	}
}

func TestLocalRangesAndCommits(t *testing.T) {
	cases := map[string][]string{"": nil, "main...HEAD": {"main...HEAD"}, "HEAD^!": {"-c", "HEAD"}, "main^!": {"--commit", "main"}}
	for want, args := range cases {
		if cmd := mustParse(t, args...); cmd.Action != "review" || cmd.Source.Kind != "local" || cmd.Source.Range != want {
			t.Errorf("parseArgs(%q) = %+v, want local %q", args, cmd, want)
		}
	}
}

func TestFilesStdinAndRefs(t *testing.T) {
	if cmd := mustParse(t, "x.patch"); cmd.Source.Kind != "file" || cmd.Source.Path != "x.patch" {
		t.Errorf("file: %+v", cmd)
	}
	if cmd := mustParse(t, "missing.diff"); cmd.Source.Kind != "local" || cmd.Source.Range != "missing.diff" {
		t.Errorf("missing file: %+v", cmd)
	}
	if cmd := mustParse(t, "-"); cmd.Source.Kind != "stdin" {
		t.Errorf("stdin: %+v", cmd)
	}
	if cmd := mustParse(t, "o/r#1"); cmd.Source.Kind != "ref" || cmd.Source.Ref.Kind != "pr" || cmd.Source.Ref.Number != 1 {
		t.Errorf("o/r#1: %+v", cmd)
	}
	if cmd := mustParse(t, "https://github.com/o/r/commit/abcdef0"); cmd.Source.Ref.Kind != "commit" || cmd.Source.Ref.Sha != "abcdef0" {
		t.Errorf("commit url: %+v", cmd)
	}
	if cmd := mustParse(t, "github.com/o/r/pull/7/changes"); cmd.Source.Ref.Kind != "pr" || cmd.Source.Ref.Number != 7 {
		t.Errorf("pr url: %+v", cmd)
	}
}

func TestFlagsAndErrors(t *testing.T) {
	cmd := mustParse(t, "export", "--all", "--port", "8000", "--print")
	if cmd.Action != "export" || !cmd.All || !cmd.Print || cmd.Port != 8000 {
		t.Errorf("flags: %+v", cmd)
	}
	for _, arg := range []string{"-h", "--help"} {
		if cmd := mustParse(t, arg); cmd.Action != "help" {
			t.Errorf("%s: %+v", arg, cmd)
		}
	}
	for _, args := range [][]string{{"a", "b"}, {"-c"}, {"--wat"}, {"--port", "0"}, {"--port", "65536"}, {"--port", "a"}, {"-c", "a", "b"}, {"--all"}} {
		if _, err := parseArgs(args, isFile); err == nil {
			t.Errorf("parseArgs(%q) accepted", args)
		}
	}
}
