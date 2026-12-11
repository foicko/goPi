package tools

// glob 匹配和 .gitignore：find、grep 两个工具共用。
//
// pi 没有自己写这些：find 调用 fd，grep 调用 ripgrep（rg），Windows 上 find 的路径模式再交给 minimatch。
// goPi 按项目的约定手写（不引入外部程序和库），只实现这两个工具用到的子集：
//
//	matchGlob        ← fd / rg 的 glob 语法：* ? [abc] [!abc] {a,b} \转义，** 跨目录
//	expandBraces     ← minimatch 的 brace 展开（{a,b} 先展开成几个模式再逐个匹配）
//	ignoreRules      ← fd / rg 读 .gitignore、.ignore 的规则（# 注释、! 取反、结尾 / 只匹配目录、
//	                   含 / 的模式相对 .gitignore 所在目录、不含 / 的在任意深度匹配名字）
//
// 和 fd / rg 的差别（简化）：不读全局的 core.excludesFile 和 .git/info/exclude；不在 git 仓库里也照样
// 遵守 .gitignore（fd 用 --no-require-git 时也是这样）；不认识 [[:alpha:]] 这类字符类。

import (
	"context"
	"io/fs"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"

	"gopi/tools/env"
)

// matchGlob 报告 name（用 / 分隔的相对路径）是否匹配 pattern。fold 为 true 时不分大小写。
// pattern 里的 ** 是单独的一段时，匹配零个或多个目录层级；* 不跨过 /。* 也匹配以 . 开头的名字
// （fd 和 rg 的 --hidden 行为，pi 给 minimatch 传了 dot: true）。
func matchGlob(pattern, name string, fold bool) bool {
	for _, p := range expandBraces(pattern) {
		if matchSegments(strings.Split(p, "/"), strings.Split(name, "/"), fold) {
			return true
		}
	}
	return false
}

// matchSegments 一段一段地匹配。遇到 ** 时试着让它吃掉 0、1、2……段，剩下的部分继续匹配（回溯）。
func matchSegments(pat, segs []string, fold bool) bool {
	for len(pat) > 0 {
		if pat[0] == "**" {
			// 连续的 ** 和一个 ** 一样。
			for len(pat) > 1 && pat[1] == "**" {
				pat = pat[1:]
			}
			if len(pat) == 1 {
				return true // 结尾的 ** 匹配剩下的一切（包括什么都没有）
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

// matchSegment 匹配一段（不含 /）。经典的通配符算法：* 失配时回到上一个 * 多吃一个字符再试。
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
				} else if s[sx] == '[' { // 不完整的 [ 当普通字符
					px++
					sx++
					continue
				}
			default:
				// \x 匹配字面的 x；其余字符匹配它自己。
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
		// 回到上一个 *：让它多吃一个字符。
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

// matchClass 匹配 [abc]、[a-z]、[!abc]（或 [^abc]）。返回是否匹配、这个类在模式里占几个字节、类是否完整。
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

// expandBraces 把 {a,b} 展开："src/{a,b}/*.go" → ["src/a/*.go", "src/b/*.go"]。可以嵌套；
// 没有逗号的 {x} 和不配对的 { 保持原样。
func expandBraces(p string) []string {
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
				out = append(out, expandBraces(p[:start]+a+p[i+1:])...)
			}
			return out
		}
	}
	return []string{p}
}

// splitTopLevel 按不在嵌套 {} 里的逗号切开。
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

// ignoreFileNames 是 fd / rg 都认识的忽略文件（pi 的 skills.ts 也读这几个）。
var ignoreFileNames = []string{".gitignore", ".ignore", ".fdignore"}

// ignoreRule 是忽略文件里的一行，已经换成相对遍历起点的预切分模式。
type ignoreRule struct {
	patterns [][]string // 预先展开花括号并按 / 切段，避免每个文件重复解析
	negate   bool       // !pattern：重新包含
	dirOnly  bool       // 以 / 结尾：只匹配目录
}

// ignoreRules 是遍历过程中累积的忽略规则，后读到的（更深的目录、更靠后的行）优先。
type ignoreRules struct {
	rules []ignoreRule
}

// parseIgnoreLine 把忽略文件里的一行变成规则（git 的 gitignore 语法）。prefix 是这个文件所在目录相对根目录的路径
// （空，或者以 / 结尾）。空行和注释返回 false。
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
	// 中间或开头有 / 的模式相对忽略文件所在的目录；否则在它下面任意深度匹配名字。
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

// add 读 dir 里的忽略文件，规则追加在后面。prefix 是 dir 相对根目录的路径（空或以 / 结尾）。
func (ig *ignoreRules) add(ctx context.Context, e env.Env, dir, prefix string) {
	for _, name := range ignoreFileNames {
		ig.addFile(ctx, e, joinPath(dir, name), prefix)
	}
}

// addFromEntries 只读目录里实际存在的忽略文件，避免对每个子目录做三次无效的 Open 系统调用。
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

// ignored 报告相对根目录的路径 rel 是否被忽略：最后一条匹配的规则说了算。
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

// joinPath 在 env 的路径后面接一段用 / 分隔的相对路径。env.Local 和 env.Memory 都会把 / 规范成自己的分隔符。
func joinPath(dir, rel string) string {
	if rel == "" {
		return dir
	}
	return strings.TrimRight(dir, `/\`) + "/" + rel
}

// walkOptions 控制 walkTree。
type walkOptions struct {
	// skipNames 是遇到就不进入的目录名（总是包括 .git）。
	skipNames []string
}

// walkTree 从 root 开始深度优先遍历（每个目录里按 env.ReadDir 的顺序），跳过被忽略文件排除的条目，对每个条目调用 visit；
// rel 是相对 root、用 / 分隔的路径。visit 的返回值和 filepath.WalkDir 的约定一样：fs.SkipDir 不进入这个目录，
// fs.SkipAll 立刻停止，nil 继续。
//
// root 之上、直到 git 仓库根目录（含 .git 的目录）为止的忽略文件也会读进来，和 rg 一样：在子目录里搜索时，
// 仓库根目录的 .gitignore 照样生效。不跟随指向目录的符号链接（fd、rg 的默认行为）。
func walkTree(ctx context.Context, e env.Env, root string, o walkOptions, visit func(rel string, d fs.DirEntry) error) error {
	ig := &ignoreRules{}
	// 往上找仓库根目录。找到的话，从仓库根目录往下逐层读忽略文件；这些文件在 root 之上，它们的规则没法写成
	// "相对 root"，所以所有规则都相对仓库根目录，匹配时也用相对仓库根目录的路径（prefix + 相对 root 的路径）。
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
		// 最后一个就是 root 本身，下面的 walk 会读，这里不重复。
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
			return nil // 读不了的子目录跳过（权限不够等），和 fd / rg 一样不算整体失败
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
				// 用三下标切片限制容量：子目录没有忽略文件时零拷贝共享，有忽略文件时 append 自动分配新底层数组，兄弟目录互不影响。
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

// findRepoRoot 从 dir 往上找含 .git 的目录（pi 的 find.ts 也这样判断"是否在 git 仓库里"）。
// 返回仓库根目录，以及 dir 相对它的路径（用 /）。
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
