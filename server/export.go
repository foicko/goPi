package server

// 把会话导出成一个独立的 HTML 文件。对应 pi 的 packages/coding-agent/src/core/export-html/（RPC 的 export_html）。
//
// pi 的导出页面是一个完整的小应用（模板 + 打包好的 JS，能展开会话树、渲染 Markdown、高亮代码）。
// goPi 只做一个不带脚本的静态页面：用户消息、assistant 的回复（思考过程折叠起来）、工具调用的参数和结果
// （结果折叠起来）、用户附带的图片。用 html/template 生成，所有内容都经过转义，导出的文件可以放心地发给别人打开。
// 文字按原样显示（white-space: pre-wrap），不渲染 Markdown。

import (
	"bytes"
	"encoding/json"
	"html/template"
	"net/http"
	"strings"
	"time"

	"gopi/ai"
	"gopi/protocol"
)

// exportBlock 是页面上的一块内容。
type exportBlock struct {
	Kind  string // text、thinking、image、tool
	Text  string
	Image template.URL // data: URL（只用于 image/* 的 base64，见 imageURL）
	Tool  string
	Args  string
	// Result 是工具结果的文字；IsError 时用红色边框。
	Result  string
	IsError bool
}

// exportMessage 是页面上的一条消息。
type exportMessage struct {
	Role   string // user、assistant
	Time   string
	Model  string
	Blocks []exportBlock
}

var exportTemplate = template.Must(template.New("export").Parse(`<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{.Title}}</title>
<style>
:root { --bg: #fafaf9; --fg: #1c1917; --muted: #78716c; --card: #ffffff; --border: #e7e5e4; --user: #eef2ff; --code: #f5f5f4; --err: #dc2626; }
@media (prefers-color-scheme: dark) {
  :root { --bg: #1c1917; --fg: #e7e5e4; --muted: #a8a29e; --card: #292524; --border: #44403c; --user: #312e81; --code: #1f1d1b; --err: #f87171; }
}
* { box-sizing: border-box; }
body { margin: 0; background: var(--bg); color: var(--fg); font: 15px/1.6 system-ui, -apple-system, "Segoe UI", "Microsoft YaHei", sans-serif; }
main { max-width: 860px; margin: 0 auto; padding: 32px 16px 64px; }
h1 { font-size: 22px; margin: 0 0 4px; }
.meta { color: var(--muted); font-size: 13px; margin-bottom: 28px; }
.msg { background: var(--card); border: 1px solid var(--border); border-radius: 12px; padding: 14px 16px; margin: 14px 0; }
.msg.user { background: var(--user); }
.who { color: var(--muted); font-size: 12px; margin-bottom: 6px; }
.text { white-space: pre-wrap; word-wrap: break-word; }
details { margin: 8px 0; }
summary { cursor: pointer; color: var(--muted); font-size: 13px; }
.thinking { color: var(--muted); font-style: italic; white-space: pre-wrap; }
pre { background: var(--code); border-radius: 8px; padding: 10px 12px; overflow-x: auto; font: 13px/1.5 ui-monospace, "Cascadia Code", Consolas, monospace; white-space: pre-wrap; word-wrap: break-word; }
.tool { border-left: 3px solid var(--border); padding-left: 10px; margin: 10px 0; }
.tool.error { border-left-color: var(--err); }
.tool-name { font: 600 13px ui-monospace, Consolas, monospace; }
img { max-width: 100%; border-radius: 8px; margin: 6px 0; }
</style>
</head>
<body>
<main>
<h1>{{.Title}}</h1>
<div class="meta">goPi 会话 {{.ID}} · 导出于 {{.Exported}}</div>
{{range .Messages}}
<section class="msg {{.Role}}">
  <div class="who">{{if eq .Role "user"}}用户{{else}}助手{{if .Model}} · {{.Model}}{{end}}{{end}}{{if .Time}} · {{.Time}}{{end}}</div>
  {{range .Blocks}}
    {{if eq .Kind "text"}}<div class="text">{{.Text}}</div>
    {{else if eq .Kind "thinking"}}<details><summary>思考过程</summary><div class="thinking">{{.Text}}</div></details>
    {{else if eq .Kind "image"}}<img src="{{.Image}}" alt="图片">
    {{else if eq .Kind "tool"}}<div class="tool{{if .IsError}} error{{end}}">
      <div class="tool-name">{{.Tool}}</div>
      <pre>{{.Args}}</pre>
      {{if .Result}}<details><summary>{{if .IsError}}出错的结果{{else}}结果{{end}}</summary><pre>{{.Result}}</pre></details>{{end}}
    </div>
    {{end}}
  {{end}}
</section>
{{end}}
</main>
</body>
</html>
`))

