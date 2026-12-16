package actions

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/app/ats"
	"app/models"
)

var validPipelineStages = []string{
	models.StageScouted,
	models.StageShortlisted,
	models.StageApplied,
	models.StageInterviewing,
	models.StageOffered,
	models.StageRejected,
}

func IsValidPipelineStage(stage string) bool {
	return slices.Contains(validPipelineStages, stage)
}

func UpsertPipelineItem(ctx context.Context, user *models.User, vacancyID int64, stage string, notes []string) (*models.PipelineItem, bool, error) {
	vacancy, err := model.Find[models.Vacancy](ctx, vacancyID)
	if err != nil {
		return nil, false, err
	}

	normalizedStage := cmp.Or(strings.TrimSpace(stage), models.StageShortlisted)
	cleanNotes := normalizeNotes(notes)

	existing, err := model.Query[models.PipelineItem]().
		WhereEq("user_id", user.ID).
		WhereEq("vacancy_id", vacancy.ID).
		First(ctx)
	if err != nil && !db.IsNotFound(err) {
		return nil, false, fmt.Errorf("lookup pipeline item: %w", err)
	}

	if err == nil {
		mergedNotes := append(existing.Notes.V, cleanNotes...)
		atsScore := computeBaselineATS(ctx, user, &vacancy)
		values := db.Values{
			"stage":     normalizedStage,
			"notes":     db.NewJSON(mergedNotes),
			"ats_score": atsScore,
		}
		if normalizedStage == models.StageApplied && existing.AppliedDate == nil {
			applied := date.Now(ctx).Format("Jan 2, 2006")
			values["applied_date"] = applied
		}
		if updErr := model.Update(ctx, &existing, values); updErr != nil {
			return nil, false, fmt.Errorf("update pipeline item: %w", updErr)
		}
		existing.ATSScore = &atsScore
		existing.Vacancy = &vacancy
		return &existing, false, nil
	}

	var appliedDate *string
	if normalizedStage == models.StageApplied {
		formatted := date.Now(ctx).Format("Jan 2, 2006")
		appliedDate = &formatted
	}

	atsScore := computeBaselineATS(ctx, user, &vacancy)

	item := models.PipelineItem{
		UserID:      user.ID,
		VacancyID:   vacancy.ID,
		Stage:       normalizedStage,
		AppliedDate: appliedDate,
		Notes:       db.NewJSON(cleanNotes),
		ATSScore:    &atsScore,
	}
	if createErr := model.Create(ctx, &item); createErr != nil {
		return nil, false, fmt.Errorf("create pipeline item: %w", createErr)
	}

	item.Vacancy = &vacancy
	return &item, true, nil
}

type PipelineItemPatch struct {
	Stage             string
	NextInterviewDate *string
	Note              string
	EmailDraft        *models.PipelineEmailDraft
}

func NormalizeEmailDraft(raw *models.PipelineEmailDraft) *models.PipelineEmailDraft {
	if raw == nil {
		return nil
	}
	normalized := models.PipelineEmailDraft{
		To:      trimPipelineRunes(raw.To, 254),
		Subject: trimPipelineRunes(raw.Subject, 200),
		Body:    trimPipelineRunes(raw.Body, 4000),
	}
	if normalized.To == "" && normalized.Subject == "" && normalized.Body == "" {
		return nil
	}
	return &normalized
}

func UpdatePipelineDraft(ctx context.Context, item *models.PipelineItem, draft models.PipelineEmailDraft) error {
	return UpdatePipelineItemFields(ctx, item, PipelineItemPatch{EmailDraft: &draft})
}

func UpdatePipelineItemFields(ctx context.Context, item *models.PipelineItem, patch PipelineItemPatch) error {
	values := db.Values{}

	nextStage := strings.TrimSpace(patch.Stage)
	if nextStage != "" {
		if !IsValidPipelineStage(nextStage) {
			return fmt.Errorf("invalid pipeline stage %q", nextStage)
		}
		values["stage"] = nextStage
		if nextStage == models.StageApplied && item.AppliedDate == nil {
			values["applied_date"] = date.Now(ctx).Format("Jan 2, 2006")
		}
	}

	if patch.NextInterviewDate != nil {
		trimmedDate := trimPipelineRunes(*patch.NextInterviewDate, 120)
		if trimmedDate == "" {
			values["next_interview_date"] = nil
		} else {
			values["next_interview_date"] = trimmedDate
		}
	}

	if trimmedNote := trimPipelineRunes(patch.Note, 500); trimmedNote != "" {
		values["notes"] = db.NewJSON(append(slices.Clone(item.Notes.V), trimmedNote))
	}

	if patch.EmailDraft != nil {
		normalized := NormalizeEmailDraft(patch.EmailDraft)
		if normalized == nil {
			values["email_draft"] = nil
		} else {
			values["email_draft"] = db.NewJSON(*normalized)
		}
	}

	if len(values) > 0 {
		if err := model.Update(ctx, item, values); err != nil {
			return fmt.Errorf("update pipeline item: %w", err)
		}
	}

	return loadVacancyRelation(ctx, item)
}

func TransitionPipelineStage(ctx context.Context, item *models.PipelineItem, stage string) error {
	return UpdatePipelineItemFields(ctx, item, PipelineItemPatch{Stage: stage})
}

func AppendPipelineNote(ctx context.Context, item *models.PipelineItem, rawNote string) error {
	return UpdatePipelineItemFields(ctx, item, PipelineItemPatch{Note: rawNote})
}

// RefreshPipelineScores recomputes live baseline ATS scores against the user's latest CV profile.
func RefreshPipelineScores(ctx context.Context, user *models.User, items []models.PipelineItem) {
	if len(items) == 0 || user == nil {
		return
	}
	profile, err := GetOrBuildCandidateProfile(ctx, user)
	if err != nil {
		return
	}
	candidate := profileToSnapshot(profile)
	for i := range items {
		if items[i].Vacancy == nil {
			continue
		}
		score := ats.ScoreMatch(candidate, vacancyToSnapshot(items[i].Vacancy)).Score
		items[i].ATSScore = &score
	}
}

func loadVacancyRelation(ctx context.Context, item *models.PipelineItem) error {
	vacancy, err := model.Find[models.Vacancy](ctx, item.VacancyID)
	if err == nil {
		item.Vacancy = &vacancy
	}
	return nil
}

func computeBaselineATS(ctx context.Context, user *models.User, vacancy *models.Vacancy) int {
	profile, err := GetOrBuildCandidateProfile(ctx, user)
	if err != nil {
		return 75
	}
	res := ats.ScoreMatch(profileToSnapshot(profile), vacancyToSnapshot(vacancy))
	return res.Score
}

func normalizeNotes(notes []string) []string {
	out := make([]string, 0, len(notes))
	for _, n := range notes {
		if trimmed := strings.TrimSpace(n); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func trimPipelineRunes(s string, maxRunes int) string {
	trimmed := strings.TrimSpace(s)
	if maxRunes <= 0 || trimmed == "" {
		return ""
	}
	runes := []rune(trimmed)
	if len(runes) <= maxRunes {
		return trimmed
	}
	return strings.TrimSpace(string(runes[:maxRunes]))
}
