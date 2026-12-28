package actions

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/app/ai"
	"app/app/ats"
	"app/app/cveval"
	"app/models"
	"app/services"
)

type hunterExecState struct {
	vacancies          []models.Vacancy
	searchExecuted     bool
	liveScoutAttempted bool
	cvUpdated          bool
	cvUpdateSummary    string
	actionSummaries    []string
	mutated            map[string]bool
	extraUsage         ai.CompletionUsage
	spentUsage         ai.CompletionUsage
}

type hunterSearchToolSummary struct {
	LiveScoutStatus     string
	FreshlyScoutedCount int
	FiltersRelaxed      bool
	BackgroundQueued    bool
}

type hunterStepPusher func(id, label, status string, meta map[string]any) error

func executeHunterToolCalls(
	ctx context.Context,
	prep *PreparedHunterExecution,
	state *hunterExecState,
	calls []ai.HunterToolCall,
	pushStep hunterStepPusher,
	callbacks HunterStreamCallbacks,
) ([]map[string]any, bool, error) {
	toolMessages := make([]map[string]any, 0, len(calls))
	hasReadTool := false

	for idx, tc := range calls {
		if ai.IsHunterReadTool(tc.Name) {
			hasReadTool = true
		}
		outJSON, err := executeOneHunterToolCall(ctx, prep, state, idx, tc, pushStep, callbacks)
		if err != nil {
			return nil, hasReadTool, err
		}
		toolMessages = append(toolMessages, map[string]any{
			"role":         "tool",
			"tool_call_id": tc.ID,
			"content":      outJSON,
		})
	}

	return toolMessages, hasReadTool, nil
}

