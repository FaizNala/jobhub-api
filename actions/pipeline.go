package actions

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/app/ats"
	"app/models"
)

var ErrPipelineSnapshotLocked = errors.New("cannot change CV on an applied pipeline item with a frozen snapshot")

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
	return UpsertPipelineItemWithCV(ctx, user, vacancyID, stage, notes, nil)
}

func UpsertPipelineItemWithCV(ctx context.Context, user *models.User, vacancyID int64, stage string, notes []string, cvDocumentID *int64) (*models.PipelineItem, bool, error) {
	vacancy, err := model.Find[models.Vacancy](ctx, vacancyID)
	if err != nil {
		return nil, false, err
	}

	resolvedDoc, err := resolvePipelineCV(ctx, user, cvDocumentID, nil)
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
		values := db.Values{
			"stage": normalizedStage,
			"notes": db.NewJSON(mergedNotes),
		}
		snapshotFrozen := existing.AppliedCVSnapshotID != nil && !models.IsPreApplyStage(normalizedStage)
		if !snapshotFrozen {
			if cvDocumentID != nil && *cvDocumentID > 0 {
				values["cv_document_id"] = *cvDocumentID
			} else if existing.CVDocumentID == nil && resolvedDoc != nil {
				values["cv_document_id"] = resolvedDoc.ID
			}
		}
		targetDoc := resolvedDoc
		if targetDoc == nil && existing.CVDocumentID != nil {
			if owned, oErr := FindOwnedCVDocument(ctx, user, *existing.CVDocumentID); oErr == nil {
				targetDoc = &owned
			}
		}

		if models.IsPreApplyStage(normalizedStage) {
			score := scoreVacancyWithCVOrProfile(ctx, user, targetDoc, &vacancy)
			values["ats_score"] = score
			if existing.AppliedCVSnapshotID != nil {
				values["applied_cv_snapshot_id"] = nil
				values["applied_ats_score"] = nil
			}
		} else if existing.AppliedCVSnapshotID == nil {
			applySnapshotFreeze(ctx, user, targetDoc, &vacancy, existing.AppliedDate, values)
		}

		if updErr := model.Update(ctx, &existing, values); updErr != nil {
			return nil, false, fmt.Errorf("update pipeline item: %w", updErr)
		}
		existing.Vacancy = &vacancy
		return &existing, false, nil
	}

	item := models.PipelineItem{
		UserID:    user.ID,
		VacancyID: vacancy.ID,
		Stage:     normalizedStage,
		Notes:     db.NewJSON(cleanNotes),
	}
	if resolvedDoc != nil {
		docID := resolvedDoc.ID
		item.CVDocumentID = &docID
	}

	if models.IsPreApplyStage(normalizedStage) {
		score := scoreVacancyWithCVOrProfile(ctx, user, resolvedDoc, &vacancy)
		item.ATSScore = &score
	} else {
		formatted := date.Now(ctx).Format("Jan 2, 2006")
		item.AppliedDate = &formatted
		score := scoreVacancyWithCVOrProfile(ctx, user, resolvedDoc, &vacancy)
		item.ATSScore = &score
		item.AppliedATSScore = &score
		if resolvedDoc != nil {
			if snap, sErr := CreateOrReuseCVSnapshot(ctx, user, resolvedDoc); sErr == nil && snap != nil {
				snapID := snap.ID
				item.AppliedCVSnapshotID = &snapID
			}
		}
	}

	if createErr := model.Create(ctx, &item); createErr != nil {
		return nil, false, fmt.Errorf("create pipeline item: %w", createErr)
	}

	item.Vacancy = &vacancy
	return &item, true, nil
}

