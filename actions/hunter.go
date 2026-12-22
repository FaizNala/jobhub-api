package actions

import (
	"cmp"
	"context"
	"fmt"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/app/ai"
	"app/app/ats"
	"app/models"
)

func defaultWelcomePrompts() []string {
	return []string{
		"Find Remote Senior Engineer roles",
		"Search Hybrid UX/UI Design openings",
		"Look for Tech & Product roles with strong compensation",
	}
}

func seedWelcomeMessage(ctx context.Context, sessionID int64) error {
	welcome := models.HunterMessage{
		SessionID:        sessionID,
		Role:             models.HunterRoleAgent,
		Content:          "Specify your target role, workplace preference, or skills to scout active openings tailored to your background.",
		Steps:            db.NewJSON([]models.HunterStatusStep{}),
		Jobs:             db.NewJSON([]models.Vacancy{}),
		SuggestedPrompts: db.NewJSON(defaultWelcomePrompts()),
	}
	return model.Create(ctx, &welcome)
}

func FindOwnedHunterSession(ctx context.Context, userID, sessionID int64) (models.HunterSession, error) {
	return model.Query[models.HunterSession]().
		WhereEq("id", sessionID).
		WhereEq("user_id", userID).
		First(ctx)
}

func ListHunterSessions(ctx context.Context, user *models.User) ([]models.HunterSession, error) {
	return model.Query[models.HunterSession]().
		WhereEq("user_id", user.ID).
		OrderByDesc("updated_at").
		OrderByDesc("id").
		Limit(30).
		Get(ctx)
}

func CreateHunterSession(ctx context.Context, user *models.User, rawTitle string) (*models.HunterSession, error) {
	return CreateHunterSessionWithFocus(ctx, user, rawTitle, nil)
}

func CreateHunterSessionWithFocus(
	ctx context.Context,
	user *models.User,
	rawTitle string,
	rawFocus *models.HunterSessionFocus,
) (*models.HunterSession, error) {
	resolvedFocus := sanitizeAndResolveSessionFocus(ctx, user.ID, rawFocus)
	fallbackTitle := "New Hunt"
	if resolvedFocus != nil && strings.TrimSpace(resolvedFocus.Label) != "" {
		fallbackTitle = resolvedFocus.Label
	}
	title := cmp.Or(strings.TrimSpace(rawTitle), fallbackTitle)
	if len([]rune(title)) > 80 {
		title = string([]rune(title)[:80])
	}

	snippet := "Session started."
	session := models.HunterSession{
		UserID:         user.ID,
		Title:          title,
		LastSnippet:    &snippet,
		JobsFoundCount: 0,
	}
	if resolvedFocus != nil {
		focusJSON := db.NewJSON(*resolvedFocus)
		session.FocusContext = &focusJSON
	}

	if err := db.Transaction(ctx, func(tx context.Context) error {
		if err := model.Create(tx, &session); err != nil {
			return err
		}
		return seedWelcomeMessage(tx, session.ID)
	}); err != nil {
		return nil, fmt.Errorf("create hunter session: %w", err)
	}

	return &session, nil
}

func UpdateHunterSessionFocus(
	ctx context.Context,
	user *models.User,
	sessionID int64,
	rawFocus *models.HunterSessionFocus,
) (*models.HunterSession, error) {
	session, err := FindOwnedHunterSession(ctx, user.ID, sessionID)
	if err != nil {
		return nil, err
	}

	resolved := sanitizeAndResolveSessionFocus(ctx, user.ID, rawFocus)
	updates := db.Values{"focus_context": nil}
	if resolved != nil {
		focusJSON := db.NewJSON(*resolved)
		updates["focus_context"] = focusJSON
	}

	if err := model.Update(ctx, &session, updates); err != nil {
		return nil, err
	}
	if resolved != nil {
		focusJSON := db.NewJSON(*resolved)
		session.FocusContext = &focusJSON
	} else {
		session.FocusContext = nil
	}
	return &session, nil
}

