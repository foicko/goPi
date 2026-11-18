package ai

// 列出端点上有哪些模型（GET /v1/models 或 GET /models），给设置页面的"从接口获取模型列表"用。
//
// pi 没有通用的模型发现：它靠内置的模型目录（pi.dev/models），llama.cpp 这类本地服务由扩展去查。
// goPi 没有模型目录，所以加了这一步，省得用户手抄模型 ID。两种协议的响应都是 {"data": [{"id": …}, …]}，
// 解析放在这里，两个 provider 各自负责请求怎么发（地址和鉴权头不同）。

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
)

// ModelInfo 是端点报告的一个模型。各家给的字段不一样，拿不到的就是零值。
type ModelInfo struct {
	ID            string
	Name          string
	ContextWindow int
	MaxTokens     int
	// Input 是端点报告的输入类型（DeepSeek 等的 input_modalities，例如 ["text"]）；没报告时为 nil。
	Input []string
}

// ParseModelList 解析 {"data": [...]} 形式的模型列表。认识的字段：
// id；display_name / name；max_input_tokens / context_window / context_length；max_tokens / max_output_tokens；
// input_modalities（只保留 text 和 image）。
func ParseModelList(r io.Reader) ([]ModelInfo, error) {
	var body struct {
		Data []struct {
			ID             string   `json:"id"`
			DisplayName    string   `json:"display_name"`
			Name           string   `json:"name"`
			MaxInputTokens int      `json:"max_input_tokens"`
			ContextWindow  int      `json:"context_window"`
			ContextLength  int      `json:"context_length"`
			MaxTokens      int      `json:"max_tokens"`
			MaxOutput      int      `json:"max_output_tokens"`
			Modalities     []string `json:"input_modalities"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(r, 8<<20)).Decode(&body); err != nil {
		return nil, fmt.Errorf("模型列表的格式不对：%w", err)
	}
	out := make([]ModelInfo, 0, len(body.Data))
	for _, d := range body.Data {
		if d.ID == "" {
			continue
		}
		info := ModelInfo{ID: d.ID, Name: firstNonEmpty(d.DisplayName, d.Name)}
		info.ContextWindow = firstPositive(d.MaxInputTokens, d.ContextWindow, d.ContextLength)
		info.MaxTokens = firstPositive(d.MaxOutput, d.MaxTokens)
		for _, m := range d.Modalities {
			if m == "text" || m == "image" {
				info.Input = append(info.Input, m)
			}
		}
		if info.Name == info.ID {
			info.Name = ""
		}
		out = append(out, info)
	}
	return out, nil
}

// ModelListError 把非 2xx 的响应变成错误。服务端的错误说明通常是 {"error": {"message": …}}
// （两种协议都是；和 providers 里的 parseErrorBody 同一个思路），能取出来就只显示这一句，
// 取不出来才用状态行（status，例如 "404 Not Found"）。
//
// 参数是状态码、状态行和响应体，而不是 *http.Response：ai 包不依赖 net/http（见 retry.go 的 Header）。
func ModelListError(statusCode int, status string, body io.Reader) error {
	b, _ := io.ReadAll(io.LimitReader(body, 2048))
	msg := errorMessage(b)
	if msg == "" {
		msg = status
	}
	return fmt.Errorf("获取模型列表失败（HTTP %d）：%s", statusCode, msg)
}

// errorMessage 从错误响应体里取出说明：error.message、字符串形式的 error、顶层 message，都没有就是原文。
func errorMessage(body []byte) string {
	var w struct {
		Error   json.RawMessage `json:"error"`
		Message string          `json:"message"`
	}
	if json.Unmarshal(body, &w) == nil {
		var obj struct {
			Message string `json:"message"`
		}
		var s string
		switch {
		case json.Unmarshal(w.Error, &obj) == nil && obj.Message != "":
			return obj.Message
		case json.Unmarshal(w.Error, &s) == nil && s != "":
			return s
		case w.Message != "":
			return w.Message
		}
	}
	return strings.TrimSpace(string(body))
}

func firstNonEmpty(vs ...string) string {
	for _, v := range vs {
		if v != "" {
			return v
		}
	}
	return ""
}

func firstPositive(vs ...int) int {
	for _, v := range vs {
		if v > 0 {
			return v
		}
	}
	return 0
}
