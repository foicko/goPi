package openai

// ListModels：GET {baseURL}/models，列出端点上的模型（设置页面"从接口获取模型列表"用）。
// pi 没有对应的函数（它用内置的模型目录），见 ai/model_list.go。

import (
	"context"
	"net/http"
	"strings"

	"gopi/ai"
)

// ListModels 列出 OpenAI 兼容端点上的模型。鉴权和发请求一样用 Bearer。
func ListModels(ctx context.Context, baseURL, apiKey string) ([]ai.ModelInfo, error) {
	if baseURL == "" {
		baseURL = DefaultBaseURL
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(baseURL, "/")+"/models", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("authorization", "Bearer "+apiKey)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return nil, ai.ModelListError(resp.StatusCode, resp.Status, resp.Body)
	}
	return ai.ParseModelList(resp.Body)
}
