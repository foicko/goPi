package coding

// 提示词模板。对应 pi 的 packages/coding-agent/src/core/prompt-templates.ts：
//
//	PromptTemplate        ← PromptTemplate
//	LoadPromptTemplates   ← loadPromptTemplates（includeDefaults 的两个目录）
//	loadTemplateFromFile  ← loadTemplateFromFile
//	parseCommandArgs      ← parseCommandArgs
//	substituteArgs        ← substituteArgs
//	ExpandPromptTemplate  ← expandPromptTemplate
//
// 模板是一个 Markdown 文件，文件名就是命令名：review.md 让用户可以发 "/review src/main.go"，
// 消息在发给模型之前换成文件正文，正文里的 $1、$@ 换成参数。适合反复要写的长要求（代码审查清单、发版步骤）。
//
// goPi 找模板的目录：<用户配置目录>/gopi/prompts（pi 的 ~/.pi/agent/prompts）和 <工作目录>/.gopi/prompts
// （pi 的 <cwd>/.pi/prompts），都不往子目录里找。同名的模板都保留，展开时用第一个（pi 的 dedupePrompts 会
// 记一条诊断，效果相同）。

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// PromptTemplate 是一个提示词模板（pi 的 PromptTemplate）。
type PromptTemplate struct {
	Name         string `json:"name"`
	Description  string `json:"description"`
	ArgumentHint string `json:"argumentHint,omitempty"`
	Content      string `json:"-"`
	FilePath     string `json:"filePath"`
}

// PromptTemplateDirs 返回要找模板的目录：全局的在前，项目的在后（pi 的顺序）。agentDir 为空时跳过全局的。
func PromptTemplateDirs(cwd, agentDir string) []string {
	var dirs []string
	if agentDir != "" {
		dirs = append(dirs, filepath.Join(agentDir, "prompts"))
	}
	return append(dirs, filepath.Join(cwd, ".gopi", "prompts"))
}

// LoadPromptTemplates 加载 dirs 里的 .md 文件（不进子目录）。
func LoadPromptTemplates(dirs []string) ([]PromptTemplate, []Diagnostic) {
	var out []PromptTemplate
	var diags []Diagnostic
	seen := map[string]string{}
	for _, dir := range dirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			p := filepath.Join(dir, e.Name())
			st, err := os.Stat(p) // 跟随符号链接
			if err != nil || !st.Mode().IsRegular() || !strings.HasSuffix(e.Name(), ".md") {
				continue
			}
			t, err := loadTemplateFromFile(p)
			if err != nil {
				diags = append(diags, Diagnostic{Message: err.Error(), Path: p})
				continue
			}
			if first, ok := seen[t.Name]; ok {
				diags = append(diags, Diagnostic{Message: "name \"" + t.Name + "\" collision (using " + first + ")", Path: p})
			} else {
				seen[t.Name] = p
			}
			out = append(out, t)
		}
	}
	return out, diags
}

// loadTemplateFromFile 对应 pi 的 loadTemplateFromFile：说明取 frontmatter 的 description，
// 没有时用正文第一个非空行（最多 60 个字符）。
func loadTemplateFromFile(path string) (PromptTemplate, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return PromptTemplate{}, err
	}
	fm, body := parseFrontmatter(string(raw))
	t := PromptTemplate{
		Name:         strings.TrimSuffix(filepath.Base(path), ".md"),
		Description:  frontmatterString(fm, "description"),
		ArgumentHint: frontmatterString(fm, "argument-hint"),
		Content:      body,
		FilePath:     path,
	}
	if t.Description == "" {
		for _, line := range strings.Split(body, "\n") {
			if strings.TrimSpace(line) == "" {
				continue
			}
			r := []rune(line)
			if len(r) > 60 {
				t.Description = string(r[:60]) + "..."
			} else {
				t.Description = line
			}
			break
		}
	}
	return t, nil
}

