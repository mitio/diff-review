package main

import (
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/mitio/diff-review/internal/refs"
)

type source struct {
	Kind  string // local, stdin, file, ref
	Range string
	Path  string
	Ref   refs.Ref
}

type command struct {
	Action string // help, version, update, serve, server, review, export
	Op     string // status, start, stop, restart
	Port   int
	Print  bool
	All    bool
	Source source
}

var (
	urlLike  = regexp.MustCompile(`(?i)^(https?://|(www\.)?github\.com/)`)
	shortRef = regexp.MustCompile(`^[^/]+/[^/]+#\d+$`)
	diffFile = regexp.MustCompile(`\.(diff|patch)$`)
	digits   = regexp.MustCompile(`^\d+$`)
)

func parsePort(value string) (int, error) {
	n, err := strconv.Atoi(value)
	if !digits.MatchString(value) || err != nil || n < 1 || n > 65535 {
		return 0, errors.New("invalid port")
	}
	return n, nil
}

func parseArgs(argv []string, isFile func(string) bool) (command, error) {
	if slices.Contains(argv, "-h") || slices.Contains(argv, "--help") {
		return command{Action: "help"}, nil
	}
	if len(argv) > 0 {
		switch argv[0] {
		case "server":
			return parseServer(argv[1:], "server")
		case "serve":
			return parseServer(argv[1:], "serve")
		case "version", "--version":
			if len(argv) > 1 {
				return command{}, errors.New("version takes no arguments")
			}
			return command{Action: "version"}, nil
		case "update":
			if len(argv) > 1 {
				return command{}, errors.New("update takes no arguments")
			}
			return command{Action: "update"}, nil
		}
	}
	args := slices.Clone(argv)
	cmd := command{Action: "review"}
	if len(args) > 0 && args[0] == "export" {
		cmd.Action, args = "export", args[1:]
	}
	var commit *string
	var positional []string
	flags := true
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case flags && arg == "export" && len(positional) == 0 && cmd.Action == "review":
			cmd.Action = "export"
		case flags && arg == "--":
			flags = false
		case flags && arg == "--print":
			cmd.Print = true
		case flags && arg == "--all":
			cmd.All = true
		case flags && (arg == "-c" || arg == "--commit" || arg == "--port"):
			i++
			if i >= len(args) || args[i] == "" || strings.HasPrefix(args[i], "-") {
				return command{}, errors.New("missing value for " + arg)
			}
			value := args[i]
			if arg == "--port" {
				port, err := parsePort(value)
				if err != nil {
					return command{}, err
				}
				cmd.Port = port
			} else {
				if commit != nil {
					return command{}, errors.New("only one commit is allowed")
				}
				commit = &value
			}
		case flags && strings.HasPrefix(arg, "-") && arg != "-":
			return command{}, errors.New("unknown option: " + arg)
		default:
			positional = append(positional, arg)
		}
	}
	if len(positional) > 1 || (commit != nil && len(positional) > 0) {
		return command{}, errors.New("only one range or source is allowed")
	}
	if cmd.All && cmd.Action != "export" {
		return command{}, errors.New("--all requires export")
	}
	switch {
	case commit != nil:
		cmd.Source = source{Kind: "local", Range: *commit + "^!"}
	case len(positional) == 0:
		cmd.Source = source{Kind: "local"}
	case positional[0] == "-":
		cmd.Source = source{Kind: "stdin"}
	default:
		input := positional[0]
		if urlLike.MatchString(input) || shortRef.MatchString(input) {
			if ref, ok := refs.ParseInput(input); ok {
				cmd.Source = source{Kind: "ref", Ref: ref}
				return cmd, nil
			}
		}
		if diffFile.MatchString(input) && isFile(input) {
			cmd.Source = source{Kind: "file", Path: input}
		} else {
			cmd.Source = source{Kind: "local", Range: input}
		}
	}
	return cmd, nil
}

func parseServer(args []string, action string) (command, error) {
	cmd := command{Action: action}
	if action == "server" {
		cmd.Op = "status"
	}
	seen := false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--port":
			i++
			value := ""
			if i < len(args) {
				value = args[i]
			}
			port, err := parsePort(value)
			if err != nil {
				return command{}, err
			}
			cmd.Port = port
		case action == "server" && !seen && slices.Contains([]string{"status", "start", "stop", "restart"}, arg):
			cmd.Op, seen = arg, true
		default:
			return command{}, errors.New("unknown " + action + " argument: " + arg)
		}
	}
	return cmd, nil
}