func executeOneHunterToolCall(
	ctx context.Context,
	prep *PreparedHunterExecution,
	state *hunterExecState,
	idx int,
	tc ai.HunterToolCall,
	pushStep hunterStepPusher,
	callbacks HunterStreamCallbacks,
) (string, error) {
	switch tc.Name {
	case "list_cv_documents":
		return executeHunterListCVDocuments(prep, idx, pushStep)

	case "get_cv_document":
		return executeHunterGetCVDocument(prep, idx, tc, pushStep)

	case "list_cv_audits":
		return executeHunterListCVAudits(ctx, prep, idx, tc, pushStep)

	case "get_cv_audit":
		return executeHunterGetCVAudit(ctx, prep, idx, tc, pushStep)

	case "apply_audit_fixes":
		return executeHunterApplyAuditFixes(ctx, prep, state, tc, pushStep)

	case "update_cv_document":
		return executeHunterUpdateCVDocument(ctx, prep, state, tc, pushStep)

	case "tailor_cv_for_vacancy":
		return executeHunterTailorCV(ctx, prep, state, tc, pushStep)

	case "get_cv_profile":
		stepID := fmt.Sprintf("step-read-cv-%d", idx)
		if err := pushStep(stepID, "Reading CV Studio dossier", models.HunterStepRunning, nil); err != nil {
			return "", err
		}
		payload := marshalToolResult(summarizeCVProfileForTool(prep.Profile))
		if err := pushStep(stepID, "Loaded CV Studio profile", models.HunterStepCompleted, nil); err != nil {
			return "", err
		}
		return payload, nil

	case "list_tracked_jobs":
		stepID := fmt.Sprintf("step-read-tracker-%d", idx)
		if err := pushStep(stepID, "Checking your Application Tracker", models.HunterStepRunning, nil); err != nil {
			return "", err
		}
		args := ai.ParseHunterListTrackedArgs(tc.Arguments)
		items, err := queryUserTrackedJobs(ctx, prep.User, args)
		if err != nil {
			return marshalToolError("unable to load tracked jobs"), nil
		}
		if err := pushStep(stepID, fmt.Sprintf("Found %d tracked %s", len(items), pluralizeRole(len(items))), models.HunterStepCompleted, nil); err != nil {
			return "", err
		}
		return marshalToolResult(map[string]any{"items": items, "count": len(items)}), nil

	case "get_vacancy_detail":
		args, parseErr := ai.ParseHunterVacancyIDArgs(tc.Arguments)
		if parseErr != nil {
			return marshalToolError("vacancy_id is required"), nil
		}
		stepID := fmt.Sprintf("step-read-vacancy-%d", args.VacancyID)
		if err := pushStep(stepID, "Inspecting role requirements", models.HunterStepRunning, nil); err != nil {
			return "", err
		}
		vacancy, err := model.Query[models.Vacancy]().
			WhereEq("id", args.VacancyID).
			WhereEq("is_active", true).
			First(ctx)
		if err != nil {
			return marshalToolError("vacancy not found"), nil
		}
		if refreshed, ok := HydrateVacancyOnDemand(ctx, &vacancy); ok && refreshed != nil {
			vacancy = *refreshed
		}
		if err := pushStep(stepID, fmt.Sprintf("Loaded %s @ %s", vacancy.Title, vacancy.Company), models.HunterStepCompleted, nil); err != nil {
			return "", err
		}
		return marshalToolResult(summarizeVacancyForTool(&vacancy)), nil

	case "score_ats_match":
		args, parseErr := ai.ParseHunterVacancyIDArgs(tc.Arguments)
		if parseErr != nil {
			return marshalToolError("vacancy_id is required"), nil
		}
		stepID := fmt.Sprintf("step-score-ats-%d", args.VacancyID)
		if err := pushStep(stepID, "Running deterministic ATS match", models.HunterStepRunning, nil); err != nil {
			return "", err
		}
		vacancy, err := model.Find[models.Vacancy](ctx, args.VacancyID)
		if err != nil {
			return marshalToolError("vacancy not found"), nil
		}
		if refreshed, ok := HydrateVacancyOnDemand(ctx, &vacancy); ok && refreshed != nil {
			vacancy = *refreshed
		}
		candidateSnap := profileToSnapshot(prep.Profile)
		if args.CVDocumentID > 0 {
			if doc, ok := prep.CVsByID[args.CVDocumentID]; ok {
				candidateSnap = cvDocumentToSnapshot(doc, prep.Profile, nil)
			}
		}
		res := ats.ScoreMatch(candidateSnap, vacancyToSnapshot(&vacancy))
		if err := pushStep(stepID, fmt.Sprintf("ATS match: %d%% for %s", res.Score, vacancy.Company), models.HunterStepCompleted, nil); err != nil {
			return "", err
		}
		return marshalToolResult(map[string]any{
			"vacancy_id":       vacancy.ID,
			"title":            vacancy.Title,
			"company":          vacancy.Company,
			"score":            res.Score,
			"matched_keywords": res.MatchedKeywords,
			"missing_keywords": res.MissingKeywords,
			"suggestions":      res.Suggestions,
		}), nil

	case "update_cv_profile":
		// Prevent overwriting the primary CV when a non-primary Role/Tailored CV is actively focused.
		if prep.Focus != nil && prep.Focus.CVDocument != nil && !prep.Focus.CVDocument.IsPrimary {
			return marshalToolError(fmt.Sprintf("A non-primary CV (cv_%d) is focused. Call update_cv_document with cv_handle=\"cv_%d\" or apply_audit_fixes instead of update_cv_profile.", prep.Focus.CVDocument.ID, prep.Focus.CVDocument.ID)), nil
		}
		patch, parseErr := ai.ParseHunterCVPatchArgs(tc.Arguments)
		if parseErr != nil {
			return marshalToolError("invalid CV update payload"), nil
		}
		if err := pushStep("step-cv-update", "Updating your CV Studio profile", models.HunterStepRunning, nil); err != nil {
			return "", err
		}
		baselineText := cveval.BuildGroundingCorpus(prep.Profile, nil) + " " + prep.Prompt
		if prep.Attachment != nil {
			baselineText += " " + prep.Attachment.ExtractedText
		}
		beforeProfile := cloneProfileForValidation(prep.Profile)
		preview := cloneProfileForValidation(prep.Profile)
		applyHunterCVPatch(preview, &patch)
		if introducedNewPlaceholder(beforeProfile, preview) {
			_ = pushStep("step-cv-update", "Blocked placeholder text in CV update", models.HunterStepFailed, nil)
			return marshalToolError("cannot save placeholder text ([X]%, TBD, pending measurement, belum terukur) into a CV; remove placeholders or ask the user for real figures"), nil
		}
		nextCorpus := cveval.BuildGroundingCorpus(preview, nil)
		unverifiedClaims := cveval.FindUnverifiedClaims(baselineText, nextCorpus)
		unverifiedTech := cveval.FindUnverifiedTechClaims(baselineText, nextCorpus, focusedMissingKeywords(prep))
		allUnverified := append(unverifiedClaims, unverifiedTech...)
		// Allow upstream-parsed PDF imports when local text extraction is empty, attaching a warning instead.
		canGroundAgainstSource := prep.Attachment == nil || strings.TrimSpace(prep.Attachment.ExtractedText) != ""
		if canGroundAgainstSource && len(allUnverified) > 0 {
			_ = pushStep("step-cv-update", "Blocked unverified claims in CV update", models.HunterStepFailed, nil)
			return marshalToolError("cannot save unverified numeric metrics or unowned skills (" + strings.Join(allUnverified, ", ") + ") into a CV; confirm them with the user first"), nil
		}
		var (
			appliedMode  string
			summaryItems []string
		)
		savedProfile, saveErr := SaveCandidateProfile(ctx, prep.User, func(p *models.CandidateProfile) {
			appliedMode, summaryItems = applyHunterCVPatch(p, &patch)
		})
		if saveErr != nil {
			return "", saveErr
		}
		prep.Profile = savedProfile
		if primaryDoc, pErr := findPrimaryCVDocument(ctx, prep.User.ID); pErr == nil && primaryDoc != nil {
			prep.CVsByID[primaryDoc.ID] = primaryDoc
			prep.CVVersionsByID[primaryDoc.ID] = primaryDoc.Version
		}
		refreshPersistedPipelineScores(ctx, prep.User, savedProfile)
		state.cvUpdated = true
		state.cvUpdateSummary = fmt.Sprintf("Mode: %s | Changes: %s", appliedMode, strings.Join(summaryItems, ", "))
		state.mutated["cv"] = true

		cvMeta := map[string]any{
			"type":          "cv_updated",
			"mode":          appliedMode,
			"full_name":     savedProfile.FullName,
			"headline":      savedProfile.Headline,
			"summary_items": summaryItems,
		}
		if err := pushStep("step-cv-update", "Updated CV Studio profile", models.HunterStepCompleted, cvMeta); err != nil {
			return "", err
		}
		result := map[string]any{
			"ok":            true,
			"mode":          appliedMode,
			"summary_items": summaryItems,
		}
		if !canGroundAgainstSource && len(allUnverified) > 0 {
			result["unverified_claims"] = allUnverified
			result["warning"] = "PDF text could not be extracted locally for verification. Confirm imported numbers and skills with the user."
		}
		return marshalToolResult(result), nil

	case "search_vacancies":
		intent := ai.ParseHunterIntentArgs(tc.Arguments)
		summary, err := runHunterVacancySearch(ctx, state, intent, pushStep, callbacks)
		if err != nil {
			return "", err
		}
		compact := make([]map[string]any, 0, len(state.vacancies))
		for _, v := range state.vacancies {
			compact = append(compact, map[string]any{
				"vacancy_id":      v.ID,
				"title":           v.Title,
				"company":         v.Company,
				"location":        v.Location,
				"workplace_type":  v.WorkplaceType,
				"employment_type": v.EmploymentType,
				"salary":          v.Salary,
				"tags":            limitToolStrings(v.Tags.V, 6),
				"requirements":    limitToolStrings(v.Requirements.V, 5),
				"details_pending": isVacancyUnhydratedOrTeaser(v),
			})
		}
		return marshalToolResult(map[string]any{
			"vacancies":             compact,
			"count":                 len(compact),
			"live_scout_status":     summary.LiveScoutStatus,
			"freshly_scouted_count": summary.FreshlyScoutedCount,
			"filters_relaxed":       summary.FiltersRelaxed,
			"background_queued":     summary.BackgroundQueued,
		}), nil

	case "add_to_tracker":
		args, parseErr := ai.ParseHunterTrackerAddArgs(tc.Arguments)
		if parseErr != nil {
			return marshalToolError("vacancy_id is required"), nil
		}
		stage := cmp.Or(args.Stage, models.StageShortlisted)
		if !IsValidPipelineStage(stage) {
			return marshalToolError("invalid pipeline stage"), nil
		}
		stepID := fmt.Sprintf("step-tracker-add-%d", args.VacancyID)
		if err := pushStep(stepID, "Saving role to Application Tracker", models.HunterStepRunning, nil); err != nil {
			return "", err
		}
		var notes []string
		if args.Note != "" {
			notes = []string{args.Note}
		}
		var cvIDPtr *int64
		if args.CVDocumentID > 0 {
			id := args.CVDocumentID
			cvIDPtr = &id
		} else if prep.ActiveCVID > 0 {
			id := prep.ActiveCVID
			cvIDPtr = &id
		}
		item, created, err := UpsertPipelineItemWithCV(ctx, prep.User, args.VacancyID, stage, notes, cvIDPtr)
		if err != nil {
			return marshalToolError("unable to add vacancy to tracker"), nil
		}
		state.mutated["pipeline"] = true

		actionName := "updated"
		if created {
			actionName = "added"
		}
		summaryItems := []string{"Stage: " + item.Stage}
		if args.Note != "" {
			summaryItems = append(summaryItems, "Added note")
		}
		meta := buildPipelineStepMeta(actionName, item, summaryItems)
		state.actionSummaries = append(state.actionSummaries, fmt.Sprintf("Tracker %s: %s (pipeline_item_id=%d, stage=%s)",
			actionName, describePipelineTitle(item), item.ID, item.Stage))

		if err := pushStep(stepID, "Saved to Application Tracker", models.HunterStepCompleted, meta); err != nil {
			return "", err
		}
		return marshalToolResult(map[string]any{
			"ok":               true,
			"created":          created,
			"pipeline_item_id": item.ID,
			"vacancy_id":       item.VacancyID,
			"stage":            item.Stage,
			"ats_score":        item.ATSScore,
		}), nil

	case "update_tracker_item":
		args, parseErr := ai.ParseHunterTrackerUpdateArgs(tc.Arguments)
		if parseErr != nil {
			return marshalToolError("pipeline_item_id is required"), nil
		}
		if args.Stage != "" && !IsValidPipelineStage(args.Stage) {
			return marshalToolError("invalid pipeline stage"), nil
		}
		item, err := model.Query[models.PipelineItem]().
			WhereEq("id", args.PipelineItemID).
			WhereEq("user_id", prep.User.ID).
			With("vacancy").
			First(ctx)
		if err != nil {
			return marshalToolError("pipeline item not found"), nil
		}
		stepID := fmt.Sprintf("step-tracker-update-%d", item.ID)
		if err := pushStep(stepID, "Updating Application Tracker entry", models.HunterStepRunning, nil); err != nil {
			return "", err
		}

		patch := PipelineItemPatch{
			Stage:             args.Stage,
			NextInterviewDate: args.NextInterviewDate,
			Note:              args.Note,
			EmailDraft:        args.EmailDraft,
		}
		if updErr := UpdatePipelineItemFields(ctx, &item, patch); updErr != nil {
			return marshalToolError("unable to update tracker item"), nil
		}
		RefreshPipelineScores(ctx, prep.User, []models.PipelineItem{item})
		state.mutated["pipeline"] = true

		summaryItems := summarizeTrackerPatch(args)
		meta := buildPipelineStepMeta("updated", &item, summaryItems)
		state.actionSummaries = append(state.actionSummaries, fmt.Sprintf("Tracker updated: %s (pipeline_item_id=%d, changes=%s)",
			describePipelineTitle(&item), item.ID, strings.Join(summaryItems, ", ")))

		if err := pushStep(stepID, "Updated Application Tracker entry", models.HunterStepCompleted, meta); err != nil {
			return "", err
		}
		return marshalToolResult(map[string]any{
			"ok":               true,
			"pipeline_item_id": item.ID,
			"stage":            item.Stage,
			"has_email_draft":  item.EmailDraft != nil,
			"changes":          summaryItems,
		}), nil

	case "remove_from_tracker":
		args, parseErr := ai.ParseHunterTrackerRemoveArgs(tc.Arguments)
		if parseErr != nil {
			return marshalToolError("pipeline_item_id is required"), nil
		}
		item, err := model.Query[models.PipelineItem]().
			WhereEq("id", args.PipelineItemID).
			WhereEq("user_id", prep.User.ID).
			With("vacancy").
			First(ctx)
		if err != nil {
			return marshalToolError("pipeline item not found"), nil
		}
		stepID := fmt.Sprintf("step-tracker-remove-%d", item.ID)
		if err := pushStep(stepID, "Removing role from Application Tracker", models.HunterStepRunning, nil); err != nil {
			return "", err
		}
		titleDesc := describePipelineTitle(&item)
		if delErr := model.Delete(ctx, &item); delErr != nil {
			return marshalToolError("unable to remove tracker item"), nil
		}
		state.mutated["pipeline"] = true
		state.actionSummaries = append(state.actionSummaries, fmt.Sprintf("Tracker removed: %s (pipeline_item_id=%d)", titleDesc, item.ID))
		if err := pushStep(stepID, "Removed from Application Tracker", models.HunterStepCompleted, nil); err != nil {
			return "", err
		}
		return marshalToolResult(map[string]any{
			"ok":               true,
			"removed":          true,
			"pipeline_item_id": item.ID,
		}), nil

	default:
		return marshalToolError("unknown tool"), nil
	}
}

