package refs

import (
	"encoding/json"
	"os"
	"testing"
)

type golden struct {
	Input  string  `json:"input"`
	Ref    *Ref    `json:"ref"`
	Key    *string `json:"key"`
	Path   *string `json:"path"`
	Source *string `json:"source"`
}

func loadGolden(t *testing.T) []golden {
	t.Helper()
	data, err := os.ReadFile("../../testdata/refs.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []golden
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	return cases
}

func TestMatchesTypeScript(t *testing.T) {
	for _, c := range loadGolden(t) {
		ref := c.Ref
		if c.Input != "" {
			got, ok := ParseInput(c.Input)
			if ok != (c.Ref != nil) {
				t.Errorf("ParseInput(%q) ok = %v, want %v", c.Input, ok, c.Ref != nil)
				continue
			}
			if !ok {
				continue
			}
			if got != *c.Ref {
				t.Errorf("ParseInput(%q) = %+v, want %+v", c.Input, got, *c.Ref)
			}
		}
		if got := Key(*ref); got != *c.Key {
			t.Errorf("Key(%+v) = %q, want %q", *ref, got, *c.Key)
		}
		if got := AppPath(*ref); got != *c.Path {
			t.Errorf("AppPath(%+v) = %q, want %q", *ref, got, *c.Path)
		}
	}
}
