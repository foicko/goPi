package openai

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
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(baseURL, "/")+"/models", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("authorization", "Bearer "+apiKey)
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