func runHunterVacancySearch(
	ctx context.Context,
	state *hunterExecState,
	intent ai.HunterIntent,
	pushStep hunterStepPusher,
	callbacks HunterStreamCallbacks,
) (hunterSearchToolSummary, error) {
	summary := hunterSearchToolSummary{LiveScoutStatus: "not_needed"}

	if err := pushStep("step-search", "Checking saved job listings", models.HunterStepRunning, nil); err != nil {
		return summary, err
	}
	res, err := searchHunterVacanciesDetailed(ctx, intent, nil)
	if err != nil {
		return summary, err
	}

	scraperCfg := services.From(ctx).Scraper
	shouldScoutLive := res.StrictCount < 3 && !state.liveScoutAttempted &&
		(scraperCfg.InternalURL != "" || strings.EqualFold(intent.WorkplaceType, models.WorkplaceRemote) || isGlobalRemoteLocation(intent.Location))
	if shouldScoutLive && !scraperCfg.IsTesting {
		state.liveScoutAttempted = true
		if err := pushStep("step-search", "Scouting live job boards...", models.HunterStepRunning, nil); err != nil {
			return summary, err
		}
		scout := ScoutLiveVacancies(ctx, intent)
		if ctx.Err() != nil {
			return summary, ctx.Err()
		}
		summary.LiveScoutStatus = scout.Status
		if len(scout.UpsertedIDs) > 0 {
			summary.FreshlyScoutedCount = len(scout.UpsertedIDs)
			state.mutated["vacancies"] = true
			res, err = searchHunterVacanciesDetailed(ctx, intent, scout.UpsertedIDs)
			if err != nil {
				return summary, err
			}
		}

		unhydratedIDs := make([]int64, 0, min(len(res.Vacancies), 8))
		for i := 0; i < len(res.Vacancies) && i < 8; i++ {
			if isVacancyUnhydratedOrTeaser(res.Vacancies[i]) {
				unhydratedIDs = append(unhydratedIDs, res.Vacancies[i].ID)
			}
		}
		if len(unhydratedIDs) > 0 {
			TriggerScraperWakeAsync(ctx, "hydrate", unhydratedIDs)
		}
	}

	summary.FiltersRelaxed = res.Relaxed
	if res.StrictCount < 3 {
		enqueueHunterDemand(ctx, intent, false)
		TriggerScraperWakeAsync(ctx, "targets", nil)
		summary.BackgroundQueued = true
	} else if summary.LiveScoutStatus == "ok" || summary.LiveScoutStatus == "partial_timeout" {
		enqueueHunterDemand(ctx, intent, true)
	}

	state.searchExecuted = true
	state.vacancies = res.Vacancies
	stepLabel := fmt.Sprintf("Matched %d verified role listings", len(res.Vacancies))
	if summary.FreshlyScoutedCount > 0 {
		stepLabel = fmt.Sprintf("Found %d roles (%d fresh)", len(res.Vacancies), summary.FreshlyScoutedCount)
	}
	if err := pushStep("step-search", stepLabel, models.HunterStepCompleted, nil); err != nil {
		return summary, err
	}
	if callbacks.OnJobs != nil {
		if cbErr := callbacks.OnJobs(res.Vacancies); cbErr != nil {
			return summary, cbErr
		}
	}
	return summary, nil
}

