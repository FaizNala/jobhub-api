package ai

import (
	"encoding/json"
	"strings"
	"testing"

	"go.laravel.com/db"

	"app/models"
)

func TestBuildHunterPlanPayloadIncludesOpenRouterFileParser(t *testing.T) {
	pricing := models.AIModelConfig{ModelID: "deepseek/deepseek-v3.2"}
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
	resp.Choices = append(resp.Choices, openAIToolChoice{})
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
	if plan.CVPatch == nil || plan.CVPatch.FullName != "Nala Kusuma" || len(plan.CVPatch.Experiences) != 1 || plan.CVPatch.Experiences[0].ID != "" {
		t.Fatalf("expected parsed CV patch without synthetic pre-merge ID, got %+v", plan.CVPatch)
	}
	if plan.SearchIntent == nil || plan.SearchIntent.WorkplaceType != models.WorkplaceRemote || plan.SearchIntent.Location != "Indonesia" {
		t.Fatalf("expected parsed search intent, got %+v", plan.SearchIntent)
	}

	var legacyResp openAIToolChatResponse
	legacyResp.Choices = append(legacyResp.Choices, openAIToolChoice{})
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
		`"remove_from_tracker"`,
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

func TestBuildHunterPlanMessagesExtractsPDFFor9RouterAndPreservesHistoryVacancyIDs(t *testing.T) {
	pdfBytes := buildMinimalTestPDF("BT /F1 12 Tf 72 720 Td (Faiz Nala Senior Product Manager Jakarta) Tj ET")
	attachment := &HunterAttachment{Name: "faiz-cv.pdf", Data: pdfBytes}
	history := []models.HunterMessage{
		{Role: models.HunterRoleAgent, Content: seededWelcomeContent},
		{Role: models.HunterRoleUser, Content: "Carikan lowongan product di Jakarta"},
		{
			Role:    models.HunterRoleAgent,
			Content: "Ada 1 lowongan relevan.",
			Jobs: db.NewJSON([]models.Vacancy{
				{ID: 77, Title: "Product Manager", Company: "KirimPay", WorkplaceType: models.WorkplaceHybrid},
			}),
		},
	}
	profile := &models.CandidateProfile{
		FullName:   "Faiz Nala",
		Location:   "Indonesia",
		HardSkills: db.NewJSON([]string{"Product Strategy", "SQL"}),
	}

	msgs := BuildHunterPlanMessagesForGateway("http://localhost:20128/v1", history, profile, "Baca PDF ini lalu cek lowongan #77", nil, attachment)
	rawBytes, _ := json.Marshal(msgs)
	raw := string(rawBytes)
	userContent, _ := msgs[len(msgs)-1]["content"].(string)

	if strings.Contains(raw, seededWelcomeContent) {
		t.Fatalf("expected seeded welcome boilerplate skipped from planner history, got %s", raw)
	}
	if !strings.Contains(raw, "[Shown vacancies: vac_77 (#77) Product Manager @ KirimPay (Hybrid)]") {
		t.Fatalf("expected shown vacancy metadata injected in history, got %s", raw)
	}
	if !strings.Contains(userContent, "SectionCounts: experiences=0") {
		t.Fatalf("expected section counts in <candidate_context>, got %s", userContent)
	}
	if !strings.Contains(userContent, `<attached_pdf filename="faiz-cv.pdf">`) || !strings.Contains(userContent, "Faiz Nala Senior Product Manager Jakarta") {
		t.Fatalf("expected extracted PDF text in prompt for non-OpenRouter gateway, got %s", userContent)
	}
	if strings.Contains(raw, "data:application/pdf;base64,") {
		t.Fatalf("did not expect base64 PDF fallback when text extracted cleanly, got %s", raw)
	}

	payload := buildHunterToolPayload("http://localhost:20128/v1", models.AIModelConfig{ModelID: "9r-combo"}, msgs, true, "auto", true)
	if maxTok, ok := payload["max_tokens"].(int); !ok || maxTok < 2400 {
		t.Fatalf("expected expanded max_tokens >= 2400, got %v", payload["max_tokens"])
	}
	reqPayload := buildHunterToolPayload("http://localhost:20128/v1", models.AIModelConfig{ModelID: "9r-combo"}, msgs, false, "required", true)
	if reqPayload["tool_choice"] != "required" {
		t.Fatalf("expected tool_choice=required when requested, got %v", reqPayload["tool_choice"])
	}
	if followups := BuildSuggestedFollowups(nil, false); len(followups) != 0 {
		t.Fatalf("expected empty followups on plain Q&A without vacancies or CV update, got %+v", followups)
	}
	if cvFollowups := BuildSuggestedFollowups(nil, true); len(cvFollowups) == 0 {
		t.Fatal("expected CV followups when cvUpdated=true")
	}
}

func TestHunterContextIncludesFullCVTrackedJobsAndNarrationDetection(t *testing.T) {
	contact := db.NewJSON(models.ContactInfo{
		Email: "faiz@example.com",
	})
	phone := "+6285791363750"
	linkedin := "linkedin.com/in/faiz"
	expLoc := "Jakarta"
	eduField := "Civil Engineering"
	eduGPA := "3.82"
	contact.V.Phone = &phone
	contact.V.LinkedIn = &linkedin

	profile := &models.CandidateProfile{
		FullName: "Faiz Nala",
		Headline: "Senior Project Lead",
		Summary:  "Experienced hyperscale data centre and fintech project leader.",
		Location: "Jakarta",
		Contact:  &contact,
		HardSkills: db.NewJSON([]string{
			"Project Management",
			"Python",
		}),
		Experiences: db.NewJSON([]models.WorkExperience{
			{
				Company:    "Global Real Estate Group",
				Role:       "Senior Project Lead",
				Period:     "2021-Present",
				Location:   &expLoc,
				Highlights: []string{"Led 40MW hyperscale delivery across 6 squads"},
			},
		}),
		Projects: db.NewJSON([]models.ProjectItem{
			{
				Name:       "FinOps Dashboard",
				Role:       "Lead Engineer",
				Period:     "2023",
				TechStack:  []string{"Go", "React"},
				Highlights: []string{"Reduced cloud spend by 22%"},
			},
		}),
		Education: db.NewJSON([]models.EducationItem{
			{School: "ITB", Degree: "B.Eng", Field: &eduField, Year: "2020", GPA: &eduGPA},
		}),
		Certifications: db.NewJSON([]models.CertificationItem{
			{Name: "PMP", Issuer: "PMI", IssueDate: "2023"},
		}),
	}

	vac := &models.Vacancy{
		ID:            99,
		Title:         "Technical Project Manager",
		Company:       "CloudCore",
		Location:      "Jakarta",
		WorkplaceType: models.WorkplaceHybrid,
		Requirements:  db.NewJSON([]string{"Project Management", "Python", "Kubernetes"}),
	}
	scoreVal := 75
	atsMatch := &ATSBaseline{
		Score:           75,
		MatchedKeywords: []string{"Project Management", "Python"},
		MissingKeywords: []string{"Kubernetes"},
	}
	focus := &HunterFocusContext{
		PipelineItem: &models.PipelineItem{
			ID:        14,
			VacancyID: 99,
			Stage:     models.StageShortlisted,
			ATSScore:  &scoreVal,
			Vacancy:   vac,
		},
		ATSMatch: atsMatch,
		TrackedJobs: []models.PipelineItem{
			{ID: 14, VacancyID: 99, Stage: models.StageShortlisted, ATSScore: &scoreVal, Vacancy: vac},
		},
	}

	msgs := BuildHunterPlanMessagesForGateway("http://localhost:20128/v1", nil, profile, "Update ke bahasa Inggris dan cek kecocokan role ini", focus, nil)
	userContent, _ := msgs[len(msgs)-1]["content"].(string)

	for _, expected := range []string{
		"Led 40MW hyperscale delivery across 6 squads",
		"FinOps Dashboard",
		"ITB",
		"PMP (PMI",
		"linkedin=linkedin.com/in/faiz",
		"ats_score: 75",
		"missing_keywords: Kubernetes",
		"<tracked_jobs>",
		"pipeline_item_id=14",
	} {
		if !strings.Contains(userContent, expected) {
			t.Fatalf("expected %q inside context prompt, got:\n%s", expected, userContent)
		}
	}

	tools := buildHunterToolDefinitions()
	var getCVProps map[string]any
	for _, tool := range tools {
		fn, _ := tool["function"].(map[string]any)
		if fn["name"] == "get_cv_profile" {
			params, _ := fn["parameters"].(map[string]any)
			getCVProps, _ = params["properties"].(map[string]any)
		}
	}
	if len(getCVProps) == 0 {
		t.Fatal("expected non-empty properties schema on get_cv_profile")
	}

	if !NeedsToolExecutionRecovery("Baik, saya akan memperbarui CV Anda. Mari saya ambil profil lengkapmu terlebih dahulu.", false) {
		t.Fatal("expected narration promise to be detected")
	}
	if !NeedsToolExecutionRecovery("File diterima.", true) {
		t.Fatal("expected short attachment acknowledgment without tool calls to trigger recovery")
	}
	if NeedsToolExecutionRecovery("# Ringkasan CV\n| Aspek | Status |\n|---|---|\n| Headline | Baik |", false) {
		t.Fatal("did not expect full markdown table response to trigger narration detection")
	}
	if NeedsToolExecutionRecovery("Mau saya buatkan versi lengkap CV bahasa Inggris sekarang?", false) {
		t.Fatal("did not expect clarifying question to trigger recovery")
	}

	ctxJSON := db.NewJSON(models.HunterMessageContext{
		AttachmentName: "cv-2026.pdf",
		Focus:          &models.HunterSessionFocus{Kind: "pipeline", PipelineItemID: 14, VacancyID: 99, Label: "Technical Project Manager @ CloudCore"},
	})
	metaHistory := []models.HunterMessage{{
		Role:        models.HunterRoleUser,
		Content:     "Cek kecocokanku",
		ContextMeta: &ctxJSON,
	}}
	metaMsgs := BuildHunterPlanMessagesForGateway("http://localhost:20128/v1", metaHistory, profile, "Buatkan draft email", focus, nil)
	metaBytes, _ := json.Marshal(metaMsgs)
	if !strings.Contains(string(metaBytes), "cv-2026.pdf") || !strings.Contains(string(metaBytes), "pipeline_item_id=14") {
		t.Fatalf("expected ContextMeta serialized into LLM history, got %s", string(metaBytes))
	}

	sse := "data: {\"choices\":[{\"delta\":{\"content\":\"Mari saya ambil profil lengkapmu dulu.\"},\"finish_reason\":null}]}\n\n" +
		"data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"c1\",\"type\":\"function\",\"function\":{\"name\":\"update_cv_profile\",\"arguments\":\"{\\\"headline\\\":\\\"Lead\\\"}\"}}]},\"finish_reason\":\"tool_calls\"}]}\n\n" +
		"data: [DONE]\n\n"
	var streamed strings.Builder
	turn, err := consumeHunterSSEStream(strings.NewReader(sse), "test-model", true, func(delta string) error {
		streamed.WriteString(delta)
		return nil
	})
	if err != nil {
		t.Fatalf("consumeHunterSSEStream error: %v", err)
	}
	if streamed.Len() != 0 {
		t.Fatalf("expected short preamble suppressed when tool call followed, got %q", streamed.String())
	}
	if len(turn.ToolCalls) != 1 || turn.ToolCalls[0].Name != "update_cv_profile" {
		t.Fatalf("expected tool call extracted after buffered preamble, got %+v", turn.ToolCalls)
	}
}
