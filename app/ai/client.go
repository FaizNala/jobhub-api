package ai

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"go.laravel.com/httpclient"

	"app/models"
	"app/services"
)

var (
	ErrAINotConfigured         = errors.New("AI gateway API key is not configured")
	ErrUpstreamUnavailable     = errors.New("AI provider request failed")
	ErrInvalidStructuredOutput = errors.New("AI provider returned malformed audit JSON")
)

type CompletionUsage struct {
	PromptTokens     int64
	CompletionTokens int64
	CachedTokens     int64
	CostUSD          float64
}

type CompletionResult struct {
	ModelUsed string
	Audit     models.CVAuditResult
	Usage     CompletionUsage
}

type openAIChatResponse struct {
	Model   string `json:"model"`
	Choices []struct {
		FinishReason string `json:"finish_reason"`
		Message      struct {
			Content   string `json:"content"`
			ToolCalls []struct {
				Function struct {
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
		} `json:"message"`
	} `json:"choices"`
	Usage struct {
		PromptTokens        int64   `json:"prompt_tokens"`
		CompletionTokens    int64   `json:"completion_tokens"`
		Cost                float64 `json:"cost"`
		PromptTokensDetails struct {
			CachedTokens int64 `json:"cached_tokens"`
		} `json:"prompt_tokens_details"`
	} `json:"usage"`
}

func extractStructuredContent(resp *openAIChatResponse) string {
	if resp == nil || len(resp.Choices) == 0 {
		return ""
	}
	choice := resp.Choices[0]
	if content := strings.TrimSpace(choice.Message.Content); content != "" {
		return content
	}
	for _, tc := range choice.Message.ToolCalls {
		if args := strings.TrimSpace(tc.Function.Arguments); args != "" {
			return args
		}
	}
	slog.Warn("ai structured response empty",
		"model", resp.Model,
		"finish_reason", choice.FinishReason,
		"tool_calls", len(choice.Message.ToolCalls),
	)
	return ""
}

func normalizeBaseAndTimeout(cfg services.AIConfig) (string, time.Duration) {
	baseURL := strings.TrimRight(cmp.Or(strings.TrimSpace(cfg.BaseURL), "https://openrouter.ai/api/v1"), "/")
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = 45 * time.Second
	}
	return baseURL, timeout
}

func IsOpenRouterURL(baseURL string) bool {
	return strings.Contains(strings.ToLower(baseURL), "openrouter.ai")
}

func attachOpenRouterOptions(payload map[string]any, baseURL string, pricing models.AIModelPricing, requireParams bool) {
	if !IsOpenRouterURL(baseURL) {
		return
	}
	if len(pricing.FallbackModels.V) > 0 {
		chain := make([]string, 0, 1+len(pricing.FallbackModels.V))
		chain = append(chain, pricing.ModelID)
		chain = append(chain, pricing.FallbackModels.V...)
		payload["models"] = chain
	}
	if requireParams && pricing.SupportsJSONSchema {
		payload["provider"] = map[string]any{"require_parameters": true}
	}
}

func CompleteAuditJSON(
	ctx context.Context,
	cfg services.AIConfig,
	pricing models.AIModelPricing,
	systemPrompt, userPrompt string,
) (*CompletionResult, error) {
	if strings.TrimSpace(cfg.APIKey) == "" {
		return nil, ErrAINotConfigured
	}

	baseURL, timeout := normalizeBaseAndTimeout(cfg)

	maxTokens := pricing.MaxOutputTokens
	if maxTokens <= 0 {
		maxTokens = 1500
	}

	payload := map[string]any{
		"model": pricing.ModelID,
		"messages": []map[string]string{
			{"role": "system", "content": systemPrompt},
			{"role": "user", "content": userPrompt},
		},
		"max_tokens":      maxTokens,
		"temperature":     0.2,
		"stream":          false,
		"response_format": buildAuditResponseFormat(pricing.SupportsJSONSchema),
	}
	attachOpenRouterOptions(payload, baseURL, pricing, true)

	decoded, err := postStructuredPayload(ctx, cfg.APIKey, baseURL, timeout, pricing.ModelID, payload)
	if err != nil {
		return nil, err
	}

	audit, err := parseAuditResult(extractStructuredContent(decoded))
	if err != nil {
		return nil, err
	}

	return &CompletionResult{
		ModelUsed: cmp.Or(strings.TrimSpace(decoded.Model), pricing.ModelID),
		Audit:     audit,
		Usage: CompletionUsage{
			PromptTokens:     max(0, decoded.Usage.PromptTokens),
			CompletionTokens: max(0, decoded.Usage.CompletionTokens),
			CachedTokens:     max(0, decoded.Usage.PromptTokensDetails.CachedTokens),
			CostUSD:          max(0, decoded.Usage.Cost),
		},
	}, nil
}

func postStructuredPayload(
	ctx context.Context,
	apiKey, baseURL string,
	timeout time.Duration,
	modelID string,
	payload map[string]any,
) (*openAIChatResponse, error) {
	res, err := httpclient.Timeout(timeout).
		Token(apiKey).
		AcceptJSON().
		JSON(payload).
		Post(ctx, baseURL+"/chat/completions")
	if err != nil {
		slog.Warn("ai audit upstream unavailable", "model", modelID, "base_url", baseURL, "err", err)
		return nil, fmt.Errorf("%w: %v", ErrUpstreamUnavailable, err)
	}

	// Retry once without response_format for proxies/models (e.g. 9Router backends) that reject strict schema modes.
	if (res.Status == http.StatusBadRequest || res.Status == http.StatusUnprocessableEntity) && payload["response_format"] != nil {
		slog.Warn("ai audit retrying without response_format", "status", res.Status, "model", modelID, "base_url", baseURL, "body", trimToRunes(string(res.Body), 300))
		delete(payload, "response_format")
		res, err = httpclient.Timeout(timeout).
			Token(apiKey).
			AcceptJSON().
			JSON(payload).
			Post(ctx, baseURL+"/chat/completions")
		if err != nil {
			slog.Warn("ai audit retry unavailable", "model", modelID, "base_url", baseURL, "err", err)
			return nil, fmt.Errorf("%w: %v", ErrUpstreamUnavailable, err)
		}
	}

	if res.Status >= http.StatusBadRequest {
		slog.Warn("ai audit upstream failed", "status", res.Status, "model", modelID, "base_url", baseURL, "body", trimToRunes(string(res.Body), 300))
		return nil, fmt.Errorf("%w: HTTP %d", ErrUpstreamUnavailable, res.Status)
	}

	decoded, err := decodeStructuredResponse(res.Body)
	if err != nil {
		slog.Warn("ai structured response decode failed", "model", modelID, "base_url", baseURL, "snippet", trimToRunes(string(res.Body), 240), "err", err)
		return nil, fmt.Errorf("%w: %v", ErrInvalidStructuredOutput, err)
	}
	if len(decoded.Choices) == 0 {
		return nil, ErrInvalidStructuredOutput
	}
	// Retry once without response_format if the gateway returned HTTP 200 with empty structured output.
	if extractStructuredContent(&decoded) == "" && payload["response_format"] != nil {
		slog.Warn("ai retrying after empty structured output", "model", modelID, "base_url", baseURL)
		delete(payload, "response_format")
		res2, err2 := httpclient.Timeout(timeout).
			Token(apiKey).
			AcceptJSON().
			JSON(payload).
			Post(ctx, baseURL+"/chat/completions")
		if err2 == nil && res2.Status < http.StatusBadRequest {
			if decoded2, decErr := decodeStructuredResponse(res2.Body); decErr == nil && len(decoded2.Choices) > 0 {
				decoded = decoded2
			}
		}
	}
	return &decoded, nil
}

// decodeStructuredResponse handles standard JSON responses as well as proxies that ignore stream:false and emit SSE chunks.
func decodeStructuredResponse(body []byte) (openAIChatResponse, error) {
	trimmed := strings.TrimSpace(string(body))
	if !strings.HasPrefix(trimmed, "data:") {
		var decoded openAIChatResponse
		if err := json.Unmarshal([]byte(trimmed), &decoded); err != nil {
			return openAIChatResponse{}, err
		}
		return decoded, nil
	}

	var (
		assembled strings.Builder
		out       openAIChatResponse
	)
	for _, line := range strings.Split(trimmed, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if payload == "" || payload == "[DONE]" {
			continue
		}
		var chunk struct {
			Model   string `json:"model"`
			Choices []struct {
				FinishReason string `json:"finish_reason"`
				Delta        struct {
					Content string `json:"content"`
				} `json:"delta"`
			} `json:"choices"`
			Usage struct {
				PromptTokens        int64   `json:"prompt_tokens"`
				CompletionTokens    int64   `json:"completion_tokens"`
				Cost                float64 `json:"cost"`
				PromptTokensDetails struct {
					CachedTokens int64 `json:"cached_tokens"`
				} `json:"prompt_tokens_details"`
			} `json:"usage"`
		}
		if err := json.Unmarshal([]byte(payload), &chunk); err != nil {
			continue
		}
		if chunk.Model != "" {
			out.Model = chunk.Model
		}
		if chunk.Usage.PromptTokens > 0 || chunk.Usage.CompletionTokens > 0 {
			out.Usage.PromptTokens = chunk.Usage.PromptTokens
			out.Usage.CompletionTokens = chunk.Usage.CompletionTokens
			out.Usage.Cost = chunk.Usage.Cost
			out.Usage.PromptTokensDetails.CachedTokens = chunk.Usage.PromptTokensDetails.CachedTokens
		}
		if len(chunk.Choices) > 0 {
			assembled.WriteString(chunk.Choices[0].Delta.Content)
		}
	}
	if assembled.Len() == 0 {
		return openAIChatResponse{}, ErrInvalidStructuredOutput
	}
	out.Choices = append(out.Choices, struct {
		FinishReason string `json:"finish_reason"`
		Message      struct {
			Content   string `json:"content"`
			ToolCalls []struct {
				Function struct {
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
		} `json:"message"`
	}{})
	out.Choices[0].Message.Content = assembled.String()
	return out, nil
}

func parseAuditResult(raw string) (models.CVAuditResult, error) {
	trimmed := strings.TrimSpace(raw)
	if strings.HasPrefix(trimmed, "```") {
		trimmed = strings.TrimPrefix(trimmed, "```json")
		trimmed = strings.TrimPrefix(trimmed, "```")
		trimmed = strings.TrimSuffix(trimmed, "```")
		trimmed = strings.TrimSpace(trimmed)
	}
	if trimmed == "" {
		return models.CVAuditResult{}, ErrInvalidStructuredOutput
	}

	var parsed models.CVAuditResult
	if err := json.Unmarshal([]byte(trimmed), &parsed); err != nil {
		return models.CVAuditResult{}, fmt.Errorf("%w: %v", ErrInvalidStructuredOutput, err)
	}
	if strings.TrimSpace(parsed.Summary) == "" {
		return models.CVAuditResult{}, ErrInvalidStructuredOutput
	}

	parsed.OverallScore = min(100, max(0, parsed.OverallScore))
	if parsed.Strengths == nil {
		parsed.Strengths = []string{}
	}
	if parsed.Gaps == nil {
		parsed.Gaps = []string{}
	}
	if parsed.MissingKeywords == nil {
		parsed.MissingKeywords = []string{}
	}
	if parsed.BulletRewrites == nil {
		parsed.BulletRewrites = []models.CVAuditRewrite{}
	}

	return parsed, nil
}

func buildAuditResponseFormat(supportsSchema bool) map[string]any {
	if !supportsSchema {
		return map[string]any{"type": "json_object"}
	}

	return map[string]any{
		"type": "json_schema",
		"json_schema": map[string]any{
			"name":   "cv_audit_result",
			"strict": true,
			"schema": map[string]any{
				"type":                 "object",
				"additionalProperties": false,
				"required": []string{
					"overall_score",
					"summary",
					"strengths",
					"gaps",
					"missing_keywords",
					"bullet_rewrites",
				},
				"properties": map[string]any{
					"overall_score": map[string]any{"type": "integer"},
					"summary":       map[string]any{"type": "string"},
					"strengths": map[string]any{
						"type":  "array",
						"items": map[string]any{"type": "string"},
					},
					"gaps": map[string]any{
						"type":  "array",
						"items": map[string]any{"type": "string"},
					},
					"missing_keywords": map[string]any{
						"type":  "array",
						"items": map[string]any{"type": "string"},
					},
					"bullet_rewrites": map[string]any{
						"type": "array",
						"items": map[string]any{
							"type":                 "object",
							"additionalProperties": false,
							"required":             []string{"section", "original", "suggested", "reason"},
							"properties": map[string]any{
								"section":   map[string]any{"type": "string"},
								"original":  map[string]any{"type": "string"},
								"suggested": map[string]any{"type": "string"},
								"reason":    map[string]any{"type": "string"},
							},
						},
					},
				},
			},
		},
	}
}