func queryUserTrackedJobs(ctx context.Context, user *models.User, args ai.HunterListTrackedArgs) ([]map[string]any, error) {
	q := model.Query[models.PipelineItem]().
		WhereEq("user_id", user.ID).
		With("vacancy")
	if args.Stage != "" && args.Stage != "all" {
		q = q.WhereEq("stage", args.Stage)
	}
	items, err := q.OrderByDesc("updated_at").OrderByDesc("id").Limit(40).Get(ctx)
	if err != nil {
		return nil, err
	}
	RefreshPipelineScores(ctx, user, items)

	needle := strings.ToLower(strings.TrimSpace(args.Query))
	out := make([]map[string]any, 0, min(len(items), 15))
	for _, item := range items {
		if needle != "" && !matchesTrackedQuery(item, needle) {
			continue
		}
		entry := map[string]any{
			"pipeline_item_id":    item.ID,
			"vacancy_id":          item.VacancyID,
			"stage":               item.Stage,
			"ats_score":           item.ATSScore,
			"applied_date":        item.AppliedDate,
			"next_interview_date": item.NextInterviewDate,
			"notes":               item.Notes.V,
			"has_email_draft":     item.EmailDraft != nil,
		}
		if item.Vacancy != nil {
			entry["title"] = item.Vacancy.Title
			entry["company"] = item.Vacancy.Company
			entry["location"] = item.Vacancy.Location
			entry["workplace_type"] = item.Vacancy.WorkplaceType
			entry["salary"] = item.Vacancy.Salary
		}
		if item.EmailDraft != nil {
			entry["email_draft"] = item.EmailDraft.V
		}
		out = append(out, entry)
		if len(out) >= 15 {
			break
		}
	}
	return out, nil
}

