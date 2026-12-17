package ai

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
)

type ModelInfo struct {
	ID            string
	Name          string
	ContextWindow int
	MaxTokens     int
	Input         []string
}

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

func ModelListError(statusCode int, status string, body io.Reader) error {
	b, _ := io.ReadAll(io.LimitReader(body, 2048))
	msg := errorMessage(b)
	if msg == "" {
		msg = status
	}
	return fmt.Errorf("获取模型列表失败（HTTP %d）：%s", statusCode, msg)
}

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
