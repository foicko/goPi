package coding

import (
	"strings"
)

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
		default:
			if j := strings.Index(value, " #"); j >= 0 {
				value = strings.TrimSpace(value[:j])
			}
			out[key] = value
		}
	}
	return out
}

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

func frontmatterString(fm map[string]any, key string) string {
	s, _ := fm[key].(string)
	return s
}
