// Package export ports exportMarkdown from src/lib/export.ts; testdata/export.json keeps the two in step.
package export

import (
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/mitio/diff-review/internal/refs"
)

type Quote struct {
	Kind string `json:"kind"`
	Text string `json:"text"`
}

type Comment struct {
	Body string `json:"body"`
}

type Thread struct {
	Path        string    `json:"path"`
	SubjectType string    `json:"subjectType"`
	Side        string    `json:"side"`
	Line        *int      `json:"line"`
	StartSide   *string   `json:"startSide"`
	StartLine   *int      `json:"startLine"`
	Quote       []Quote   `json:"quote"`
	Outdated    bool      `json:"outdated"`
	Resolved    bool      `json:"resolved"`
	Comments    []Comment `json:"comments"`
}

type Doc struct {
	Title   string   `json:"title"`
	Threads []Thread `json:"threads"`
}

func SourceLine(r refs.Ref) string {
	switch {
	case r.Kind == "paste":
		return "a pasted diff"
	case r.Kind != "local":
		return refs.GitHubURL(r)
	case r.Range == "":
		return "uncommitted changes in `" + r.Repo + "`"
	case strings.HasSuffix(r.Range, "^!"):
		return "commit `" + strings.TrimSuffix(r.Range, "^!") + "` in `" + r.Repo + "`"
	}
	return "`git diff " + r.Range + "` in `" + r.Repo + "`"
}

func deref(n *int) int {
	if n == nil {
		return 0
	}
	return *n
}

func heading(t Thread) string {
	anchor := t.Path + " (file)"
	if t.SubjectType != "FILE" {
		mixed := t.StartLine != nil && t.StartSide != nil && *t.StartSide != t.Side
		anchor = t.Path + ":"
		if t.StartLine != nil {
			anchor += strconv.Itoa(*t.StartLine)
			if mixed && *t.StartSide == "LEFT" {
				anchor += " (old)"
			}
			anchor += "-"
		}
		anchor += strconv.Itoa(deref(t.Line))
		if t.Side == "LEFT" {
			anchor += " (old)"
		}
	}
	if t.Outdated {
		anchor += " (outdated: code changed since)"
	}
	if t.Resolved {
		anchor += " (resolved)"
	}
	return "### " + anchor
}

var backticks = regexp.MustCompile("`+")

func codeBlock(path string, lines []Quote) string {
	if len(lines) == 0 {
		return ""
	}
	quoted := make([]string, len(lines))
	for i, q := range lines {
		switch q.Kind {
		case "gap":
			quoted[i] = "…"
		case "del":
			quoted[i] = "-" + q.Text
		case "add":
			quoted[i] = "+" + q.Text
		default:
			quoted[i] = " " + q.Text
		}
	}
	quote := strings.Join(quoted, "\n")
	longest := 0
	for _, m := range backticks.FindAllString(quote, -1) {
		longest = max(longest, len(m))
	}
	fence := strings.Repeat("`", max(3, longest+1))
	return fence + LanguageOf(path) + "\n" + quote + "\n" + fence + "\n"
}

