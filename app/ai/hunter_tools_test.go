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

func TestBuildHunterPlanMessagesIncludesFocusAndEcosystemTools(t *testing.T) {
	defsBytes, _ := json.Marshal(buildHunterToolDefinitions())
	defs := string(defsBytes)
	for _, toolName := range []string{
		`"get_cv_profile"`,
		`"list_tracked_jobs"`,
		`"get_vacancy_detail"`,
		`"score_ats_match"`,
		`"add_to_tracker"`,
		`"update_tracker_item"`,
	} {
		if !strings.Contains(defs, toolName) {
			t.Fatalf("expected tool definition %s in %s", toolName, defs)
		}
	}

	focus := &HunterFocusContext{
		PipelineItem: &models.PipelineItem{
			ID:        42,
			VacancyID: 99,
			Stage:     models.StageInterviewing,
			Vacancy: &models.Vacancy{
				ID:            99,
				Title:         "Staff Go Engineer",
				Company:       "Xendit",
				Location:      "Jakarta",
				WorkplaceType: models.WorkplaceHybrid,
			},
		},
	}
	msgs := BuildHunterPlanMessages(nil, nil, "Draft follow-up email", focus, nil)
	rawBytes, _ := json.Marshal(msgs)
	raw := string(rawBytes)
	if !strings.Contains(raw, "pipeline_item_id: 42") || !strings.Contains(raw, "Xendit") {
		t.Fatalf("expected focused pipeline context in planner messages, got %s", raw)
	}
}

func TestParseHunterTrackerAndPreferencesArgs(t *testing.T) {
	updateArgs, err := ParseHunterTrackerUpdateArgs("```json\n{\"pipeline_item_id\": 12, \"stage\": \"INTERVIEWING\", \"note\": \"Thu 10:00\", \"email_draft\": {\"to\": \"hr@xendit.co\", \"subject\": \"Follow-up\", \"body\": \"Hello team\"}}\n```")
	if err != nil {
		t.Fatalf("ParseHunterTrackerUpdateArgs() error = %v", err)
	}
	if updateArgs.PipelineItemID != 12 || updateArgs.Stage != models.StageInterviewing || updateArgs.EmailDraft == nil || updateArgs.EmailDraft.To != "hr@xendit.co" {
		t.Fatalf("unexpected parsed update args: %+v", updateArgs)
	}

	patch, err := ParseHunterCVPatchArgs(`{"preferences":{"target_roles":["Backend Engineer"],"work_models":["Remote"],"min_compensation":"Rp 25jt"}}`)
	if err != nil || patch.Preferences == nil || patch.Preferences.MinCompensation != "Rp 25jt" {
		t.Fatalf("expected preferences parsed in CV patch, got %+v (err=%v)", patch, err)
	}
}

func TestShapeHunterMessagesWithActionsSearchExecutedFlag(t *testing.T) {
	noSearchMsgs, _ := ShapeHunterMessagesWithActions(
		nil,
		nil,
		"update tracker",
		nil,
		"",
		[]string{"Tracker Updated: Engineer @ Acme -> applied"},
		false,
		4096,
	)
	if len(noSearchMsgs) == 0 {
		t.Fatal("expected shaped messages when searchExecuted=false")
	}
	noSearchUser := noSearchMsgs[len(noSearchMsgs)-1]["content"]
	if strings.Contains(noSearchUser, "<matched_vacancies>") {
		t.Fatalf("expected <matched_vacancies> to be omitted when searchExecuted=false, got %q", noSearchUser)
	}

	searchMsgs, _ := ShapeHunterMessagesWithActions(
		nil,
		nil,
		"find backend jobs",
		nil,
		"",
		nil,
		true,
		4096,
	)
	searchUser := searchMsgs[len(searchMsgs)-1]["content"]
	if !strings.Contains(searchUser, "<matched_vacancies>") {
		t.Fatalf("expected <matched_vacancies> when searchExecuted=true, got %q", searchUser)
	}
}
