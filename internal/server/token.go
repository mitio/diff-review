package server

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
)

// DefaultToken asks gh (which also honours GH_TOKEN); without gh it falls back to GH_TOKEN / GITHUB_TOKEN.
func DefaultToken(ctx context.Context) (string, error) {
	out, err := exec.CommandContext(ctx, "gh", "auth", "token").Output()
	if token := strings.TrimSpace(string(out)); err == nil && token != "" {
		return token, nil
	}
	for _, name := range []string{"GH_TOKEN", "GITHUB_TOKEN"} {
		if token := strings.TrimSpace(os.Getenv(name)); token != "" {
			return token, nil
		}
	}
	return "", errors.New("no GitHub token: run `gh auth login` or set GH_TOKEN")
}
