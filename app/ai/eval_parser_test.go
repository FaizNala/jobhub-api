package ai

import (
	"errors"
	"strings"
	"testing"

	"go.laravel.com/db"

	"app/models"
)

func TestAdversarialAuditParsingMatrix(t *testing.T) {
	cases := []struct {
		name      string
		raw       string
		wantErr   bool
		wantScore int
		wantCheck map[string]bool
		wantRW    int
	}{
		{
			name:      "prose_and_code_fence",
			raw:       "Sure! Here is the audit:\n```json\n{\"overall_score\": \"83.4\", \"summary\": \"Strong Go CV.\", \"semantic_checks\": {\"specific_summary\": \"yes\", \"outcome_or_craft_clear\": 1, \"skills_evidenced_in_work\": true, \"concise_ats_phrasing\": \"0\", \"role_fit_alignment\": \"fail\"}, \"bullet_rewrites\": [\"bad string\", {\"section\":\"Experience\",\"target_type\":\"experience\",\"source_id\":\"exp-1\",\"bullet_index\":\"0\",\"original\":\"Built API\",\"suggested\":\"Built Go API\",\"reason\":\"Clarity\"}]}\n```\nDone.",
			wantScore: 83,
			wantCheck: map[string]bool{
				"specific_summary":         true,
				"outcome_or_craft_clear":   true,
				"skills_evidenced_in_work": true,
				"concise_ats_phrasing":     false,
				"role_fit_alignment":       false,
			},
			wantRW: 1,
		},
		{
			name:      "clamp_over_100",
			raw:       `{"overall_score": 145, "summary": "Over-scored response."}`,
			wantScore: 100,
		},
		{
			name:    "empty_summary_rejected",
			raw:     `{"overall_score": 70, "summary": "   "}`,
			wantErr: true,
		},
		{
			name:    "garbage_rejected",
			raw:     "I cannot return JSON right now.",
			wantErr: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseAuditResult(tc.raw)
			if tc.wantErr {
				if !errors.Is(err, ErrInvalidStructuredOutput) {
					t.Fatalf("expected ErrInvalidStructuredOutput, got %v", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got.OverallScore != tc.wantScore {
				t.Fatalf("score mismatch: got %d want %d", got.OverallScore, tc.wantScore)
			}
			for k, wantV := range tc.wantCheck {
				if got.SemanticChecks[k] != wantV {
					t.Fatalf("semantic_checks[%s]: got %v want %v", k, got.SemanticChecks[k], wantV)
				}
			}
			if len(got.BulletRewrites) != tc.wantRW {
				t.Fatalf("rewrites count: got %d want %d", len(got.BulletRewrites), tc.wantRW)
			}
		})
	}
}

func TestStructuredResponseSSEAndToolCallsFallback(t *testing.T) {
	sse := strings.Join([]string{
		`data: {"model":"m-sse","choices":[{"delta":{"content":"{\"sum"}}]}`,
		`data: {"model":"m-sse","choices":[{"delta":{"content":"mary\":\"ok\"}"}}]}`,
		`data: {"model":"m-sse","choices":[{"delta":{"content":""},"finish_reason":"length"}],"usage":{"prompt_tokens":120,"completion_tokens":45}}`,
		`data: [DONE]`,
	}, "\n")

	decoded, err := decodeStructuredResponse([]byte(sse))
	if err != nil {
		t.Fatalf("decodeStructuredResponse SSE error: %v", err)
	}
	if decoded.Model != "m-sse" || decoded.Usage.PromptTokens != 120 || decoded.Choices[0].FinishReason != "length" {
		t.Fatalf("unexpected SSE metadata: %+v", decoded)
	}
	if extractStructuredContent(&decoded) != `{"summary":"ok"}` {
		t.Fatalf("unexpected assembled SSE content: %q", extractStructuredContent(&decoded))
	}

	toolCallResp := openAIChatResponse{}
	toolCallResp.Choices = make([]struct {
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
	}, 1)
	toolCallResp.Choices[0].Message.ToolCalls = []struct {
		Function struct {
			Name      string `json:"name"`
			Arguments string `json:"arguments"`
		} `json:"function"`
	}{{Function: struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	}{Name: "submit_audit", Arguments: `{"summary":"from tool"}`}}}
	if got := extractStructuredContent(&toolCallResp); got != `{"summary":"from tool"}` {
		t.Fatalf("expected tool_calls arguments fallback, got %q", got)
	}
}

func TestTrimCleanBoundaryAndTailorProjectionNoEllipsis(t *testing.T) {
	longText := "Designed distributed Go payment pipelines with strict idempotency guarantees. Scaled PostgreSQL storage across multi-region clusters while maintaining clean operational runbooks and clear ownership for production services."
	trimmed := trimCleanBoundary(longText, 90)
	if strings.HasSuffix(trimmed, "...") || strings.HasSuffix(trimmed, "\u2026") {
		t.Fatalf("trimCleanBoundary must not append ellipsis, got %q", trimmed)
	}
	if len([]rune(trimmed)) > 90 {
		t.Fatalf("trimCleanBoundary exceeded maxRunes: %d", len([]rune(trimmed)))
	}

	src := &models.CVDocument{
		Headline:   "Go Engineer",
		Summary:    "Builds backend services.",
		HardSkills: db.NewJSON([]string{"Go", "PostgreSQL"}),
		Experiences: db.NewJSON([]models.WorkExperience{
			{ID: "exp-1", Company: "CorePay", Role: "Backend Engineer", Highlights: []string{"Built Go APIs."}},
		}),
	}
	projected, report := ApplyTailorProjection(src, TailorProjection{
		Headline:              strings.Repeat("Senior Go Backend Engineer ", 12),
		Summary:               longText,
		PrioritizedHardSkills: []string{"Go", "Kubernetes", "PostgreSQL"},
		ExperienceRewrites: []TailorExperienceRewrite{
			{SourceID: "exp-1", Highlights: []string{strings.Repeat("Engineered resilient Go API services ", 12)}},
			{SourceID: "exp-unknown", Highlights: []string{"Invented role"}},
		},
	})

	if strings.Contains(projected.Headline, "...") || strings.Contains(projected.Experiences.V[0].Highlights[0], "...") {
		t.Fatalf("tailor projection saved ellipsis truncation: headline=%q bullet=%q", projected.Headline, projected.Experiences.V[0].Highlights[0])
	}
	if len(report.SuggestedSkillsToConfirm) != 1 || report.SuggestedSkillsToConfirm[0] != "Kubernetes" {
		t.Fatalf("expected unowned Kubernetes routed to SuggestedSkillsToConfirm, got %v", report.SuggestedSkillsToConfirm)
	}
	if len(report.DroppedUnknownIDs) != 1 || report.DroppedUnknownIDs[0] != "exp-unknown" {
		t.Fatalf("expected exp-unknown dropped, got %v", report.DroppedUnknownIDs)
	}
}
