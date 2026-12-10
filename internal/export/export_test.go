package export

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/mitio/diff-review/internal/refs"
)

func TestMatchesTypeScript(t *testing.T) {
	data, err := os.ReadFile("../../testdata/export.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name     string   `json:"name"`
		Doc      Doc      `json:"doc"`
		Order    []string `json:"order"`
		All      bool     `json:"all"`
		Markdown string   `json:"markdown"`
	}
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		if got := Markdown(c.Doc, "SRC", c.Order, c.All); got != c.Markdown {
			t.Errorf("%s:\n%s\nwant:\n%s", c.Name, got, c.Markdown)
		}
	}
}

func TestSourceLine(t *testing.T) {
	data, err := os.ReadFile("../../testdata/refs.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Ref    *refs.Ref `json:"ref"`
		Source *string   `json:"source"`
	}
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		if c.Ref != nil {
			if got := SourceLine(*c.Ref); got != *c.Source {
				t.Errorf("SourceLine(%+v) = %q, want %q", *c.Ref, got, *c.Source)
			}
		}
	}
}
