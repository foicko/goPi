package tools

import (
	"context"
	"io/fs"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"

	"gopi/tools/env"
)

func matchGlob(pattern, name string, fold bool) bool {
	for _, p := range expandBraces(pattern) {
		if matchSegments(strings.Split(p, "/"), strings.Split(name, "/"), fold) {
			return true
		}
	}
	return false
}

func matchSegments(pat, segs []string, fold bool) bool {
	for len(pat) > 0 {
		if pat[0] == "**" {
			for len(pat) > 1 && pat[1] == "**" {
				pat = pat[1:]
			}
			if len(pat) == 1 {
				return true
			}
			for i := 0; i <= len(segs); i++ {
				if matchSegments(pat[1:], segs[i:], fold) {
					return true
				}
			}
			return false
		}
		if len(segs) == 0 || !matchSegment(pat[0], segs[0], fold) {
			return false
		}
		pat, segs = pat[1:], segs[1:]
	}
	return len(segs) == 0
}

func matchSegment(pat, s string, fold bool) bool {
	px, sx := 0, 0
	starP, starS := -1, -1
	for sx < len(s) {
		if px < len(pat) {
			switch pat[px] {
			case '*':
				starP, starS = px, sx
				px++
				continue
			case '?':
				_, n := utf8.DecodeRuneInString(s[sx:])
				px++
				sx += n
				continue
			case '[':
				r, n := utf8.DecodeRuneInString(s[sx:])
				if ok, width, valid := matchClass(pat[px:], r, fold); valid {
					if ok {
						px += width
						sx += n
						continue
					}
				} else if s[sx] == '[' {
					px++
					sx++
					continue
				}
			default:
				next := px
				if pat[next] == '\\' && next+1 < len(pat) {
					next++
				}
				pr, pn := utf8.DecodeRuneInString(pat[next:])
				r, n := utf8.DecodeRuneInString(s[sx:])
				if pr == r || fold && equalFold(pr, r) {
					px = next + pn
					sx += n
					continue
				}
			}
		}
		if starP < 0 {
			return false
		}
		_, n := utf8.DecodeRuneInString(s[starS:])
		starS += n
		sx = starS
		px = starP + 1
	}
	for px < len(pat) && pat[px] == '*' {
		px++
	}
	return px == len(pat)
}

func equalFold(a, b rune) bool {
	return strings.EqualFold(string(a), string(b))
}

func matchClass(pat string, r rune, fold bool) (matched bool, width int, valid bool) {
	i := 1
	negate := false
	if i < len(pat) && (pat[i] == '!' || pat[i] == '^') {
		negate = true
		i++
	}
	first := true
	for i < len(pat) {
		if pat[i] == ']' && !first {
			return matched != negate, i + 1, true
		}
		first = false
		lo, n := utf8.DecodeRuneInString(pat[i:])
		i += n
		hi := lo
		if i+1 < len(pat) && pat[i] == '-' && pat[i+1] != ']' {
			hi, n = utf8.DecodeRuneInString(pat[i+1:])
			i += 1 + n
		}
		if lo <= r && r <= hi || fold && (lo <= unicode.ToLower(r) && unicode.ToLower(r) <= hi || lo <= unicode.ToUpper(r) && unicode.ToUpper(r) <= hi) {
			matched = true
		}
	}
	return false, 0, false
}

func expandBraces(p string) []string {
	if len(p) > 8192 {
		return nil
	}
	remaining := 1024
	return expandBounded(p, 0, &remaining)
}

func expandBounded(p string, level int, remaining *int) []string {
	if level > 32 || *remaining == 0 {
		return nil
	}
	*remaining--
	if !strings.ContainsRune(p, '{') {
		return []string{p}
	}
	depth, start := 0, -1
	for i := 0; i < len(p); i++ {
		switch p[i] {
		case '\\':
			i++
		case '{':
			if depth == 0 {
				start = i
			}
			depth++
		case '}':
			if depth == 0 {
				continue
			}
			depth--
			if depth > 0 {
				continue
			}
			alts := splitTopLevel(p[start+1 : i])
			if len(alts) < 2 {
				continue
			}
			var out []string
			for _, a := range alts {
				items := expandBounded(p[:start]+a+p[i+1:], level+1, remaining)
				if items == nil {
					return nil
				}
				out = append(out, items...)
			}
			return out
		}
	}
	return []string{p}
}

func splitTopLevel(s string) []string {
	var parts []string
	depth, last := 0, 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case '{':
			depth++
		case '}':
			depth--
		case ',':
			if depth == 0 {
				parts = append(parts, s[last:i])
				last = i + 1
			}
		}
	}
	return append(parts, s[last:])
}

var ignoreFileNames = []string{".gitignore", ".ignore", ".fdignore"}

type ignoreRule struct {
	patterns [][]string
	negate   bool
	dirOnly  bool
}

type ignoreRules struct {
	rules []ignoreRule
}

