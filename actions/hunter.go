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
	"app/app/cveval"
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

func seedAuditWelcomeMessage(ctx context.Context, sessionID int64, audit *models.CVAudit) error {
	if audit == nil {
		return seedWelcomeMessage(ctx, sessionID)
	}
	res := audit.Result.V
	var b strings.Builder
	cvTitle := cmp.Or(derefOptStr(audit.CVTitle), "your CV")
	label := cvTitle
	if vt := derefOptStr(audit.VacancyTitle); vt != "" {
		vc := derefOptStr(audit.VacancyCompany)
		roleLabel := vt
		if vc != "" {
			roleLabel = fmt.Sprintf("%s @ %s", vt, vc)
		}
		if strings.HasPrefix(strings.ToLower(vt), strings.ToLower(cvTitle)) {
			label = roleLabel
		} else {
			label = fmt.Sprintf("%s for %s", cvTitle, roleLabel)
		}
	}
	fmt.Fprintf(&b, "I loaded your Deep CV Audit for **%s** (**%d/100**).", label, res.OverallScore)
	if s := strings.TrimSpace(res.Summary); s != "" {
		b.WriteString("\n\n" + s)
	}
	if len(res.Gaps) > 0 {
		b.WriteString("\n\nTop gaps to address:")
		for _, g := range res.Gaps {
			if len(res.Gaps) > 0 {
				b.WriteString("\n- " + strings.TrimSpace(g))
			}
		}
	}
	prompts := []string{}
	hasVerifiedRewrite := false
	for _, rw := range res.BulletRewrites {
		if rw.Verified == nil || *rw.Verified {
			hasVerifiedRewrite = true
			break
		}
	}
	if hasVerifiedRewrite {
		prompts = append(prompts, "Apply all suggested audit rewrites to this CV")
	}
	prompts = append(prompts, "Rewrite my weakest CV bullets based on this audit")
	if audit.VacancyID != nil && *audit.VacancyID > 0 {
		prompts = append(prompts, "Tailor my CV for this target role")
	} else if len(res.MissingKeywords) > 0 {
		prompts = append(prompts, "Ask me which missing keywords I actually have hands-on experience with")
	}

	welcome := models.HunterMessage{
		SessionID:        sessionID,
		Role:             models.HunterRoleAgent,
		Content:          b.String(),
		Steps:            db.NewJSON([]models.HunterStatusStep{}),
		Jobs:             db.NewJSON([]models.Vacancy{}),
		SuggestedPrompts: db.NewJSON(prompts),
	}
	return model.Create(ctx, &welcome)
}