func sanitizeAndResolveSessionFocus(
	ctx context.Context,
	userID int64,
	raw *models.HunterSessionFocus,
) *models.HunterSessionFocus {
	if raw == nil {
		return nil
	}
	kind := strings.ToLower(strings.TrimSpace(raw.Kind))
	label := strings.TrimSpace(raw.Label)

	var (
		cvID    int64
		cvLabel string
	)
	if raw.CVDocumentID > 0 {
		if doc, err := model.Query[models.CVDocument]().
			WhereEq("id", raw.CVDocumentID).
			WhereEq("user_id", userID).
			WhereNull("archived_at").
			First(ctx); err == nil {
			cvID = doc.ID
			cvLabel = trimPipelineRunes(cmp.Or(doc.Title, doc.TargetRole, "CV"), 120)
		}
	}

	if raw.PipelineItemID > 0 {
		item, err := model.Query[models.PipelineItem]().
			WhereEq("id", raw.PipelineItemID).
			WhereEq("user_id", userID).
			With("vacancy").
			First(ctx)
		if err == nil {
			if item.Vacancy == nil && item.VacancyID > 0 {
				if vac, vacErr := model.Query[models.Vacancy]().WhereEq("id", item.VacancyID).First(ctx); vacErr == nil {
					item.Vacancy = &vac
				}
			}
			if item.Vacancy != nil {
				label = item.Vacancy.Title + " @ " + item.Vacancy.Company
			} else if label == "" {
				label = fmt.Sprintf("Tracked Role #%d", item.ID)
			}
			outKind := "pipeline"
			if cvID > 0 {
				outKind = "dual"
			}
			return &models.HunterSessionFocus{
				Kind:           outKind,
				PipelineItemID: item.ID,
				VacancyID:      item.VacancyID,
				Label:          trimPipelineRunes(label, 120),
				CVDocumentID:   cvID,
				CVLabel:        cvLabel,
			}
		}
	}

	if raw.VacancyID > 0 {
		v, err := model.Query[models.Vacancy]().WhereEq("id", raw.VacancyID).First(ctx)
		if err == nil {
			outKind := "vacancy"
			if cvID > 0 {
				outKind = "dual"
			} else if kind == "cv" {
				outKind = "cv"
				if label == "" {
					label = fmt.Sprintf("CV Audit: %s @ %s", v.Title, v.Company)
				}
			}
			if outKind != "cv" || label == "" {
				label = v.Title + " @ " + v.Company
			}
			return &models.HunterSessionFocus{
				Kind:         outKind,
				VacancyID:    v.ID,
				Label:        trimPipelineRunes(label, 120),
				CVDocumentID: cvID,
				CVLabel:      cvLabel,
			}
		}
	}

	if cvID > 0 {
		return &models.HunterSessionFocus{
			Kind:         "cv",
			Label:        cvLabel,
			CVDocumentID: cvID,
			CVLabel:      cvLabel,
		}
	}
	if kind == "cv" {
		return &models.HunterSessionFocus{
			Kind:  "cv",
			Label: cmp.Or(trimPipelineRunes(label, 120), "CV Studio Profile"),
		}
	}
	return nil
}

func DeleteHunterSession(ctx context.Context, user *models.User, sessionID int64) error {
	session, err := FindOwnedHunterSession(ctx, user.ID, sessionID)
	if err != nil {
		return err
	}
	return model.Delete(ctx, &session)
}

func ListHunterMessages(ctx context.Context, user *models.User, sessionID int64) ([]models.HunterMessage, error) {
	if _, err := FindOwnedHunterSession(ctx, user.ID, sessionID); err != nil {
		return nil, err
	}
	return model.Query[models.HunterMessage]().
		WhereEq("session_id", sessionID).
		OrderBy("id").
		Limit(100).
		Get(ctx)
}

func ClearHunterMessages(ctx context.Context, user *models.User, sessionID int64) error {
	session, err := FindOwnedHunterSession(ctx, user.ID, sessionID)
	if err != nil {
		return err
	}

	return db.Transaction(ctx, func(tx context.Context) error {
		if _, delErr := db.Table("hunter_messages").
			WhereEq("session_id", session.ID).
			Delete(tx); delErr != nil {
			return delErr
		}
		if err := seedWelcomeMessage(tx, session.ID); err != nil {
			return err
		}
		snippet := "Conversation reset."
		return model.Update(tx, &session, db.Values{
			"last_snippet":     snippet,
			"jobs_found_count": 0,
		})
	})
}

