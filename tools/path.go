package tools

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	"golang.org/x/text/unicode/norm"

	"gopi/tools/env"
)

var unicodeSpaces = regexp.MustCompile("[\u00A0\u2000-\u200A\u202F\u205F\u3000]")

var windowsShellPath = regexp.MustCompile(`(?i)^/(?:mnt/|cygdrive/)?([a-z])(?:/(.*))?$`)

var amPmSpacePattern = regexp.MustCompile(`(?i) (AM|PM)\.`)

func normalizePath(p string) string {
	p = unicodeSpaces.ReplaceAllString(p, " ")
	p = strings.TrimPrefix(p, "@")
	if runtime.GOOS == "windows" {
		p = normalizeWindowsShellPath(p)
	}
	if p == "~" || strings.HasPrefix(p, "~/") || (runtime.GOOS == "windows" && strings.HasPrefix(p, `~\`)) {
		if home, err := os.UserHomeDir(); err == nil {
			if p == "~" {
				return home
			}
			return filepath.Join(home, p[2:])
		}
	}
	return p
}

func normalizeWindowsShellPath(p string) string {
	if !strings.HasPrefix(p, "/") || strings.HasPrefix(p, "//") || strings.Contains(p, `\`) {
		return p
	}
	m := windowsShellPath.FindStringSubmatch(p)
	if m == nil {
		return p
	}
	return strings.ToUpper(m[1]) + `:\` + strings.ReplaceAll(m[2], "/", `\`)
}

func resolveToCwd(e env.Env, p string) string {
	return e.Abs(normalizePath(p))
}

func resolveReadPath(ctx context.Context, e env.Env, p string) string {
	resolved := resolveToCwd(e, p)
	if exists(ctx, e, resolved) {
		return resolved
	}
	amPm := amPmSpacePattern.ReplaceAllString(resolved, "\u202F$1.")
	nfd := norm.NFD.String(resolved)
	curly := strings.ReplaceAll(resolved, "'", "\u2019")
	nfdCurly := strings.ReplaceAll(nfd, "'", "\u2019")
	for _, v := range []string{amPm, nfd, curly, nfdCurly} {
		if v != resolved && exists(ctx, e, v) {
			return v
		}
	}
	return resolved
}

func exists(ctx context.Context, e env.Env, p string) bool {
	_, err := e.Stat(ctx, p)
	return err == nil
}