// imageURL 把图片变成 data: URL。只接受 image/* 和看起来是 base64 的数据：html/template 对 template.URL
// 不再检查，所以这里自己保证它不会变成 javascript: 之类的东西。
func imageURL(img ai.ImageContent) (template.URL, bool) {
	if !strings.HasPrefix(img.MimeType, "image/") || strings.ContainsAny(img.MimeType, `"'<> `) {
		return "", false
	}
	for _, c := range img.Data {
		if !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '+' || c == '/' || c == '=') {
			return "", false
		}
	}
	return template.URL("data:" + img.MimeType + ";base64," + img.Data), true
}

// buildExport 把消息变成页面要显示的内容：工具结果挂到对应的工具调用下面，不单独成一条。
func buildExport(messages []ai.Message) []exportMessage {
	var out []exportMessage
	toolIndex := map[string][2]int{} // 工具调用 id → (消息下标, 块下标)
	stamp := func(ms int64) string {
		if ms == 0 {
			return ""
		}
		return time.UnixMilli(ms).Format("2006-01-02 15:04:05")
	}
	contentBlocks := func(content []ai.Content) []exportBlock {
		var blocks []exportBlock
		for _, c := range content {
			switch b := c.(type) {
			case ai.TextContent:
				if strings.TrimSpace(b.Text) != "" {
					blocks = append(blocks, exportBlock{Kind: "text", Text: b.Text})
				}
			case ai.ImageContent:
				if u, ok := imageURL(b); ok {
					blocks = append(blocks, exportBlock{Kind: "image", Image: u})
				}
			}
		}
		return blocks
	}
	for _, m := range messages {
		switch msg := m.(type) {
		case *ai.UserMessage:
			out = append(out, exportMessage{Role: "user", Time: stamp(msg.Timestamp), Blocks: contentBlocks(msg.Content)})
		case *ai.AssistantMessage:
			em := exportMessage{Role: "assistant", Time: stamp(msg.Timestamp), Model: msg.Model}
			for _, c := range msg.Content {
				switch b := c.(type) {
				case ai.TextContent:
					if strings.TrimSpace(b.Text) != "" {
						em.Blocks = append(em.Blocks, exportBlock{Kind: "text", Text: b.Text})
					}
				case ai.ThinkingContent:
					if strings.TrimSpace(b.Thinking) != "" {
						em.Blocks = append(em.Blocks, exportBlock{Kind: "thinking", Text: b.Thinking})
					}
				case ai.ToolCall:
					var pretty bytes.Buffer
					if json.Indent(&pretty, b.Arguments, "", "  ") != nil {
						pretty.Reset()
						pretty.Write(b.Arguments)
					}
					toolIndex[b.ID] = [2]int{len(out), len(em.Blocks)}
					em.Blocks = append(em.Blocks, exportBlock{Kind: "tool", Tool: b.Name, Args: pretty.String()})
				}
			}
			if msg.ErrorMessage != "" {
				em.Blocks = append(em.Blocks, exportBlock{Kind: "text", Text: "（出错：" + msg.ErrorMessage + "）"})
			}
			out = append(out, em)
		case *ai.ToolResultMessage:
			var text strings.Builder
			for _, c := range msg.Content {
				if t, ok := c.(ai.TextContent); ok {
					text.WriteString(t.Text)
				} else if _, ok := c.(ai.ImageContent); ok {
					text.WriteString("[图片]")
				}
			}
			if at, ok := toolIndex[msg.ToolCallID]; ok {
				b := &out[at[0]].Blocks[at[1]]
				b.Result, b.IsError = text.String(), msg.IsError
			}
		}
	}
	return out
}

// handleExport 返回会话的 HTML（Content-Disposition: attachment，浏览器直接下载）。
func (s *Server) handleExport(w http.ResponseWriter, r *http.Request, sess *Session) {
	reader, ok := sess.runner.(protocol.TranscriptReader)
	if !ok {
		writeError(w, http.StatusNotImplemented, errNotSupported.Error())
		return
	}
	info := sess.Info()
	title := info.Title
	if title == "" {
		title = "goPi 会话"
	}
	var buf bytes.Buffer
	err := exportTemplate.Execute(&buf, map[string]any{
		"Title": title, "ID": sess.ID, "Exported": time.Now().Format("2006-01-02 15:04"),
		"Messages": buildExport(reader.Transcript()),
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="gopi-session-`+sess.ID+`.html"`)
	// 导出的页面不需要运行任何脚本；万一在本站直接打开，也不让它执行脚本。
	w.Header().Set("Content-Security-Policy", "default-src 'none'; img-src data:; style-src 'unsafe-inline'")
	w.Write(buf.Bytes())
}