type PipelineItemPatch struct {
	Stage             string
	CVDocumentID      *int64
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
	user := &models.User{ID: item.UserID}
	if u, uErr := model.Find[models.User](ctx, item.UserID); uErr == nil {
		user = &u
	}

	values := db.Values{}
	nextStage := strings.TrimSpace(patch.Stage)
	if patch.CVDocumentID != nil && *patch.CVDocumentID > 0 {
		unapplying := nextStage != "" && models.IsPreApplyStage(nextStage)
		if item.AppliedCVSnapshotID != nil && !unapplying {
			return ErrPipelineSnapshotLocked
		}
		if _, err := FindOwnedCVDocument(ctx, user, *patch.CVDocumentID); err != nil {
			return err
		}
		values["cv_document_id"] = *patch.CVDocumentID
	}

	if nextStage != "" {
		if !IsValidPipelineStage(nextStage) {
			return fmt.Errorf("invalid pipeline stage %q", nextStage)
		}
		values["stage"] = nextStage

		vacancy, vErr := model.Find[models.Vacancy](ctx, item.VacancyID)
		var vacancyPtr *models.Vacancy
		if vErr == nil {
			vacancyPtr = &vacancy
		}

		if models.IsPreApplyStage(nextStage) {
			// Un-apply: release snapshot freeze and refresh live ATS score.
			if item.AppliedCVSnapshotID != nil || item.AppliedATSScore != nil {
				values["applied_cv_snapshot_id"] = nil
				values["applied_ats_score"] = nil
			}
			if vacancyPtr != nil {
				doc, _ := resolvePipelineCV(ctx, user, patch.CVDocumentID, item.CVDocumentID)
				values["ats_score"] = scoreVacancyWithCVOrProfile(ctx, user, doc, vacancyPtr)
			}
		} else if item.AppliedCVSnapshotID == nil && vacancyPtr != nil {
			doc, _ := resolvePipelineCV(ctx, user, patch.CVDocumentID, item.CVDocumentID)
			if doc != nil && item.CVDocumentID == nil && patch.CVDocumentID == nil {
				values["cv_document_id"] = doc.ID
			}
			applySnapshotFreeze(ctx, user, doc, vacancyPtr, item.AppliedDate, values)
		} else if item.AppliedDate == nil {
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

func TransitionPipelineStageWithCV(ctx context.Context, item *models.PipelineItem, stage string, cvDocumentID *int64) error {
	return UpdatePipelineItemFields(ctx, item, PipelineItemPatch{Stage: stage, CVDocumentID: cvDocumentID})
}

func AppendPipelineNote(ctx context.Context, item *models.PipelineItem, rawNote string) error {
	return UpdatePipelineItemFields(ctx, item, PipelineItemPatch{Note: rawNote})
}

// RefreshPipelineScores recomputes live baseline ATS scores only for pre-apply items with no frozen snapshot,
// and annotates each vacancy's MatchMeta using the same CV-matching scorer used in Explore and Daily Match Deck.
func RefreshPipelineScores(ctx context.Context, user *models.User, items []models.PipelineItem) {
	if len(items) == 0 || user == nil {
		return
	}
	profile, eligibleCVs, _, _, err := LoadUserMatchingCVs(ctx, user, 0)
	if err != nil {
		profile, err = GetOrBuildCandidateProfile(ctx, user)
		if err != nil {
			return
		}
	}
	primaryCandidate := profileToSnapshot(profile)
	cvCache := make(map[int64]ats.CandidateSnapshot)
	vacancies := make([]models.Vacancy, 0, len(items))
	vacancyIndices := make([]int, 0, len(items))

	for i := range items {
		if items[i].Vacancy == nil {
			continue
		}
		vacancies = append(vacancies, *items[i].Vacancy)
		vacancyIndices = append(vacancyIndices, i)
		if items[i].AppliedCVSnapshotID != nil || !models.IsPreApplyStage(items[i].Stage) {
			if items[i].AppliedATSScore != nil {
				frozen := *items[i].AppliedATSScore
				items[i].ATSScore = &frozen
			}
			continue
		}
		candidate := primaryCandidate
		if items[i].CVDocumentID != nil && *items[i].CVDocumentID > 0 {
			docID := *items[i].CVDocumentID
			if cached, ok := cvCache[docID]; ok {
				candidate = cached
			} else if doc, dErr := FindOwnedCVDocument(ctx, user, docID); dErr == nil {
				snap := cvDocumentToSnapshot(&doc, profile, nil)
				cvCache[docID] = snap
				candidate = snap
			}
		}
		score := ats.ScoreMatch(candidate, vacancyToSnapshot(items[i].Vacancy)).Score
		items[i].ATSScore = &score
	}

	if len(vacancies) > 0 {
		AnnotateVacanciesWithMatchMeta(vacancies, profile, eligibleCVs)
		for k, idx := range vacancyIndices {
			items[idx].Vacancy.MatchMeta = vacancies[k].MatchMeta
		}
	}
}

func applySnapshotFreeze(
	ctx context.Context,
	user *models.User,
	doc *models.CVDocument,
	vacancy *models.Vacancy,
	existingAppliedDate *string,
	values db.Values,
) {
	if existingAppliedDate == nil {
		values["applied_date"] = date.Now(ctx).Format("Jan 2, 2006")
	}
	score := scoreVacancyWithCVOrProfile(ctx, user, doc, vacancy)
	values["ats_score"] = score
	values["applied_ats_score"] = score
	if doc != nil {
		if snap, err := CreateOrReuseCVSnapshot(ctx, user, doc); err == nil && snap != nil {
			values["applied_cv_snapshot_id"] = snap.ID
		}
	}
}

func resolvePipelineCV(ctx context.Context, user *models.User, explicitID, existingID *int64) (*models.CVDocument, error) {
	if explicitID != nil && *explicitID > 0 {
		doc, err := FindOwnedCVDocument(ctx, user, *explicitID)
		if err != nil {
			return nil, err
		}
		return &doc, nil
	}
	if existingID != nil && *existingID > 0 {
		if doc, err := FindOwnedCVDocument(ctx, user, *existingID); err == nil {
			return &doc, nil
		}
	}
	return findPrimaryCVDocument(ctx, user.ID)
}

func scoreVacancyWithCVOrProfile(ctx context.Context, user *models.User, doc *models.CVDocument, vacancy *models.Vacancy) int {
	if doc != nil {
		var profileFallback *models.CandidateProfile
		if p, pErr := GetOrBuildCandidateProfile(ctx, user); pErr == nil {
			profileFallback = p
		}
		return ats.ScoreMatch(cvDocumentToSnapshot(doc, profileFallback, nil), vacancyToSnapshot(vacancy)).Score
	}
	return computeBaselineATS(ctx, user, vacancy)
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