func sortPaths(paths, order []string) []string {
	at := map[string]int{}
	for _, p := range order {
		if _, ok := at[p]; !ok {
			at[p] = len(at)
		}
	}
	rank := func(p string) int {
		if i, ok := at[p]; ok {
			return i
		}
		return len(order) + 1
	}
	slices.SortStableFunc(paths, func(a, b string) int {
		if ra, rb := rank(a), rank(b); ra != rb {
			return ra - rb
		}
		return strings.Compare(a, b)
	})
	return paths
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// Markdown renders a local review's comments (exportMarkdown).
func Markdown(doc Doc, source string, order []string, includeResolved bool) string {
	var threads []Thread
	for _, t := range doc.Threads {
		if len(t.Comments) > 0 && (!t.Resolved || includeResolved) {
			threads = append(threads, t)
		}
	}
	blocks := []string{"# Review: " + doc.Title, "Source: " + source}
	if len(threads) == 0 {
		return strings.Join(blocks, "\n\n") + "\n\nNo comments.\n"
	}
	var paths []string
	for _, t := range threads {
		if !slices.Contains(paths, t.Path) {
			paths = append(paths, t.Path)
		}
	}
	for _, path := range sortPaths(paths, order) {
		blocks = append(blocks, "## "+path)
		var entries []Thread
		for _, t := range threads {
			if t.Path == path {
				entries = append(entries, t)
			}
		}
		slices.SortStableFunc(entries, func(a, b Thread) int {
			if d := b2i(a.SubjectType != "FILE") - b2i(b.SubjectType != "FILE"); d != 0 {
				return d
			}
			if d := deref(a.Line) - deref(b.Line); d != 0 {
				return d
			}
			return deref(a.StartLine) - deref(b.StartLine)
		})
		for _, t := range entries {
			text := heading(t) + "\n" + codeBlock(path, t.Quote) + t.Comments[0].Body
			for _, reply := range t.Comments[1:] {
				text += "\n\n> reply: " + strings.ReplaceAll(reply.Body, "\n", "\n> ")
			}
			blocks = append(blocks, text)
		}
	}
	return strings.Join(blocks, "\n\n") + "\n"
}

var ext = map[string]string{
	"ts": "typescript", "tsx": "typescript", "mts": "typescript", "cts": "typescript",
	"js": "javascript", "jsx": "javascript", "mjs": "javascript", "cjs": "javascript",
	"json": "json", "jsonc": "json", "json5": "json",
	"py": "python", "pyi": "python", "rb": "ruby", "rake": "ruby", "gemspec": "ruby", "ru": "ruby",
	"go": "go", "rs": "rust", "java": "java", "kt": "kotlin", "kts": "kotlin", "scala": "scala", "swift": "swift",
	"c": "c", "h": "c", "cc": "cpp", "cpp": "cpp", "cxx": "cpp", "hpp": "cpp", "hh": "cpp", "m": "objectivec", "mm": "objectivec",
	"cs": "csharp", "vb": "vbnet", "php": "php", "pl": "perl", "pm": "perl", "lua": "lua", "r": "r", "ex": "elixir", "exs": "elixir",
	"sh": "bash", "bash": "bash", "zsh": "bash", "fish": "bash",
	"css": "css", "scss": "scss", "sass": "scss", "less": "less",
	"html": "xml", "htm": "xml", "xml": "xml", "svg": "xml", "vue": "xml", "xsd": "xml", "plist": "xml",
	"erb": "erb", "md": "markdown", "markdown": "markdown", "mdx": "markdown",
	"yml": "yaml", "yaml": "yaml", "toml": "ini", "ini": "ini", "cfg": "ini", "conf": "ini", "properties": "ini", "env": "bash",
	"sql": "sql", "graphql": "graphql", "gql": "graphql", "proto": "protobuf", "diff": "diff", "patch": "diff", "mk": "makefile",
	"dockerfile": "dockerfile", "tf": "hcl", "tfvars": "hcl", "hcl": "hcl", "tfbackend": "hcl", "nomad": "hcl",
}

var names = map[string]string{
	"dockerfile": "dockerfile", "makefile": "makefile", "gnumakefile": "makefile", "gemfile": "ruby", "rakefile": "ruby",
	"guardfile": "ruby", "podfile": "ruby", "vagrantfile": "ruby", "brewfile": "ruby", ".bashrc": "bash", ".zshrc": "bash",
	"nginx.conf": "nginx",
}

// LanguageOf ports languageOf from src/lib/languages.ts; "" when unknown.
func LanguageOf(path string) string {
	name := strings.ToLower(path[strings.LastIndex(path, "/")+1:])
	if lang, ok := names[name]; ok {
		return lang
	}
	if strings.HasPrefix(name, "dockerfile.") || strings.HasSuffix(name, ".dockerfile") {
		return "dockerfile"
	}
	if dot := strings.LastIndex(name, "."); dot > 0 {
		return ext[name[dot+1:]]
	}
	return ""
}