// parseCommandArgs 对应 pi 的 parseCommandArgs：按空白切参数，像 bash 一样认引号。
// 引号只在参数开头才算（所以 don't 里的 ' 是普通字符）；"" 是一个空参数；没闭合的引号当普通字符。
func parseCommandArgs(s string) []string {
	runes := []rune(s)
	var args []string
	var cur strings.Builder
	hasToken := false
	var quote rune
	quoteStart := 0
	for i := 0; i < len(runes); i++ {
		c := runes[i]
		switch {
		case quote != 0:
			if c == '\\' && i+1 < len(runes) && runes[i+1] == quote {
				cur.WriteRune(quote) // "say \"hi\"" → say "hi"
				i++
			} else if c == quote {
				quote = 0
			} else {
				cur.WriteRune(c)
			}
		case (c == '"' || c == '\'') && !hasToken:
			quote = c
			quoteStart = i
			hasToken = true
		case unicode.IsSpace(c):
			if hasToken {
				args = append(args, cur.String())
				cur.Reset()
				hasToken = false
			}
		default:
			cur.WriteRune(c)
			hasToken = true
		}
		if quote != 0 && i == len(runes)-1 {
			// 没闭合的引号：把引号当普通字符，从它后面重新解析（打开引号时 cur 一定是空的）。
			quote = 0
			cur.Reset()
			cur.WriteRune(runes[quoteStart])
			i = quoteStart
		}
	}
	if hasToken {
		args = append(args, cur.String())
	}
	return args
}

var templateArgPattern = regexp.MustCompile(`\$\{(\d+|ARGUMENTS|@):-([^}]*)\}|\$\{@:(\d+)(?::(\d+))?\}|\$(ARGUMENTS|@|\d+)`)

// substituteArgs 对应 pi 的 substituteArgs，支持：
//
//	$1 $2 …                第几个参数（没有时为空）
//	$@ / $ARGUMENTS        全部参数，用空格连起来
//	${N:-默认值}            第 N 个参数，没有或为空时用默认值；${@:-默认值} 同理
//	${@:N} / ${@:N:L}      从第 N 个起的参数 / 从第 N 个起的 L 个
//
// 只替换模板本身：参数里出现的 $1 不会再被替换。
func substituteArgs(content string, args []string) string {
	all := strings.Join(args, " ")
	return templateArgPattern.ReplaceAllStringFunc(content, func(m string) string {
		g := templateArgPattern.FindStringSubmatch(m)
		defTarget, defValue, sliceStart, sliceLen, simple := g[1], g[2], g[3], g[4], g[5]
		switch {
		case defTarget != "":
			value := all
			if defTarget != "@" && defTarget != "ARGUMENTS" {
				value = argAt(args, defTarget)
			}
			if value == "" {
				return defValue
			}
			return value
		case sliceStart != "":
			start, _ := strconv.Atoi(sliceStart)
			start = max(0, start-1) // 用户写的从 1 开始；0 也当 1（bash 的习惯）
			if start > len(args) {
				start = len(args)
			}
			end := len(args)
			if sliceLen != "" {
				n, _ := strconv.Atoi(sliceLen)
				end = min(len(args), start+n)
			}
			return strings.Join(args[start:end], " ")
		case simple == "ARGUMENTS" || simple == "@":
			return all
		default:
			return argAt(args, simple)
		}
	})
}

func argAt(args []string, n string) string {
	i, err := strconv.Atoi(n)
	if err != nil || i < 1 || i > len(args) {
		return ""
	}
	return args[i-1]
}

var templateCommandPattern = regexp.MustCompile(`^/(\S+)(?:\s+([\s\S]*))?$`)

// ExpandPromptTemplate 对应 pi 的 expandPromptTemplate：text 是 "/模板名 参数…" 且有这个模板时，返回展开后的正文；
// 否则原样返回。
func ExpandPromptTemplate(text string, templates []PromptTemplate) string {
	if !strings.HasPrefix(text, "/") {
		return text
	}
	m := templateCommandPattern.FindStringSubmatch(text)
	if m == nil {
		return text
	}
	for _, t := range templates {
		if t.Name == m[1] {
			return substituteArgs(t.Content, parseCommandArgs(m[2]))
		}
	}
	return text
}
