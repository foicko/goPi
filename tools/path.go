package tools

// 对应 pi 的 packages/coding-agent/src/core/tools/path-utils.ts 和 utils/paths.ts 里工具用到的部分：
//
//	normalizePath     ← normalizePath（去掉 @ 前缀、统一 Unicode 空格、Git Bash 风格路径、展开 ~）
//	resolveToCwd      ← resolveToCwd（再交给 env.Env.Abs 解析成绝对路径）
//	resolveReadPath   ← resolveReadPathAsync（文件不存在时试几个常见的变体）
//
// 为什么要做这些：路径是模型写的，模型常常
//   - 照抄用户输入里的 "@src/main.go"（很多工具用 @ 引用文件）；
//   - 从网页或截图文件名里复制来不间断空格（macOS 截图文件名里 "AM" 前面就是一个 U+202F）；
//   - 在 Windows 上照 Git Bash 的习惯写 "/c/Users/..."。
// 先把这些修好，比让模型因为"文件不存在"再试一次省事得多。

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

// unicodeSpaces 是要换成普通空格的各种 Unicode 空格（不间断空格、各种宽度的空格、全角空格……）。
var unicodeSpaces = regexp.MustCompile("[\u00A0\u2000-\u200A\u202F\u205F\u3000]")

// windowsShellPath 匹配 Git Bash / Cygwin / WSL 风格的盘符路径：/c、/c/Users、/mnt/c/…、/cygdrive/c/…
var windowsShellPath = regexp.MustCompile(`(?i)^/(?:mnt/|cygdrive/)?([a-z])(?:/(.*))?$`)

// amPmSpacePattern 匹配 macOS 截图文件名里 AM/PM 前的普通空格（实际磁盘上可能是 U+202F）。
var amPmSpacePattern = regexp.MustCompile(`(?i) (AM|PM)\.`)

// normalizePath 把模型写的路径整理成正常的路径（还可能是相对路径）。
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

// normalizeWindowsShellPath 把 "/c/Users/me" 换成 `C:\Users\me`。已经含反斜杠或是 UNC（//server）的不动。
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

// resolveToCwd 把模型写的路径解析成绝对路径（相对路径以工作目录为基准）。
func resolveToCwd(e env.Env, p string) string {
	return e.Abs(normalizePath(p))
}

// resolveReadPath 和 resolveToCwd 一样，但文件不存在时再试几个变体，找到就用找到的那个：
//   - macOS 截图文件名 "Screenshot 2024-01-01 at 10.00.00 AM.png" 里 AM 前面其实是 U+202F；
//   - macOS 的文件名是 NFD（é 存成 e + 重音符），模型写的是 NFC；
//   - 文件名里的 ' 其实是弯引号 ’。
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
