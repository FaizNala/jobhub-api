package ai

import (
	"encoding/json"
	"strings"
	"testing"

	"app/models"
)

func TestBuildHunterPlanPayloadIncludesOpenRouterFileParser(t *testing.T) {
	pricing := models.AIModelPricing{ModelID: "deepseek/deepseek-v3.2"}
	attachment := &HunterAttachment{Name: "nala-cv.pdf", Data: []byte("%PDF-1.4\nresume bytes")}

	payload := buildHunterPlanPayload("https://openrouter.ai/api/v1", pricing, "Update CV Studio and find jobs", nil, attachment)
	rawBytes, _ := json.Marshal(payload)
	raw := string(rawBytes)

	if !strings.Contains(raw, `"id":"file-parser"`) || !strings.Contains(raw, `"engine":"pdf-text"`) {
		t.Fatalf("expected openrouter file-parser pdf-text plugin, got %s", raw)
	}
	if !strings.Contains(raw, "data:application/pdf;base64,") || !strings.Contains(raw, "nala-cv.pdf") {
		t.Fatalf("expected base64 PDF attachment payload, got %s", raw)
	}
	if !strings.Contains(raw, `"update_cv_profile"`) || !strings.Contains(raw, `"search_vacancies"`) {
		t.Fatalf("expected hunter tool definitions in payload, got %s", raw)
	}
}

func TestDecodeHunterPlanResponseParsesParallelToolCallsAndFallbackJSON(t *testing.T) {
	var resp openAIToolChatResponse
	resp.Choices = append(resp.Choices, struct {
		Message struct {
			Content   string           `json:"content"`
			ToolCalls []openAIToolCall `json:"tool_calls"`
		} `json:"message"`
	}{})
	resp.Choices[0].Message.ToolCalls = []openAIToolCall{
		{
			ID:   "call_cv_1",
			Type: "function",
			Function: struct {
				Name      string `json:"name"`
				Arguments string `json:"arguments"`
			}{
				Name:      "update_cv_profile",
				Arguments: `{"mode":"merge","full_name":"Nala Kusuma","headline":"Backend Engineer","hard_skills":["Go","PostgreSQL"],"experiences":[{"company":"PayNow","role":"Go Engineer","period":"2023 - Present","highlights":["Cut p95 by 30%"]}]}`,
			},
		},
		{
			ID:   "call_search_1",
			Type: "function",
			Function: struct {
				Name      string `json:"name"`
				Arguments string `json:"arguments"`
			}{
				Name:      "search_vacancies",
				Arguments: `{"keywords":["go"],"workplace_type":"Remote","category":"tech","location":"Indonesia"}`,
			},
		},
	}

	plan, err := decodeHunterPlanResponse(resp, "deepseek/deepseek-v3.2")
	if err != nil {
		t.Fatalf("decodeHunterPlanResponse() error = %v", err)
	}
	if plan.CVPatch == nil || plan.CVPatch.FullName != "Nala Kusuma" || len(plan.CVPatch.Experiences) != 1 || plan.CVPatch.Experiences[0].ID != "ai-exp-1" {
		t.Fatalf("expected parsed CV patch with normalized ID, got %+v", plan.CVPatch)
	}
	if plan.SearchIntent == nil || plan.SearchIntent.WorkplaceType != models.WorkplaceRemote || plan.SearchIntent.Location != "Indonesia" {
		t.Fatalf("expected parsed search intent, got %+v", plan.SearchIntent)
	}

	var legacyResp openAIToolChatResponse
	legacyResp.Choices = append(legacyResp.Choices, struct {
		Message struct {
			Content   string           `json:"content"`
			ToolCalls []openAIToolCall `json:"tool_calls"`
		} `json:"message"`
	}{})
	legacyResp.Choices[0].Message.Content = `{"keywords":["Go"],"workplace_type":"Remote","category":"tech","location":""}`

	legacyPlan, err := decodeHunterPlanResponse(legacyResp, "openai/gpt-4o-mini")
	if err != nil {
		t.Fatalf("decodeHunterPlanResponse(legacy) error = %v", err)
	}
	if legacyPlan.SearchIntent == nil || len(legacyPlan.SearchIntent.Keywords) != 1 || legacyPlan.SearchIntent.WorkplaceType != models.WorkplaceRemote {
		t.Fatalf("expected fallback legacy intent JSON parsed, got %+v", legacyPlan.SearchIntent)
	}
}
