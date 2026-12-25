package ai

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"strconv"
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
		timeout = 60 * time.Second
	}
	return baseURL, timeout
}

func IsOpenRouterURL(baseURL string) bool {
	return strings.Contains(strings.ToLower(baseURL), "openrouter.ai")
}

func attachOpenRouterOptions(payload map[string]any, baseURL string, pricing models.AIModelConfig, requireParams bool) {
	if !IsOpenRouterURL(baseURL) {
		return
	}
	if requireParams && pricing.SupportsJSONSchema {
		payload["provider"] = map[string]any{"require_parameters": true}
	}
}

func CompleteAuditJSON(
	ctx context.Context,
	cfg services.AIConfig,
	pricing models.AIModelConfig,
	systemPrompt, userPrompt string,
) (*CompletionResult, error) {
	if strings.TrimSpace(cfg.APIKey) == "" {
		return nil, ErrAINotConfigured
	}

	baseURL, timeout := normalizeBaseAndTimeout(cfg)

	// Leave headroom for reasoning models that share max_tokens between thinking and JSON output.
	maxTokens := min(max(pricing.MaxOutputTokens, 4096), 6144)

	payload := map[string]any{
		"model": pricing.ModelID,
		"messages": []map[string]string{
			{"role": "system", "content": systemPrompt},
			{"role": "user", "content": userPrompt},
		},
		"max_tokens":      maxTokens,
		"temperature":     0,
		"stream":          false,
		"response_format": buildAuditResponseFormat(pricing.SupportsJSONSchema),
	}
	attachOpenRouterOptions(payload, baseURL, pricing, true)

	decoded, err := postStructuredPayload(ctx, cfg.APIKey, baseURL, timeout, pricing.ModelID, payload)
	if err != nil {
		return nil, err
	}

	rawContent := extractStructuredContent(decoded)
	audit, err := parseAuditResult(rawContent)
	accumUsage := CompletionUsage{
		PromptTokens:     max(0, decoded.Usage.PromptTokens),
		CompletionTokens: max(0, decoded.Usage.CompletionTokens),
		CachedTokens:     max(0, decoded.Usage.PromptTokensDetails.CachedTokens),
		CostUSD:          max(0, decoded.Usage.Cost),
	}
	if err != nil {
		finishReason := ""
		if len(decoded.Choices) > 0 {
			finishReason = decoded.Choices[0].FinishReason
		}
		slog.Warn("ai audit parse failed, retrying once",
			"model", cmp.Or(strings.TrimSpace(decoded.Model), pricing.ModelID),
			"finish_reason", finishReason,
			"len", len(rawContent),
			"snippet", trimToRunes(rawContent, 240),
			"err", err,
		)
		delete(payload, "response_format")
		retryPrompt := userPrompt + "\n\nIMPORTANT: Return ONLY a single valid JSON object. overall_score must be an integer 0-100. bullet_rewrites must be an array of objects with section, target_type, source_id, bullet_index, original, suggested, reason."
		if finishReason == "length" {
			payload["max_tokens"] = 8192
			retryPrompt += " Keep every summary, strength, gap, and reason concise (1 short sentence, under 25 words) so the full JSON completes cleanly."
		}
		payload["messages"] = []map[string]string{
			{"role": "system", "content": systemPrompt},
			{"role": "user", "content": retryPrompt},
		}
		retryDecoded, retryErr := postStructuredPayload(ctx, cfg.APIKey, baseURL, timeout, pricing.ModelID, payload)
		if retryErr != nil {
			return nil, retryErr
		}
		decoded = retryDecoded
		accumUsage.PromptTokens += max(0, decoded.Usage.PromptTokens)
		accumUsage.CompletionTokens += max(0, decoded.Usage.CompletionTokens)
		accumUsage.CachedTokens += max(0, decoded.Usage.PromptTokensDetails.CachedTokens)
		accumUsage.CostUSD += max(0, decoded.Usage.Cost)
		rawContent = extractStructuredContent(decoded)
		audit, err = parseAuditResult(rawContent)
		if err != nil {
			retryFinish := ""
			if len(decoded.Choices) > 0 {
				retryFinish = decoded.Choices[0].FinishReason
			}
			slog.Warn("ai audit parse failed after retry",
				"model", cmp.Or(strings.TrimSpace(decoded.Model), pricing.ModelID),
				"finish_reason", retryFinish,
				"len", len(rawContent),
				"snippet", trimToRunes(rawContent, 240),
				"err", err,
			)
			return nil, err
		}
	}

	return &CompletionResult{
		ModelUsed: cmp.Or(strings.TrimSpace(decoded.Model), pricing.ModelID),
		Audit:     audit,
		Usage:     accumUsage,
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
		assembled    strings.Builder
		finishReason string
		out          openAIChatResponse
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
			if chunk.Choices[0].FinishReason != "" {
				finishReason = chunk.Choices[0].FinishReason
			}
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
	out.Choices[0].FinishReason = finishReason
	out.Choices[0].Message.Content = assembled.String()
	return out, nil
}

func parseAuditResult(raw string) (models.CVAuditResult, error) {
	trimmed := extractJSONObject(raw)
	if trimmed == "" {
		return models.CVAuditResult{}, ErrInvalidStructuredOutput
	}

	var wire struct {
		OverallScore    json.RawMessage            `json:"overall_score"`
		SemanticChecks  map[string]json.RawMessage `json:"semantic_checks"`
		Summary         string                     `json:"summary"`
		Strengths       []json.RawMessage          `json:"strengths"`
		Gaps            []json.RawMessage          `json:"gaps"`
		MissingKeywords []json.RawMessage          `json:"missing_keywords"`
		BulletRewrites  []json.RawMessage          `json:"bullet_rewrites"`
	}
	if err := json.Unmarshal([]byte(trimmed), &wire); err != nil {
		return models.CVAuditResult{}, fmt.Errorf("%w: %v", ErrInvalidStructuredOutput, err)
	}
	if strings.TrimSpace(wire.Summary) == "" {
		return models.CVAuditResult{}, ErrInvalidStructuredOutput
	}

	score := parseFlexibleInt(wire.OverallScore, 0)
	parsed := models.CVAuditResult{
		OverallScore:    min(100, max(0, score)),
		SemanticChecks:  parseFlexibleBoolMap(wire.SemanticChecks),
		Summary:         strings.TrimSpace(wire.Summary),
		Strengths:       parseFlexibleStringSlice(wire.Strengths),
		Gaps:            parseFlexibleStringSlice(wire.Gaps),
		MissingKeywords: parseFlexibleStringSlice(wire.MissingKeywords),
		BulletRewrites:  parseFlexibleRewrites(wire.BulletRewrites),
	}
	return parsed, nil
}

func parseFlexibleBoolMap(raw map[string]json.RawMessage) map[string]bool {
	if len(raw) == 0 {
		return nil
	}
	out := make(map[string]bool, len(raw))
	for k, v := range raw {
		key := strings.TrimSpace(k)
		if key == "" {
			continue
		}
		var b bool
		if err := json.Unmarshal(v, &b); err == nil {
			out[key] = b
			continue
		}
		var s string
		if err := json.Unmarshal(v, &s); err == nil {
			switch strings.ToLower(strings.TrimSpace(s)) {
			case "true", "1", "yes", "pass":
				out[key] = true
			case "false", "0", "no", "fail":
				out[key] = false
			}
			continue
		}
		var n int
		if err := json.Unmarshal(v, &n); err == nil {
			if n == 1 {
				out[key] = true
			} else if n == 0 {
				out[key] = false
			}
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// extractJSONObject strips markdown code fences and surrounding prose around the outermost JSON object.
func extractJSONObject(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if strings.HasPrefix(trimmed, "```") {
		if firstNL := strings.IndexByte(trimmed, '\n'); firstNL >= 0 {
			trimmed = trimmed[firstNL+1:]
		}
		if lastFence := strings.LastIndex(trimmed, "```"); lastFence >= 0 {
			trimmed = trimmed[:lastFence]
		}
		trimmed = strings.TrimSpace(trimmed)
	}
	start := strings.IndexByte(trimmed, '{')
	end := strings.LastIndexByte(trimmed, '}')
	if start >= 0 && end > start {
		return strings.TrimSpace(trimmed[start : end+1])
	}
	return trimmed
}

func parseFlexibleInt(raw json.RawMessage, fallback int) int {
	if len(raw) == 0 {
		return fallback
	}
	var asInt int
	if err := json.Unmarshal(raw, &asInt); err == nil {
		return asInt
	}
	var asFloat float64
	if err := json.Unmarshal(raw, &asFloat); err == nil {
		return int(math.Round(asFloat))
	}
	var asStr string
	if err := json.Unmarshal(raw, &asStr); err == nil {
		s := strings.TrimSpace(asStr)
		if i, err := strconv.Atoi(s); err == nil {
			return i
		}
		if f, err := strconv.ParseFloat(s, 64); err == nil {
			return int(math.Round(f))
		}
	}
	return fallback
}

func parseFlexibleOptInt(raw json.RawMessage) *int {
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" {
		return nil
	}
	var asInt int
	if err := json.Unmarshal(raw, &asInt); err == nil {
		return &asInt
	}
	var asFloat float64
	if err := json.Unmarshal(raw, &asFloat); err == nil {
		v := int(math.Round(asFloat))
		return &v
	}
	var asStr string
	if err := json.Unmarshal(raw, &asStr); err == nil {
		t := strings.TrimSpace(asStr)
		if t == "" || strings.EqualFold(t, "null") {
			return nil
		}
		if i, err := strconv.Atoi(t); err == nil {
			return &i
		}
	}
	return nil
}

func parseFlexibleStringSlice(items []json.RawMessage) []string {
	out := make([]string, 0, len(items))
	for _, item := range items {
		var s string
		if err := json.Unmarshal(item, &s); err == nil {
			if t := strings.TrimSpace(s); t != "" {
				out = append(out, t)
			}
		}
	}
	return out
}

func parseFlexibleRewrites(items []json.RawMessage) []models.CVAuditRewrite {
	out := make([]models.CVAuditRewrite, 0, len(items))
	for _, item := range items {
		var rw struct {
			Section     string          `json:"section"`
			TargetType  string          `json:"target_type"`
			SourceID    string          `json:"source_id"`
			BulletIndex json.RawMessage `json:"bullet_index"`
			Original    string          `json:"original"`
			Suggested   string          `json:"suggested"`
			Reason      string          `json:"reason"`
		}
		if err := json.Unmarshal(item, &rw); err != nil {
			continue
		}
		if strings.TrimSpace(rw.Suggested) == "" {
			continue
		}
		out = append(out, models.CVAuditRewrite{
			Section:     rw.Section,
			TargetType:  rw.TargetType,
			SourceID:    rw.SourceID,
			BulletIndex: parseFlexibleOptInt(rw.BulletIndex),
			Original:    rw.Original,
			Suggested:   rw.Suggested,
			Reason:      rw.Reason,
		})
	}
	return out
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
					"semantic_checks",
					"summary",
					"strengths",
					"gaps",
					"missing_keywords",
					"bullet_rewrites",
				},
				"properties": map[string]any{
					"overall_score": map[string]any{"type": "integer"},
					"semantic_checks": map[string]any{
						"type":                 "object",
						"additionalProperties": false,
						"required": []string{
							"specific_summary",
							"outcome_or_craft_clear",
							"skills_evidenced_in_work",
							"concise_ats_phrasing",
							"role_fit_alignment",
						},
						"properties": map[string]any{
							"specific_summary":         map[string]any{"type": "boolean"},
							"outcome_or_craft_clear":   map[string]any{"type": "boolean"},
							"skills_evidenced_in_work": map[string]any{"type": "boolean"},
							"concise_ats_phrasing":     map[string]any{"type": "boolean"},
							"role_fit_alignment":       map[string]any{"type": "boolean"},
						},
					},
					"summary": map[string]any{"type": "string"},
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
							"required":             []string{"section", "target_type", "source_id", "bullet_index", "original", "suggested", "reason"},
							"properties": map[string]any{
								"section":      map[string]any{"type": "string"},
								"target_type":  map[string]any{"type": "string", "enum": []string{"headline", "summary", "experience", "project"}},
								"source_id":    map[string]any{"type": "string"},
								"bullet_index": map[string]any{"type": []string{"integer", "null"}},
								"original":     map[string]any{"type": "string"},
								"suggested":    map[string]any{"type": "string"},
								"reason":       map[string]any{"type": "string"},
							},
						},
					},
				},
			},
		},
	}
}
