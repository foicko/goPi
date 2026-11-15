package coding

// Markdown 文件开头的 frontmatter（--- 包起来的 YAML）。对应 pi 的 packages/coding-agent/src/utils/frontmatter.ts：
//
//	parseFrontmatter ← parseFrontmatter（extractFrontmatter + yaml.parse）
//	stripFrontmatter ← stripFrontmatter
//
// pi 用 yaml 库解析整段 YAML。技能和提示词模板只用到几个顶层的字符串和布尔字段（name、description、
// argument-hint、disable-model-invocation），所以 goPi 手写一个只认这些的小解析器：
//
//	key: value              普通值（去掉首尾空白）
//	key: "value" / 'value'  带引号的值（双引号里认 \" \\ \n 转义，单引号里 '' 表示一个 '）
//	key: >  / key: |        多行文字：后面缩进的行，> 折成一行（空行变换行），| 保留换行
//	true / false            布尔值
//
// 缩进的行（嵌套对象、列表）在不属于多行文字时忽略。解析不了的写法不报错，只是取不到那个字段。

import (
	"strings"
)

// parseFrontmatter 把 content 分成 frontmatter 的字段和正文（pi 的 parseFrontmatter）。
// 没有 frontmatter 时字段为空、正文是全部内容。换行统一成 \n，去掉 UTF-8 BOM。
func parseFrontmatter(content string) (map[string]any, string) {
	normalized := strings.ReplaceAll(strings.TrimPrefix(content, "\uFEFF"), "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	if !strings.HasPrefix(normalized, "---") {
		return map[string]any{}, normalized
	}
	end := strings.Index(normalized[3:], "\n---")
	if end < 0 {
		return map[string]any{}, normalized
	}
	end += 3
	yaml := normalized[min(4, len(normalized)):end]
	body := strings.TrimSpace(normalized[min(end+4, len(normalized)):])
	return parseSimpleYAML(yaml), body
}

// stripFrontmatter 只返回正文（pi 的 stripFrontmatter）。
func stripFrontmatter(content string) string {
	_, body := parseFrontmatter(content)
	return body
}

func parseSimpleYAML(src string) map[string]any {
	out := map[string]any{}
	lines := strings.Split(src, "\n")
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		if line == "" || line[0] == ' ' || line[0] == '\t' || line[0] == '#' {
			continue
		}
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		switch {
		case value == ">" || value == "|" || value == ">-" || value == "|-" || value == ">+" || value == "|+":
			// 多行文字：收集后面所有缩进的行（以及中间的空行）。
			var block []string
			for i+1 < len(lines) && (lines[i+1] == "" || lines[i+1][0] == ' ' || lines[i+1][0] == '\t') {
				i++
				block = append(block, strings.TrimSpace(lines[i]))
			}
			for len(block) > 0 && block[len(block)-1] == "" {
				block = block[:len(block)-1]
			}
			if value[0] == '|' {
				out[key] = strings.Join(block, "\n")
			} else {
				out[key] = foldLines(block)
			}
		case strings.HasPrefix(value, `"`) && strings.HasSuffix(value, `"`) && len(value) >= 2:
			out[key] = unquoteDouble(value[1 : len(value)-1])
		case strings.HasPrefix(value, "'") && strings.HasSuffix(value, "'") && len(value) >= 2:
			out[key] = strings.ReplaceAll(value[1:len(value)-1], "''", "'")
		case value == "true":
			out[key] = true
		case value == "false":
			out[key] = false
		case value == "":
			// 值在下一行（嵌套对象或列表）：goPi 不需要，跳过。
		default:
			// 普通值后面的 " #注释" 去掉。
			if j := strings.Index(value, " #"); j >= 0 {
				value = strings.TrimSpace(value[:j])
			}
			out[key] = value
		}
	}
	return out
}

// foldLines 是 YAML 的 > 折叠：相邻的非空行用空格连起来，空行变成换行。
func foldLines(block []string) string {
	var b strings.Builder
	for i, l := range block {
		switch {
		case l == "":
			b.WriteString("\n")
		case i > 0 && block[i-1] != "":
			b.WriteString(" " + l)
		default:
			b.WriteString(l)
		}
	}
	return b.String()
}

func unquoteDouble(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			i++
			switch s[i] {
			case 'n':
				b.WriteByte('\n')
			case 't':
				b.WriteByte('\t')
			default:
				b.WriteByte(s[i])
			}
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// frontmatterString 取字符串字段；不是字符串时返回空。
func frontmatterString(fm map[string]any, key string) string {
	s, _ := fm[key].(string)
	return s
}
