package coding

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

type PromptTemplate struct {
	Name         string `json:"name"`
	Description  string `json:"description"`
	ArgumentHint string `json:"argumentHint,omitempty"`
	Content      string `json:"-"`
	FilePath     string `json:"filePath"`
}

func PromptTemplateDirs(cwd, agentDir string) []string {
	var dirs []string
	if agentDir != "" {
		dirs = append(dirs, filepath.Join(agentDir, "prompts"))
	}
	return append(dirs, filepath.Join(cwd, ".gopi", "prompts"))
}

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
			st, err := os.Stat(p)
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
			start = max(0, start-1)
			if start > len(args) {
				start = len(args)
			}
			end := len(args)
			if sliceLen != "" {
				n, _ := strconv.Atoi(sliceLen)
				end = start + min(len(args)-start, n)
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
