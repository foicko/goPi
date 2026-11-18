package anthropic

// ListModels：GET {baseURL}/v1/models，列出端点上的模型（设置页面"从接口获取模型列表"用）。
// pi 没有对应的函数（它用内置的模型目录），见 ai/model_list.go。

import (
	"context"
	"net/http"
	"strings"

	"gopi/ai"
)

// ListModels 列出 Anthropic Messages 兼容端点上的模型。鉴权和发消息一样用 x-api-key。
func ListModels(ctx context.Context, baseURL, apiKey string) ([]ai.ModelInfo, error) {
	if baseURL == "" {
		baseURL = DefaultBaseURL
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(baseURL, "/")+"/v1/models?limit=1000", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("x-api-key", apiKey)
	req.Header.Set("anthropic-version", DefaultVersion)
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
