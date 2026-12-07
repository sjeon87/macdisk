//go:build darwin

package apps

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"howett.net/plist"
)

const codesignTimeout = 2 * time.Second

func defaultReadAppGroups(ctx context.Context, bundlePath string) ([]string, error) {
	if _, err := os.Stat(filepath.Join(bundlePath, "Contents", "_CodeSignature")); err != nil {
		return nil, nil
	}

	cmdCtx, cancel := context.WithTimeout(ctx, codesignTimeout)
	defer cancel()

	cmd := exec.CommandContext(cmdCtx, "codesign", "-d", "--entitlements", "-", "--xml", bundlePath)
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = io.Discard
	if err := cmd.Run(); err != nil {
		return nil, err
	}

	raw := bytes.TrimSpace(stdout.Bytes())
	if len(raw) == 0 {
		return nil, nil
	}

	var decoded map[string]any
	if err := plist.NewDecoder(bytes.NewReader(raw)).Decode(&decoded); err != nil {
		return nil, err
	}

	return extractAppGroupStrings(decoded["com.apple.security.application-groups"]), nil
}

func extractAppGroupStrings(val any) []string {
	var raw []string
	switch v := val.(type) {
	case []string:
		raw = v
	case []any:
		for _, item := range v {
			if s, ok := item.(string); ok {
				raw = append(raw, s)
			}
		}
	case string:
		raw = append(raw, v)
	}

	if len(raw) == 0 {
		return nil
	}

	seen := make(map[string]struct{}, len(raw))
	out := make([]string, 0, len(raw))
	for _, s := range raw {
		trimmed := strings.TrimSpace(s)
		if trimmed == "" {
			continue
		}
		lower := strings.ToLower(trimmed)
		if _, dup := seen[lower]; dup {
			continue
		}
		seen[lower] = struct{}{}
		out = append(out, trimmed)
	}
	return out
}