func matchesTrackedQuery(item models.PipelineItem, needle string) bool {
	if item.Vacancy != nil {
		if strings.Contains(strings.ToLower(item.Vacancy.Title), needle) ||
			strings.Contains(strings.ToLower(item.Vacancy.Company), needle) ||
			strings.Contains(strings.ToLower(item.Vacancy.Location), needle) {
			return true
		}
	}
	for _, note := range item.Notes.V {
		if strings.Contains(strings.ToLower(note), needle) {
			return true
		}
	}
	return false
}

func summarizeCVProfileForTool(p *models.CandidateProfile) map[string]any {
	if p == nil {
		return map[string]any{}
	}
	out := map[string]any{
		"full_name":      p.FullName,
		"headline":       p.Headline,
		"summary":        trimPipelineRunes(p.Summary, 1500),
		"location":       p.Location,
		"hard_skills":    p.HardSkills.V,
		"soft_skills":    p.SoftSkills.V,
		"experiences":    p.Experiences.V,
		"projects":       p.Projects.V,
		"organizations":  p.Organizations.V,
		"education":      p.Education.V,
		"certifications": p.Certifications.V,
	}
	if p.Contact != nil {
		out["contact"] = p.Contact.V
	}
	if p.Preferences != nil {
		out["preferences"] = p.Preferences.V
	}
	return out
}

