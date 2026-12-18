package anthropic

import (
	"context"
	"net/http"
	"strings"
	"time"

	"gopi/ai"
	"gopi/ai/providers/internal/streamhttp"
)

func ListModels(ctx context.Context, baseURL, apiKey string) ([]ai.ModelInfo, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if baseURL == "" {
		baseURL = DefaultBaseURL
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(baseURL, "/")+"/v1/models?limit=1000", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("x-api-key", apiKey)
	req.Header.Set("anthropic-version", DefaultVersion)
	resp, err := streamhttp.ModelListClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return nil, ai.ModelListError(resp.StatusCode, resp.Status, resp.Body)
	}
	return ai.ParseModelList(resp.Body)
}
