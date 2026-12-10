// Package refs ports the parts of src/lib/refs.ts the CLI needs; testdata/refs.json keeps the two in step.
package refs

import (
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Ref is a review source, the same JSON shape as the UI's ReviewRef.
type Ref struct {
	Kind   string `json:"kind"`
	Owner  string `json:"owner,omitempty"`
	Repo   string `json:"repo,omitempty"`
	Number int    `json:"number,omitempty"`
	Sha    string `json:"sha,omitempty"`
	Base   string `json:"base,omitempty"`
	Head   string `json:"head,omitempty"`
	Range  string `json:"range"`
	ID     string `json:"id,omitempty"`
}

// Key is the stable identity of a review (refKey).
func Key(r Ref) string {
	switch r.Kind {
	case "pr":
		return r.Owner + "/" + r.Repo + "#" + strconv.Itoa(r.Number)
	case "commit":
		return r.Owner + "/" + r.Repo + "@" + r.Sha
	case "compare":
		return r.Owner + "/" + r.Repo + "@" + r.Base + "..." + r.Head
	case "local":
		return "local:" + r.Repo + ":" + r.Range
	case "paste":
		return "paste:" + r.ID
	}
	return ""
}

const name = `[A-Za-z0-9_.-]+`

var (
	refChars    = regexp.MustCompile(`^[A-Za-z0-9_./-]{1,250}$`)
	prPath      = regexp.MustCompile(`^/(` + name + `)/(` + name + `)/pull/([1-9]\d*)(?:/(overview|conversation|files|commits|checks))?/?$`)
	commitPath  = regexp.MustCompile(`^/(` + name + `)/(` + name + `)/commit/([0-9a-fA-F]{7,40})/?$`)
	comparePath = regexp.MustCompile(`^/(` + name + `)/(` + name + `)/compare/(.+)$`)
	localPath   = regexp.MustCompile(`^/local/?$`)
	pastePath   = regexp.MustCompile(`^/paste/([0-9a-f]{64})/?$`)
	shortPR     = regexp.MustCompile(`^(` + name + `)/(` + name + `)#([1-9]\d*)$`)
	githubPR    = regexp.MustCompile(`^/(` + name + `)/(` + name + `)/pulls?/([1-9]\d*)(?:[/.].*)?$`)
	githubSha   = regexp.MustCompile(`^/(` + name + `)/(` + name + `)/commit/([0-9a-fA-F]{7,40})(?:[/.].*)?$`)
	appOrigin   = regexp.MustCompile(`^http://(127\.0\.0\.1|localhost):\d+$`)
	ghOrigin    = regexp.MustCompile(`^https?://(www\.)?github\.com$`)
	bareGitHub  = regexp.MustCompile(`(?i)^(www\.)?github\.com/`)
	hasScheme   = regexp.MustCompile(`(?i)^https?://`)
	trimLeft    = regexp.MustCompile(`^[<("']+`)
	trimRight   = regexp.MustCompile(`[>)"'.,;]+$`)
)

func validRef(s string) bool {
	return refChars.MatchString(s) && !strings.HasPrefix(s, "-") && !strings.Contains(s, "..")
}

// safeInt mirrors Number.isSafeInteger after Number(digits).
func safeInt(digits string) (int, bool) {
	n, err := strconv.ParseInt(digits, 10, 64)
	return int(n), err == nil && n <= 1<<53-1
}

// ParseAppPath parses an app path plus its query (parseAppPath), ignoring the tab.
func ParseAppPath(pathname string, query url.Values) (Ref, bool) {
	if m := prPath.FindStringSubmatch(pathname); m != nil {
		n, ok := safeInt(m[3])
		return Ref{Kind: "pr", Owner: m[1], Repo: m[2], Number: n}, ok
	}
	if m := commitPath.FindStringSubmatch(pathname); m != nil {
		return Ref{Kind: "commit", Owner: m[1], Repo: m[2], Sha: strings.ToLower(m[3])}, true
	}
	if m := comparePath.FindStringSubmatch(pathname); m != nil {
		spec, err := url.PathUnescape(m[3])
		if err != nil || !utf8.ValidString(spec) {
			return Ref{}, false
		}
		parts := strings.Split(spec, "...")
		if len(parts) != 2 || !validRef(parts[0]) || !validRef(parts[1]) {
			return Ref{}, false
		}
		return Ref{Kind: "compare", Owner: m[1], Repo: m[2], Base: parts[0], Head: parts[1]}, true
	}
	if localPath.MatchString(pathname) {
		repo := query.Get("repo")
		if !strings.HasPrefix(repo, "/") {
			return Ref{}, false
		}
		return Ref{Kind: "local", Repo: repo, Range: query.Get("range")}, true
	}
	if m := pastePath.FindStringSubmatch(pathname); m != nil {
		return Ref{Kind: "paste", ID: m[1]}, true
	}
	return Ref{}, false
}

// ParseInput parses a GitHub or app URL (PR, commit, compare), `o/r#N` or `o/r/pull/N` (parseReviewInput).
func ParseInput(s string) (Ref, bool) {
	s = strings.TrimSpace(s)
	s = trimRight.ReplaceAllString(trimLeft.ReplaceAllString(s, ""), "")
	if m := shortPR.FindStringSubmatch(s); m != nil {
		n, ok := safeInt(m[3])
		return Ref{Kind: "pr", Owner: m[1], Repo: m[2], Number: n}, ok
	}
	if bareGitHub.MatchString(s) {
		s = "https://" + s
	}
	p, query, app := s, url.Values{}, false
	if hasScheme.MatchString(s) {
		u, err := url.Parse(s)
		if err != nil || u.Host == "" {
			return Ref{}, false
		}
		origin := strings.ToLower(u.Scheme) + "://" + strings.ToLower(u.Host)
		origin = strings.TrimSuffix(strings.TrimSuffix(origin, ":443"), ":80")
		app = appOrigin.MatchString(origin)
		if !ghOrigin.MatchString(origin) && !app {
			return Ref{}, false
		}
		p = u.EscapedPath()
		if p == "" {
			p = "/"
		}
		if app {
			query = u.Query()
		}
	} else if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	if !app {
		// a compare ref may itself end in `/files`, so only PRs and commits drop their sub-pages
		if m := githubPR.FindStringSubmatch(p); m != nil {
			p = "/" + m[1] + "/" + m[2] + "/pull/" + m[3]
		} else if m := githubSha.FindStringSubmatch(p); m != nil {
			p = "/" + m[1] + "/" + m[2] + "/commit/" + m[3]
		}
	}
	return ParseAppPath(p, query)
}

// AppPath is the app path and query for a review's diff tab (appPath(r, 'diff')).
func AppPath(r Ref) string {
	switch r.Kind {
	case "pr":
		return "/" + r.Owner + "/" + r.Repo + "/pull/" + strconv.Itoa(r.Number)
	case "commit":
		return "/" + r.Owner + "/" + r.Repo + "/commit/" + r.Sha
	case "compare":
		return "/" + r.Owner + "/" + r.Repo + "/compare/" + r.Base + "..." + r.Head
	case "local":
		return "/local?repo=" + formEncode(r.Repo) + "&range=" + formEncode(r.Range)
	case "paste":
		return "/paste/" + r.ID
	}
	return ""
}

// formEncode encodes like URLSearchParams.toString.
func formEncode(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '*', c == '-', c == '.', c == '_':
			b.WriteByte(c)
		case c == ' ':
			b.WriteByte('+')
		default:
			b.WriteString("%" + strings.ToUpper(strconv.FormatUint(uint64(c)>>4, 16)) + strings.ToUpper(strconv.FormatUint(uint64(c)&15, 16)))
		}
	}
	return b.String()
}

// GitHubURL is where a review lives on GitHub, or "".
func GitHubURL(r Ref) string {
	switch r.Kind {
	case "pr":
		return "https://github.com/" + r.Owner + "/" + r.Repo + "/pull/" + strconv.Itoa(r.Number)
	case "commit":
		return "https://github.com/" + r.Owner + "/" + r.Repo + "/commit/" + r.Sha
	case "compare":
		return "https://github.com/" + r.Owner + "/" + r.Repo + "/compare/" + r.Base + "..." + r.Head
	}
	return ""
}