func summarizeVacancyForTool(v *models.Vacancy) map[string]any {
	desc := ""
	if v.Description != nil {
		desc = trimPipelineRunes(*v.Description, 2000)
	}
	return map[string]any{
		"vacancy_id":      v.ID,
		"title":           v.Title,
		"company":         v.Company,
		"location":        v.Location,
		"workplace_type":  v.WorkplaceType,
		"employment_type": v.EmploymentType,
		"salary":          v.Salary,
		"category":        v.Category,
		"tags":            v.Tags.V,
		"requirements":    v.Requirements.V,
		"description":     desc,
		"apply_email":     v.ApplyEmail,
		"raw_url":         v.RawURL,
	}
}

func buildPipelineStepMeta(action string, item *models.PipelineItem, summaryItems []string) map[string]any {
	meta := map[string]any{
		"type":             "pipeline_updated",
		"action":           action,
		"pipeline_item_id": item.ID,
		"vacancy_id":       item.VacancyID,
		"stage":            item.Stage,
		"summary_items":    summaryItems,
	}
	if item.Vacancy != nil {
		meta["title"] = item.Vacancy.Title
		meta["company"] = item.Vacancy.Company
	}
	if item.EmailDraft != nil {
		meta["email_draft"] = item.EmailDraft.V
	}
	return meta
}