func derefOptStr(ptr *string) string {
	if ptr == nil {
		return ""
	}
	return strings.TrimSpace(*ptr)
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

	var auditForWelcome *models.CVAudit
	if resolvedFocus != nil && resolvedFocus.AuditID > 0 {
		if a, aErr := model.Query[models.CVAudit]().
			WhereEq("id", resolvedFocus.AuditID).
			WhereEq("user_id", user.ID).
			First(ctx); aErr == nil {
			auditForWelcome = &a
		}
	}

	if err := db.Transaction(ctx, func(tx context.Context) error {
		if err := model.Create(tx, &session); err != nil {
			return err
		}
		if auditForWelcome != nil {
			return seedAuditWelcomeMessage(tx, session.ID, auditForWelcome)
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
		auditID int64
		vacID   = raw.VacancyID
	)
	if raw.AuditID > 0 {
		if audit, err := model.Query[models.CVAudit]().
			WhereEq("id", raw.AuditID).
			WhereEq("user_id", userID).
			First(ctx); err == nil {
			auditID = audit.ID
			if raw.CVDocumentID == 0 && audit.CVDocumentID != nil && *audit.CVDocumentID > 0 {
				raw.CVDocumentID = *audit.CVDocumentID
			}
			if vacID == 0 && audit.VacancyID != nil && *audit.VacancyID > 0 {
				vacID = *audit.VacancyID
			}
			if label == "" {
				cvSnap := derefOptStr(audit.CVTitle)
				vacSnap := derefOptStr(audit.VacancyTitle)
				if cvSnap != "" && vacSnap != "" {
					label = fmt.Sprintf("Audit: %s · %s", cvSnap, vacSnap)
				} else if vacSnap != "" {
					label = fmt.Sprintf("Audit: %s", vacSnap)
				} else if cvSnap != "" {
					label = fmt.Sprintf("Audit: %s", cvSnap)
				} else {
					label = fmt.Sprintf("Audit #%d (%d/100)", audit.ID, audit.Result.V.OverallScore)
				}
			}
		}
	}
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
				AuditID:        auditID,
			}
		}
	}

	if vacID > 0 {
		v, err := model.Query[models.Vacancy]().WhereEq("id", vacID).First(ctx)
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
				AuditID:      auditID,
			}
		}
	}

	if cvID > 0 {
		return &models.HunterSessionFocus{
			Kind:         "cv",
			Label:        cmp.Or(trimPipelineRunes(label, 120), cvLabel),
			CVDocumentID: cvID,
			CVLabel:      cvLabel,
			AuditID:      auditID,
		}
	}
	if auditID > 0 {
		return &models.HunterSessionFocus{
			Kind:    "cv",
			Label:   cmp.Or(trimPipelineRunes(label, 120), "CV Audit"),
			AuditID: auditID,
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
	messages, err := model.Query[models.HunterMessage]().
		WhereEq("session_id", sessionID).
		OrderBy("id").
		Limit(100).
		Get(ctx)
	if err != nil || len(messages) == 0 {
		return messages, err
	}

	// Refresh embedded job snapshots from live vacancies so hydrated descriptions appear in chat history.
	idSet := make(map[int64]struct{})
	ids := make([]int64, 0)
	for i := range messages {
		for _, v := range messages[i].Jobs.V {
			if v.ID > 0 {
				if _, ok := idSet[v.ID]; !ok {
					idSet[v.ID] = struct{}{}
					ids = append(ids, v.ID)
				}
			}
		}
	}
	if len(ids) == 0 {
		return messages, nil
	}

	liveRows, lErr := model.Query[models.Vacancy]().
		WhereIn("id", ids).
		Get(ctx)
	if lErr != nil || len(liveRows) == 0 {
		return messages, nil
	}
	liveByID := make(map[int64]models.Vacancy, len(liveRows))
	for _, row := range liveRows {
		liveByID[row.ID] = row
	}
	for i := range messages {
		jobs := messages[i].Jobs.V
		if len(jobs) == 0 {
			continue
		}
		updated := false
		for j := range jobs {
			if live, ok := liveByID[jobs[j].ID]; ok {
				jobs[j].Description = live.Description
				jobs[j].Requirements = live.Requirements
				jobs[j].Tags = live.Tags
				jobs[j].Salary = live.Salary
				jobs[j].SalaryMin = live.SalaryMin
				jobs[j].SalaryMax = live.SalaryMax
				jobs[j].SalaryCurrency = live.SalaryCurrency
				jobs[j].SalaryPeriod = live.SalaryPeriod
				jobs[j].WorkplaceType = live.WorkplaceType
				jobs[j].EmploymentType = live.EmploymentType
				jobs[j].IsActive = live.IsActive
				updated = true
			}
		}
		if updated {
			messages[i].Jobs = db.NewJSON(jobs)
		}
	}
	return messages, nil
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
		auditID int64
	)
	if focus.Audit != nil && focus.Audit.Audit != nil && focus.Audit.Audit.ID > 0 {
		auditID = focus.Audit.Audit.ID
	}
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
			AuditID:        auditID,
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
			AuditID:      auditID,
		}
	}
	if cvID > 0 {
		return &models.HunterSessionFocus{
			Kind:         "cv",
			Label:        cvLabel,
			CVDocumentID: cvID,
			CVLabel:      cvLabel,
			AuditID:      auditID,
		}
	}
	if auditID > 0 {
		return &models.HunterSessionFocus{
			Kind:    "cv",
			Label:   fmt.Sprintf("Audit #%d", auditID),
			AuditID: auditID,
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
	if activeCV != nil || input.AuditID > 0 {
		diag := cveval.AnalyzeCV(profile, activeCV, 0, false)
		focus.CVDiagnostics = formatCVDiagnosticSummaries(diag.Issues, 6)
	}
	hasTarget := activeCV != nil

	atsCandidate := profileToSnapshot(profile)
	if activeCV != nil {
		atsCandidate = cvDocumentToSnapshot(activeCV, profile, nil)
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
	if input.AuditID > 0 {
		if a, err := model.Query[models.CVAudit]().
			WhereEq("id", input.AuditID).
			WhereEq("user_id", userID).
			First(ctx); err == nil {
			views := buildCVAuditViews(ctx, userID, []models.CVAudit{a})
			focus.Audit = &ai.HunterAuditContext{
				Audit:            &a,
				CurrentCVVersion: views[0].CurrentCVVersion,
				IsStale:          views[0].IsStale,
				CanApply:         views[0].CanApply,
			}
			hasTarget = true
		}
	}
	if !hasTarget && len(trackedJobs) == 0 && len(cvLibrary) == 0 {
		return nil
	}
	return focus
}
