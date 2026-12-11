package ai

import (
	"fmt"
	"strings"
	"testing"

	"go.laravel.com/db"

	"app/models"
)

func TestShapeHunterMessagesRespectsBudgetAndSanitizesRoles(t *testing.T) {
	longText := strings.Repeat("Distributed Go systems. ", 40)
	history := make([]models.HunterMessage, 0, 10)
	for i := range 10 {
		role := models.HunterRoleUser
		if i%2 == 1 {
			role = models.HunterRoleAgent
		}
		history = append(history, models.HunterMessage{
			Role:    role,
			Content: fmt.Sprintf("turn %d %s", i, longText),
		})
	}

	profile := &models.CandidateProfile{
		Headline:   "Senior Backend Engineer",
		HardSkills: db.NewJSON([]string{"Go", "PostgreSQL", "Docker"}),
	}
	vacancies := []models.Vacancy{
		{Title: "Staff Go Engineer", Company: "Acme", Location: "Remote", WorkplaceType: models.WorkplaceRemote, Salary: "$180k"},
	}

	msgs, totalChars := ShapeHunterMessages(history, profile, "Find remote Go roles", vacancies, 2500)
	if len(msgs) < 2 {
		t.Fatalf("expected system + user messages, got %d", len(msgs))
	}
	if msgs[0]["role"] != "system" || !strings.Contains(msgs[len(msgs)-1]["content"], "<matched_vacancies>") {
		t.Fatal("expected structured XML vacancy framing")
	}
	if totalChars > 9000 {
		t.Fatalf("expected hunter prompt bounded under budget, got %d", totalChars)
	}
}

func TestParseHunterIntentJSONNormalizesFieldsAndFence(t *testing.T) {
	raw := "```json\n{\"keywords\":[\"Go\",\"PostgreSQL\",\"  \"],\"workplace_type\":\"remote\",\"category\":\"TECH\",\"location\":\"Jakarta\"}\n```"
	intent := parseHunterIntentJSON(raw)

	if len(intent.Keywords) != 2 || intent.Keywords[0] != "Go" {
		t.Fatalf("unexpected keywords: %+v", intent.Keywords)
	}
	if intent.WorkplaceType != models.WorkplaceRemote {
		t.Fatalf("expected normalized Remote workplace, got %q", intent.WorkplaceType)
	}
	if intent.Category != "tech" || intent.Location != "Jakarta" {
		t.Fatalf("unexpected category/location: %+v", intent)
	}
}