func summarizeTrackerPatch(args ai.HunterTrackerUpdateArgs) []string {
	var changes []string
	if args.Stage != "" {
		changes = append(changes, "Stage: "+args.Stage)
	}
	if args.NextInterviewDate != nil && strings.TrimSpace(*args.NextInterviewDate) != "" {
		changes = append(changes, "Interview: "+strings.TrimSpace(*args.NextInterviewDate))
	}
	if args.Note != "" {
		changes = append(changes, "Added note")
	}
	if args.EmailDraft != nil {
		changes = append(changes, "Saved Email Draft")
	}
	if len(changes) == 0 {
		changes = append(changes, "Updated item")
	}
	return changes
}

func describePipelineTitle(item *models.PipelineItem) string {
	if item.Vacancy == nil {
		return fmt.Sprintf("Role #%d", item.VacancyID)
	}
	return fmt.Sprintf("%s @ %s", item.Vacancy.Title, item.Vacancy.Company)
}

func marshalToolResult(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return `{}`
	}
	return string(b)
}

func refreshPersistedPipelineScores(ctx context.Context, user *models.User, profile *models.CandidateProfile) {
	if user == nil || profile == nil {
		return
	}
	items, err := model.Query[models.PipelineItem]().
		WhereEq("user_id", user.ID).
		With("vacancy").
		Limit(40).
		Get(ctx)
	if err != nil || len(items) == 0 {
		return
	}
	candidate := profileToSnapshot(profile)
	primaryDoc, _ := findPrimaryCVDocument(ctx, user.ID)
	for i := range items {
		if items[i].Vacancy == nil {
			continue
		}
		if items[i].AppliedCVSnapshotID != nil || !models.IsPreApplyStage(items[i].Stage) {
			continue
		}
		// Never overwrite ATS score for items linked to a different Role/Tailored CV.
		if items[i].CVDocumentID != nil && primaryDoc != nil && *items[i].CVDocumentID != primaryDoc.ID {
			continue
		}
		score := ats.ScoreMatch(candidate, vacancyToSnapshot(items[i].Vacancy)).Score
		if items[i].ATSScore == nil || *items[i].ATSScore != score {
			_ = model.Update(ctx, &items[i], db.Values{"ats_score": score})
		}
	}
}

func limitToolStrings(items []string, limit int) []string {
	if len(items) <= limit {
		return items
	}
	return items[:limit]
}

func marshalToolError(msg string) string {
	return marshalToolResult(map[string]any{"error": msg})
}