func buildFocusMetaFromResolved(focus *ai.HunterFocusContext) *models.HunterSessionFocus {
	if focus == nil {
		return nil
	}
	var (
		cvID    int64
		cvLabel string
	)
	if focus.CVDocument != nil && focus.CVDocument.ID > 0 {
		cvID = focus.CVDocument.ID
		cvLabel = trimPipelineRunes(cmp.Or(focus.CVDocument.Title, focus.CVDocument.TargetRole, "CV"), 120)
	}
	if focus.PipelineItem != nil {
		label := fmt.Sprintf("Tracked Role #%d", focus.PipelineItem.ID)
		if focus.PipelineItem.Vacancy != nil {
			label = focus.PipelineItem.Vacancy.Title + " @ " + focus.PipelineItem.Vacancy.Company
		}
		outKind := "pipeline"
		if cvID > 0 {
			outKind = "dual"
		}
		return &models.HunterSessionFocus{
			Kind:           outKind,
			PipelineItemID: focus.PipelineItem.ID,
			VacancyID:      focus.PipelineItem.VacancyID,
			Label:          trimPipelineRunes(label, 120),
			CVDocumentID:   cvID,
			CVLabel:        cvLabel,
		}
	}
	if focus.Vacancy != nil {
		outKind := "vacancy"
		if cvID > 0 {
			outKind = "dual"
		}
		return &models.HunterSessionFocus{
			Kind:         outKind,
			VacancyID:    focus.Vacancy.ID,
			Label:        trimPipelineRunes(focus.Vacancy.Title+" @ "+focus.Vacancy.Company, 120),
			CVDocumentID: cvID,
			CVLabel:      cvLabel,
		}
	}
	if cvID > 0 {
		return &models.HunterSessionFocus{
			Kind:         "cv",
			Label:        cvLabel,
			CVDocumentID: cvID,
			CVLabel:      cvLabel,
		}
	}
	return nil
}

func resolveHunterFocusContext(
	ctx context.Context,
	userID int64,
	profile *models.CandidateProfile,
	input HunterFocusInput,
	trackedJobs []models.PipelineItem,
	cvLibrary []models.CVDocument,
	activeCV *models.CVDocument,
) *ai.HunterFocusContext {
	focus := &ai.HunterFocusContext{
		TrackedJobs: trackedJobs,
		CVLibrary:   cvLibrary,
		CVDocument:  activeCV,
	}
	hasTarget := activeCV != nil

	atsCandidate := profileToSnapshot(profile)
	if activeCV != nil {
		atsCandidate = cvDocumentToSnapshot(activeCV, nil)
	}

	if input.PipelineItemID > 0 {
		item, err := model.Query[models.PipelineItem]().
			WhereEq("id", input.PipelineItemID).
			WhereEq("user_id", userID).
			With("vacancy").
			First(ctx)
		if err == nil {
			if item.Vacancy == nil && item.VacancyID > 0 {
				if vac, vacErr := model.Query[models.Vacancy]().WhereEq("id", item.VacancyID).First(ctx); vacErr == nil {
					item.Vacancy = &vac
				}
			}
			focus.PipelineItem = &item
			if item.Vacancy != nil {
				match := ats.ScoreMatch(atsCandidate, vacancyToSnapshot(item.Vacancy))
				focus.ATSMatch = &ai.ATSBaseline{
					Score:           match.Score,
					MatchedKeywords: match.MatchedKeywords,
					MissingKeywords: match.MissingKeywords,
				}
			}
			hasTarget = true
		}
	}
	if focus.PipelineItem == nil && input.VacancyID > 0 {
		v, err := model.Query[models.Vacancy]().
			WhereEq("id", input.VacancyID).
			First(ctx)
		if err == nil {
			focus.Vacancy = &v
			match := ats.ScoreMatch(atsCandidate, vacancyToSnapshot(&v))
			focus.ATSMatch = &ai.ATSBaseline{
				Score:           match.Score,
				MatchedKeywords: match.MatchedKeywords,
				MissingKeywords: match.MissingKeywords,
			}
			hasTarget = true
		}
	}
	if !hasTarget && len(trackedJobs) == 0 && len(cvLibrary) == 0 {
		return nil
	}
	return focus
}