func parseIgnoreLine(line, prefix string) (ignoreRule, bool) {
	line = strings.TrimRight(line, "\r")
	if !strings.HasSuffix(line, `\ `) {
		line = strings.TrimRight(line, " ")
	}
	if line == "" || strings.HasPrefix(line, "#") {
		return ignoreRule{}, false
	}
	var r ignoreRule
	switch {
	case strings.HasPrefix(line, "!"):
		r.negate = true
		line = line[1:]
	case strings.HasPrefix(line, `\!`), strings.HasPrefix(line, `\#`):
		line = line[1:]
	}
	if strings.HasSuffix(line, "/") {
		r.dirOnly = true
		line = strings.TrimRight(line, "/")
	}
	if line == "" {
		return ignoreRule{}, false
	}
	if strings.Contains(line, "/") {
		line = strings.TrimPrefix(line, "/")
	} else {
		line = "**/" + line
	}
	expanded := expandBraces(prefix + line)
	r.patterns = make([][]string, len(expanded))
	for i, p := range expanded {
		r.patterns[i] = strings.Split(p, "/")
	}
	return r, true
}

func (ig *ignoreRules) add(ctx context.Context, e env.Env, dir, prefix string) {
	for _, name := range ignoreFileNames {
		ig.addFile(ctx, e, joinPath(dir, name), prefix)
	}
}

func (ig *ignoreRules) addFromEntries(ctx context.Context, e env.Env, dir, prefix string, entries []fs.DirEntry) {
	has := func(name string) bool {
		for _, ent := range entries {
			if ent.Name() == name && !ent.IsDir() {
				return true
			}
		}
		return false
	}
	for _, name := range ignoreFileNames {
		if has(name) {
			ig.addFile(ctx, e, joinPath(dir, name), prefix)
		}
	}
}

func (ig *ignoreRules) addFile(ctx context.Context, e env.Env, filePath, prefix string) {
	data, err := e.ReadFile(ctx, filePath)
	if err != nil {
		return
	}
	for _, line := range strings.Split(string(data), "\n") {
		if r, ok := parseIgnoreLine(line, prefix); ok {
			ig.rules = append(ig.rules, r)
		}
	}
}

func (ig *ignoreRules) ignored(rel string, isDir bool) bool {
	if len(ig.rules) == 0 {
		return false
	}
	segs := strings.Split(rel, "/")
	result := false
	for _, r := range ig.rules {
		if r.dirOnly && !isDir {
			continue
		}
		for _, pat := range r.patterns {
			if matchSegments(pat, segs, false) {
				result = !r.negate
				break
			}
		}
	}
	return result
}

func joinPath(dir, rel string) string {
	if rel == "" {
		return dir
	}
	return strings.TrimRight(dir, `/\`) + "/" + rel
}

type walkOptions struct {
	skipNames []string
}

func walkTree(ctx context.Context, e env.Env, root string, o walkOptions, visit func(rel string, d fs.DirEntry) error) error {
	ig := &ignoreRules{}
	base := ""
	if top, rel, ok := findRepoRoot(ctx, e, root); ok {
		base = rel
		dirs := []string{""}
		if rel != "" {
			parts := strings.Split(rel, "/")
			for i := range parts {
				dirs = append(dirs, strings.Join(parts[:i+1], "/")+"/")
			}
		}
		for _, d := range dirs[:len(dirs)-1] {
			ig.add(ctx, e, joinPath(top, strings.TrimSuffix(d, "/")), d)
		}
	}
	prefix := ""
	if base != "" {
		prefix = base + "/"
	}
	skip := append([]string{".git"}, o.skipNames...)
	stopped := false
	var walk func(dir, rel string, rules ignoreRules) error
	walk = func(dir, rel string, rules ignoreRules) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		relPrefix := prefix
		if rel != "" {
			relPrefix += rel + "/"
		}
		entries, err := e.ReadDir(ctx, dir)
		if err != nil {
			if rel == "" {
				return err
			}
			return nil
		}
		rules.addFromEntries(ctx, e, dir, relPrefix, entries)
		for _, d := range entries {
			if stopped {
				return nil
			}
			name := d.Name()
			isDir := d.IsDir()
			if isDir && contains(skip, name) {
				continue
			}
			childRel := name
			if rel != "" {
				childRel = rel + "/" + name
			}
			if rules.ignored(prefix+childRel, isDir) {
				continue
			}
			switch err := visit(childRel, d); err {
			case nil:
			case fs.SkipDir:
				continue
			case fs.SkipAll:
				stopped = true
				return nil
			default:
				return err
			}
			if isDir {
				child := ignoreRules{rules: rules.rules[:len(rules.rules):len(rules.rules)]}
				if err := walk(joinPath(dir, name), childRel, child); err != nil {
					return err
				}
			}
		}
		return nil
	}
	return walk(root, "", *ig)
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func findRepoRoot(ctx context.Context, e env.Env, dir string) (top, rel string, ok bool) {
	cur := strings.ReplaceAll(dir, `\`, "/")
	var below []string
	for {
		if _, err := e.Stat(ctx, joinPath(cur, ".git")); err == nil {
			for i, j := 0, len(below)-1; i < j; i, j = i+1, j-1 {
				below[i], below[j] = below[j], below[i]
			}
			return cur, strings.Join(below, "/"), true
		}
		parent := path.Dir(cur)
		if parent == cur || parent == "." || strings.HasSuffix(cur, ":") || strings.HasSuffix(cur, ":/") {
			return "", "", false
		}
		below = append(below, path.Base(cur))
		cur = parent
	}
}
