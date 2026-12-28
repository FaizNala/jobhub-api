package actions

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"go.laravel.com/model"

	"app/app/ai"
	"app/app/billing"
	"app/app/cveval"
	"app/models"
)

func focusedMissingKeywords(prep *PreparedHunterExecution) []string {
	if prep == nil || prep.Focus == nil {
		return nil
	}
	var out []string
	if prep.Focus.Audit != nil && prep.Focus.Audit.Audit != nil {
		out = append(out, prep.Focus.Audit.Audit.Result.V.MissingKeywords...)
	}
	if prep.Focus.Vacancy != nil {
		out = append(out, prep.Focus.Vacancy.Tags.V...)
	}
	return out
}

func executeHunterListCVDocuments(prep *PreparedHunterExecution, idx int, pushStep hunterStepPusher) (string, error) {
	stepID := fmt.Sprintf("step-list-cvs-%d", idx)
	if err := pushStep(stepID, "Listing your CV library", models.HunterStepRunning, nil); err != nil {
		return "", err
	}
	items := make([]map[string]any, 0, len(prep.CVsByID))
	for _, d := range prep.CVsByID {
		entry := map[string]any{
			"cv_handle":           fmt.Sprintf("cv_%d", d.ID),
			"cv_document_id":      d.ID,
			"kind":                d.Kind,
			"title":               d.Title,
			"target_role":         d.TargetRole,
			"is_primary":          d.IsPrimary,
			"is_read_only":        d.IsReadOnly,
			"include_in_matching": d.IncludeInMatching,
			"template_id":         d.TemplateID,
		}
		if d.Kind == models.CVKindTailored && d.TargetVacancyID != nil {
			entry["target_vacancy_handle"] = fmt.Sprintf("vac_%d", *d.TargetVacancyID)
		}
		if d.SourceCVID != nil {
			entry["source_cv_handle"] = fmt.Sprintf("cv_%d", *d.SourceCVID)
		}
		items = append(items, entry)
	}
	if err := pushStep(stepID, fmt.Sprintf("Loaded %d CV document(s)", len(items)), models.HunterStepCompleted, nil); err != nil {
		return "", err
	}
	return marshalToolResult(map[string]any{"cvs": items, "count": len(items)}), nil
}

func executeHunterGetCVDocument(prep *PreparedHunterExecution, idx int, tc ai.HunterToolCall, pushStep hunterStepPusher) (string, error) {
	args, parseErr := ai.ParseHunterCVDocumentIDArgs(tc.Arguments)
	if parseErr != nil {
		return marshalToolError("valid cv_handle (e.g. cv_42) is required"), nil
	}
	doc, ok := prep.CVsByID[args.CVDocumentID]
	if !ok {
		return marshalToolError("CV document not found"), nil
	}
	stepID := fmt.Sprintf("step-read-cv-doc-%d", idx)
	if err := pushStep(stepID, fmt.Sprintf("Reading %s", doc.Title), models.HunterStepRunning, nil); err != nil {
		return "", err
	}
	if err := pushStep(stepID, fmt.Sprintf("Loaded %s", doc.Title), models.HunterStepCompleted, nil); err != nil {
		return "", err
	}
	return marshalToolResult(map[string]any{
		"cv_handle":                fmt.Sprintf("cv_%d", doc.ID),
		"cv_document_id":           doc.ID,
		"kind":                     doc.Kind,
		"title":                    doc.Title,
		"target_role":              doc.TargetRole,
		"is_primary":               doc.IsPrimary,
		"is_read_only":             doc.IsReadOnly,
		"template_id":              doc.TemplateID,
		"salary_min_override":      doc.SalaryMinOverride,
		"workplace_types_override": doc.WorkplaceTypesOverride,
		"headline":                 doc.Headline,
		"summary":                  doc.Summary,
		"hard_skills":              doc.HardSkills.V,
		"soft_skills":              doc.SoftSkills.V,
		"experiences":              doc.Experiences.V,
		"projects":                 doc.Projects.V,
		"organizations":            doc.Organizations.V,
		"education":                doc.Education.V,
		"certifications":           doc.Certifications.V,
	}), nil
}

func executeHunterUpdateCVDocument(
	ctx context.Context,
	prep *PreparedHunterExecution,
	state *hunterExecState,
	tc ai.HunterToolCall,
	pushStep hunterStepPusher,
) (string, error) {
	patch, parseErr := ai.ParseHunterCVDocumentPatchArgs(tc.Arguments)
	if parseErr != nil {
		return marshalToolError("valid cv_handle (e.g. cv_42) is required"), nil
	}
	existing, ok := prep.CVsByID[patch.CVDocumentID]
	if !ok {
		return marshalToolError("CV document not found"), nil
	}
	stepID := fmt.Sprintf("step-cv-doc-update-%d", existing.ID)
	if err := pushStep(stepID, fmt.Sprintf("Updating %s", existing.Title), models.HunterStepRunning, nil); err != nil {
		return "", err
	}

	tempProfile := hydrateProfileWithCVDocument(&models.CandidateProfile{}, existing)
	beforeProfile := cloneProfileForValidation(tempProfile)
	baselineText := cveval.BuildGroundingCorpus(tempProfile, nil) + " " + prep.Prompt
	if prep.Attachment != nil {
		baselineText += " " + prep.Attachment.ExtractedText
	}
	appliedMode, summaryItems := applyHunterCVPatch(tempProfile, &ai.HunterCVPatch{
		Mode:           patch.Mode,
		HighlightsMode: patch.HighlightsMode,
		Headline:       patch.Headline,
		Summary:        patch.Summary,
		HardSkills:     patch.HardSkills,
		SoftSkills:     patch.SoftSkills,
		Skills:         patch.Skills,
		Experiences:    patch.Experiences,
		Projects:       patch.Projects,
		Organizations:  patch.Organizations,
		Education:      patch.Education,
		Certifications: patch.Certifications,
	})
	if introducedNewPlaceholder(beforeProfile, tempProfile) {
		_ = pushStep(stepID, "Blocked placeholder text in CV update", models.HunterStepFailed, nil)
		return marshalToolError("cannot save placeholder text ([X]%, TBD, pending measurement, belum terukur) into a CV; remove placeholders or ask the user for real figures"), nil
	}
	nextCorpus := cveval.BuildGroundingCorpus(tempProfile, nil)
	unverifiedClaims := cveval.FindUnverifiedClaims(baselineText, nextCorpus)
	unverifiedTech := cveval.FindUnverifiedTechClaims(baselineText, nextCorpus, focusedMissingKeywords(prep))
	allUnverified := append(unverifiedClaims, unverifiedTech...)
	// Allow upstream-parsed PDF imports when local text extraction is empty, attaching a warning instead.
	canGroundAgainstSource := prep.Attachment == nil || strings.TrimSpace(prep.Attachment.ExtractedText) != ""
	if canGroundAgainstSource && len(allUnverified) > 0 {
		_ = pushStep(stepID, "Blocked unverified claims in CV update", models.HunterStepFailed, nil)
		return marshalToolError("cannot save unverified numeric metrics or unowned skills (" + strings.Join(allUnverified, ", ") + ") into a CV; confirm them with the user first"), nil
	}

	// Use server-tracked optimistic lock version; never trust version from LLM arguments.
	in := UpdateCVDocumentInput{}
	if ver, exists := prep.CVVersionsByID[existing.ID]; exists && ver > 0 {
		in.ExpectedVersion = &ver
	}
	if patch.Title != "" {
		t := patch.Title
		in.Title = &t
		summaryItems = append(summaryItems, "Updated Title")
	}
	if patch.TargetRole != "" {
		r := patch.TargetRole
		in.TargetRole = &r
		summaryItems = append(summaryItems, "Updated Target Role")
	}
	if patch.SalaryMinOverride != nil {
		in.SalaryMinOverride = patch.SalaryMinOverride
	}
	if len(patch.WorkplaceTypesOverride) > 0 {
		wt := patch.WorkplaceTypesOverride
		in.WorkplaceTypesOverride = &wt
	}
	if patch.Headline != "" {
		h := tempProfile.Headline
		in.Headline = &h
	}
	if patch.Summary != "" {
		s := tempProfile.Summary
		in.Summary = &s
	}
	if len(patch.HardSkills) > 0 || len(patch.SoftSkills) > 0 || len(patch.Skills) > 0 {
		sk, hs, ss := tempProfile.Skills.V, tempProfile.HardSkills.V, tempProfile.SoftSkills.V
		in.Skills = &sk
		in.HardSkills = &hs
		in.SoftSkills = &ss
	}
	if len(patch.Experiences) > 0 {
		ex := tempProfile.Experiences.V
		in.Experiences = &ex
	}
	if len(patch.Projects) > 0 {
		pr := tempProfile.Projects.V
		in.Projects = &pr
	}
	if len(patch.Organizations) > 0 {
		or := tempProfile.Organizations.V
		in.Organizations = &or
	}
	if len(patch.Education) > 0 {
		ed := tempProfile.Education.V
		in.Education = &ed
	}
	if len(patch.Certifications) > 0 {
		ce := tempProfile.Certifications.V
		in.Certifications = &ce
	}

	updated, err := UpdateCVDocument(ctx, prep.User, existing.ID, in)
	if err != nil {
		switch {
		case errors.Is(err, ErrCVDocumentReadOnly):
			return marshalToolError("CV is read-only under the current plan"), nil
		case errors.Is(err, ErrTailoredCVEntityLock):
			return marshalToolError("tailored CV cannot invent new experience, project, organization, education, or certification entries"), nil
		case errors.Is(err, ErrCVVersionConflict):
			return marshalToolError("CV was modified concurrently; please retry"), nil
		default:
			return "", err
		}
	}

	prep.CVsByID[updated.ID] = updated
	prep.CVVersionsByID[updated.ID] = updated.Version
	if prep.ActiveCVID == updated.ID {
		prep.Profile = hydrateProfileWithCVDocument(prep.Profile, updated)
	}
	state.cvUpdated = true
	state.mutated["cv"] = true
	state.cvUpdateSummary = fmt.Sprintf("Updated cv_%d (%s): %s", updated.ID, appliedMode, strings.Join(summaryItems, ", "))

	if err := pushStep(stepID, fmt.Sprintf("Updated %s", updated.Title), models.HunterStepCompleted, map[string]any{
		"type":           "cv_updated",
		"cv_document_id": updated.ID,
		"cv_handle":      fmt.Sprintf("cv_%d", updated.ID),
		"mode":           appliedMode,
		"summary_items":  summaryItems,
	}); err != nil {
		return "", err
	}
	result := map[string]any{
		"ok":             true,
		"cv_handle":      fmt.Sprintf("cv_%d", updated.ID),
		"cv_document_id": updated.ID,
		"mode":           appliedMode,
		"summary_items":  summaryItems,
	}
	if !canGroundAgainstSource && len(allUnverified) > 0 {
		result["unverified_claims"] = allUnverified
		result["warning"] = "PDF text could not be extracted locally for verification. Confirm imported numbers and skills with the user."
	}
	return marshalToolResult(result), nil
}

func executeHunterTailorCV(
	ctx context.Context,
	prep *PreparedHunterExecution,
	state *hunterExecState,
	tc ai.HunterToolCall,
	pushStep hunterStepPusher,
) (string, error) {
	args, parseErr := ai.ParseHunterTailorCVArgs(tc.Arguments)
	if parseErr != nil {
		return marshalToolError("valid vacancy_handle (e.g. vac_109) is required"), nil
	}

	vacancy, err := model.Query[models.Vacancy]().
		WhereEq("id", args.VacancyID).
		WhereEq("is_active", true).
		First(ctx)
	if err != nil {
		return marshalToolError("active vacancy not found"), nil
	}
	if refreshed, ok := HydrateVacancyOnDemand(ctx, &vacancy); ok && refreshed != nil {
		vacancy = *refreshed
	}
	hasDesc := vacancy.Description != nil && strings.TrimSpace(*vacancy.Description) != ""
	hasReqs := len(vacancy.Requirements.V) > 0
	if !hasDesc && !hasReqs {
		if vacancy.SourceProvider == "manual" ||
			vacancy.HydrationAttempts >= maxHydrationAttempts ||
			vacancy.RawURL == nil ||
			strings.TrimSpace(*vacancy.RawURL) == "" {
			return marshalToolError("this listing does not include a job description or requirements to tailor against (no tailoring credits were charged)"), nil
		}
		return marshalToolError("full job description is not available yet; wait briefly for background hydration or open the original posting (no tailoring credits were charged)"), nil
	}

	sourceCV := resolveHunterTailorSourceCV(prep, args.SourceCVID)
	if sourceCV == nil {
		return marshalToolError("no base Role CV found to tailor from"), nil
	}
	if sourceCV.Kind != models.CVKindBase {
		return marshalToolError("source_cv_handle must reference a base Role CV"), nil
	}

	// Fail closed on billing lookup errors and account for prior turns' usage against the tailoring floor.
	_, walletView, wErr := LoadBillingSnapshot(ctx, prep.User.ID)
	if wErr != nil || walletView == nil {
		return marshalToolError("unable to verify credit balance right now"), nil
	}
	var held int64
	if prep.Hold != nil {
		held = prep.Hold.HeldMicroUSD
	}
	spentMicro := ai.CalculateActualCostMicroUSD(prep.Pricing, state.spentUsage, 0)
	requiredHold := spentMicro + MinTailorCreditsMicroUSD
	if walletView.AvailableMicroUSD+held < requiredHold {
		return marshalToolError("insufficient AI credits: tailoring a CV requires at least 25 credits available"), nil
	}
	if prep.Hold != nil && prep.Hold.HeldMicroUSD < requiredHold {
		delta := requiredHold - prep.Hold.HeldMicroUSD
		expanded, expErr := billing.ExpandHold(ctx, prep.Hold.ID, delta)
		if expErr != nil {
			if errors.Is(expErr, billing.ErrInsufficientCredits) {
				return marshalToolError("insufficient AI credits: tailoring a CV requires at least 25 credits available"), nil
			}
			slog.Warn("hunter tailor expand hold failed", "user_id", prep.User.ID, "hold_id", prep.Hold.ID, "delta_micro_usd", delta, "error", expErr)
			return marshalToolError("unable to reserve credits for tailoring right now"), nil
		}
		prep.Hold = expanded
	}

	stepID := fmt.Sprintf("step-cv-tailor-%d", vacancy.ID)
	if err := pushStep(stepID, fmt.Sprintf("Tailoring CV for %s", vacancy.Company), models.HunterStepRunning, nil); err != nil {
		return "", err
	}

	// Accumulate usage onto state.extraUsage so Hunter settles once under its existing credit hold.
	res, err := TailorCVDocumentWithoutHold(ctx, prep.User, prep.Profile, sourceCV, &vacancy, prep.Pricing, prep.PlanContextMax, args.Instructions)
	if res != nil {
		state.extraUsage.PromptTokens += res.Usage.PromptTokens
		state.extraUsage.CompletionTokens += res.Usage.CompletionTokens
		state.extraUsage.CachedTokens += res.Usage.CachedTokens
		state.extraUsage.CostUSD += res.Usage.CostUSD
	}
	if err != nil {
		slog.Warn("hunter tailor cv failed", "user_id", prep.User.ID, "vacancy_id", vacancy.ID, "source_cv_id", sourceCV.ID, "error", err)
		_ = pushStep(stepID, fmt.Sprintf("Tailoring failed for %s", vacancy.Company), models.HunterStepFailed, nil)
		if errors.Is(err, ai.ErrUpstreamUnavailable) || errors.Is(err, ai.ErrInvalidStructuredOutput) {
			return marshalToolError("tailoring failed cleanly; try again"), nil
		}
		return "", err
	}

	prep.CVsByID[res.CVDocument.ID] = res.CVDocument
	prep.CVVersionsByID[res.CVDocument.ID] = res.CVDocument.Version
	state.cvUpdated = true
	state.mutated["cv"] = true

	summaryText := fmt.Sprintf("Tailored cv_%d for %s @ %s (ATS %d%% -> %d%%)",
		res.CVDocument.ID, vacancy.Title, vacancy.Company, res.ATSBefore.Score, res.ATSAfter.Score)
	state.actionSummaries = append(state.actionSummaries, summaryText)

	if err := pushStep(stepID, cmp.Or(fmt.Sprintf("Tailored CV for %s (%d%% -> %d%%)", vacancy.Company, res.ATSBefore.Score, res.ATSAfter.Score), "Tailored CV"), models.HunterStepCompleted, map[string]any{
		"type":                        "cv_tailored",
		"cv_document_id":              res.CVDocument.ID,
		"cv_handle":                   fmt.Sprintf("cv_%d", res.CVDocument.ID),
		"vacancy_id":                  vacancy.ID,
		"vacancy_title":               vacancy.Title,
		"company":                     vacancy.Company,
		"ats_before":                  res.ATSBefore.Score,
		"ats_after":                   res.ATSAfter.Score,
		"verified":                    res.Report.Verified,
		"suggested_skills_to_confirm": res.Report.SuggestedSkillsToConfirm,
		"unverified_claims":           res.Report.UnverifiedClaims,
		"updated_existing":            res.Updated,
	}); err != nil {
		return "", err
	}

	return marshalToolResult(map[string]any{
		"ok":                          true,
		"cv_handle":                   fmt.Sprintf("cv_%d", res.CVDocument.ID),
		"cv_document_id":              res.CVDocument.ID,
		"vacancy_handle":              fmt.Sprintf("vac_%d", vacancy.ID),
		"updated_existing":            res.Updated,
		"ats_before":                  res.ATSBefore.Score,
		"ats_after":                   res.ATSAfter.Score,
		"verified":                    res.Report.Verified,
		"suggested_skills_to_confirm": res.Report.SuggestedSkillsToConfirm,
		"unverified_claims":           res.Report.UnverifiedClaims,
	}), nil
}

func resolveHunterTailorSourceCV(prep *PreparedHunterExecution, explicitID int64) *models.CVDocument {
	if explicitID > 0 {
		if doc, ok := prep.CVsByID[explicitID]; ok {
			return doc
		}
		return nil
	}
	if prep.ActiveCVID > 0 {
		if doc, ok := prep.CVsByID[prep.ActiveCVID]; ok && doc.Kind == models.CVKindBase {
			return doc
		}
	}
	for _, doc := range prep.CVsByID {
		if doc.IsPrimary && doc.Kind == models.CVKindBase {
			return doc
		}
	}
	for _, doc := range prep.CVsByID {
		if doc.Kind == models.CVKindBase {
			return doc
		}
	}
	return nil
}

func executeHunterListCVAudits(ctx context.Context, prep *PreparedHunterExecution, idx int, tc ai.HunterToolCall, pushStep hunterStepPusher) (string, error) {
	stepID := fmt.Sprintf("step-list-audits-%d", idx)
	if err := pushStep(stepID, "Checking saved CV audits", models.HunterStepRunning, nil); err != nil {
		return "", err
	}
	args := ai.ParseHunterListAuditsArgs(tc.Arguments)
	dash, err := LoadCVAuditDashboardFiltered(ctx, prep.User, args.CVDocumentID, args.VacancyID)
	if err != nil {
		return marshalToolError("unable to load saved CV audits"), nil
	}
	items := make([]map[string]any, 0, min(len(dash.Audits), 10))
	for _, a := range dash.Audits {
		entry := map[string]any{
			"audit_handle":  fmt.Sprintf("audit_%d", a.ID),
			"audit_id":      a.ID,
			"overall_score": a.Result.V.OverallScore,
			"summary":       a.Result.V.Summary,
			"is_stale":      a.IsStale,
			"can_apply":     a.CanApply,
			"cv_title":      a.CVTitle,
			"vacancy_title": a.VacancyTitle,
			"company":       a.VacancyCompany,
			"rewrites":      len(a.Result.V.BulletRewrites),
		}
		if a.CVDocumentID != nil {
			entry["cv_handle"] = fmt.Sprintf("cv_%d", *a.CVDocumentID)
		}
		if a.VacancyID != nil {
			entry["vacancy_handle"] = fmt.Sprintf("vac_%d", *a.VacancyID)
		}
		items = append(items, entry)
		if len(items) >= 10 {
			break
		}
	}
	if err := pushStep(stepID, fmt.Sprintf("Found %d saved CV audit(s)", len(items)), models.HunterStepCompleted, nil); err != nil {
		return "", err
	}
	return marshalToolResult(map[string]any{"audits": items, "count": len(items)}), nil
}

func executeHunterGetCVAudit(ctx context.Context, prep *PreparedHunterExecution, idx int, tc ai.HunterToolCall, pushStep hunterStepPusher) (string, error) {
	args, parseErr := ai.ParseHunterAuditIDArgs(tc.Arguments)
	if parseErr != nil {
		return marshalToolError("valid audit_handle (e.g. audit_7) is required"), nil
	}
	stepID := fmt.Sprintf("step-get-audit-%d", args.AuditID)
	if err := pushStep(stepID, "Loading Deep CV Audit details", models.HunterStepRunning, nil); err != nil {
		return "", err
	}
	view, err := LoadCVAuditView(ctx, prep.User, args.AuditID)
	if err != nil {
		return marshalToolError("CV audit not found"), nil
	}
	if err := pushStep(stepID, fmt.Sprintf("Loaded audit (%d/100)", view.Result.V.OverallScore), models.HunterStepCompleted, nil); err != nil {
		return "", err
	}
	return marshalToolResult(map[string]any{
		"audit_handle":       fmt.Sprintf("audit_%d", view.ID),
		"audit_id":           view.ID,
		"cv_document_id":     view.CVDocumentID,
		"vacancy_id":         view.VacancyID,
		"is_stale":           view.IsStale,
		"can_apply":          view.CanApply,
		"current_cv_version": view.CurrentCVVersion,
		"result":             view.Result.V,
	}), nil
}

func executeHunterApplyAuditFixes(
	ctx context.Context,
	prep *PreparedHunterExecution,
	state *hunterExecState,
	tc ai.HunterToolCall,
	pushStep hunterStepPusher,
) (string, error) {
	args, parseErr := ai.ParseHunterApplyAuditArgs(tc.Arguments)
	if parseErr != nil {
		return marshalToolError("valid audit_handle (e.g. audit_7) is required"), nil
	}
	stepID := fmt.Sprintf("step-apply-audit-%d", args.AuditID)
	if err := pushStep(stepID, "Applying saved audit fixes", models.HunterStepRunning, nil); err != nil {
		return "", err
	}
	// Allow Hunter to add missing keywords only when explicitly confirmed in the user prompt.
	requestedAll := len(args.RewriteIndices) == 0 && len(args.AddKeywords) == 0
	allowedKeywords := filterPromptConfirmedKeywords(args.AddKeywords, prep.Prompt)
	if len(args.RewriteIndices) == 0 && len(args.AddKeywords) > 0 && len(allowedKeywords) == 0 {
		_ = pushStep(stepID, "Waiting for keyword confirmation", models.HunterStepFailed, nil)
		return marshalToolError("none of the requested keywords were confirmed in the user's message; ask the user to confirm them first"), nil
	}
	applyIn := ApplyCVAuditFixesInput{
		RewriteIndices: args.RewriteIndices,
		AddKeywords:    allowedKeywords,
		ApplyAll:       requestedAll,
	}
	if audit, aErr := model.Query[models.CVAudit]().
		WhereEq("id", args.AuditID).
		WhereEq("user_id", prep.User.ID).
		First(ctx); aErr == nil && audit.CVDocumentID != nil {
		if ver, exists := prep.CVVersionsByID[*audit.CVDocumentID]; exists && ver > 0 {
			applyIn.ExpectedVersion = &ver
		}
	}
	res, err := ApplyCVAuditFixes(ctx, prep.User, args.AuditID, applyIn)
	if err != nil {
		_ = pushStep(stepID, "Could not apply audit fixes", models.HunterStepFailed, nil)
		switch {
		case errors.Is(err, ErrCVDocumentReadOnly):
			return marshalToolError("CV is read-only under the current plan"), nil
		case errors.Is(err, ErrCVVersionConflict):
			return marshalToolError("CV was modified concurrently; please retry"), nil
		case errors.Is(err, ErrAuditTargetCVMissing):
			return marshalToolError("target CV for this audit is unavailable"), nil
		default:
			return marshalToolError("CV audit not found"), nil
		}
	}

	if res.CVDocument != nil {
		prep.CVsByID[res.CVDocument.ID] = res.CVDocument
		prep.CVVersionsByID[res.CVDocument.ID] = res.CVDocument.Version
		if prep.ActiveCVID == res.CVDocument.ID {
			prep.Profile = hydrateProfileWithCVDocument(prep.Profile, res.CVDocument)
		}
	}
	summaryItems := []string{}
	if len(res.AppliedRewrites) > 0 {
		summaryItems = append(summaryItems, fmt.Sprintf("Applied %d rewrite(s)", len(res.AppliedRewrites)))
	}
	if len(res.AddedKeywords) > 0 {
		summaryItems = append(summaryItems, fmt.Sprintf("+%d Keyword(s)", len(res.AddedKeywords)))
	}
	if len(summaryItems) > 0 {
		state.cvUpdated = true
		state.mutated["cv"] = true
		state.cvUpdateSummary = fmt.Sprintf("Applied audit_%d fixes to cv_%d: %s", args.AuditID, res.CVDocument.ID, strings.Join(summaryItems, ", "))
	}

	meta := map[string]any{
		"type":           "cv_updated",
		"cv_document_id": res.CVDocument.ID,
		"cv_handle":      fmt.Sprintf("cv_%d", res.CVDocument.ID),
		"audit_id":       args.AuditID,
		"mode":           "replace",
		"summary_items":  summaryItems,
	}
	if err := pushStep(stepID, cmp.Or(strings.Join(summaryItems, ", "), "No matching fixes applied"), models.HunterStepCompleted, meta); err != nil {
		return "", err
	}
	return marshalToolResult(map[string]any{
		"ok":               true,
		"audit_handle":     fmt.Sprintf("audit_%d", args.AuditID),
		"cv_handle":        fmt.Sprintf("cv_%d", res.CVDocument.ID),
		"applied_rewrites": res.AppliedRewrites,
		"skipped_rewrites": res.SkippedRewrites,
		"added_keywords":   res.AddedKeywords,
		"version":          res.Version,
	}), nil
}

func introducedNewPlaceholder(before, after *models.CandidateProfile) bool {
	return countProfilePlaceholders(after) > countProfilePlaceholders(before)
}

func countProfilePlaceholders(p *models.CandidateProfile) int {
	if p == nil {
		return 0
	}
	count := 0
	check := func(s string) {
		if cveval.HasPlaceholder(s) {
			count++
		}
	}
	checkList := func(items []string) {
		for _, item := range items {
			check(item)
		}
	}
	check(p.Headline)
	check(p.Summary)
	checkList(p.Skills.V)
	checkList(p.HardSkills.V)
	checkList(p.SoftSkills.V)
	for _, e := range p.Experiences.V {
		checkList(e.Highlights)
	}
	for _, pr := range p.Projects.V {
		if pr.Overview != nil {
			check(*pr.Overview)
		}
		if pr.Description != nil {
			check(*pr.Description)
		}
		checkList(pr.TechStack)
		checkList(pr.Highlights)
	}
	for _, o := range p.Organizations.V {
		check(o.Description)
		checkList(o.Highlights)
	}
	for _, ed := range p.Education.V {
		checkList(ed.Highlights)
	}
	for _, c := range p.Certifications.V {
		check(c.Name)
	}
	return count
}

func cloneProfileForValidation(src *models.CandidateProfile) *models.CandidateProfile {
	if src == nil {
		return &models.CandidateProfile{}
	}
	cp := *src
	cp.Skills.V = append([]string(nil), src.Skills.V...)
	cp.HardSkills.V = append([]string(nil), src.HardSkills.V...)
	cp.SoftSkills.V = append([]string(nil), src.SoftSkills.V...)
	exps := make([]models.WorkExperience, len(src.Experiences.V))
	for i, e := range src.Experiences.V {
		c := e
		c.Highlights = append([]string(nil), e.Highlights...)
		exps[i] = c
	}
	cp.Experiences.V = exps
	projs := make([]models.ProjectItem, len(src.Projects.V))
	for i, pr := range src.Projects.V {
		c := pr
		c.TechStack = append([]string(nil), pr.TechStack...)
		c.Highlights = append([]string(nil), pr.Highlights...)
		projs[i] = c
	}
	cp.Projects.V = projs
	orgs := make([]models.OrganizationItem, len(src.Organizations.V))
	for i, o := range src.Organizations.V {
		c := o
		c.Highlights = append([]string(nil), o.Highlights...)
		orgs[i] = c
	}
	cp.Organizations.V = orgs
	edus := make([]models.EducationItem, len(src.Education.V))
	for i, ed := range src.Education.V {
		c := ed
		c.Highlights = append([]string(nil), ed.Highlights...)
		edus[i] = c
	}
	cp.Education.V = edus
	cp.Certifications.V = append([]models.CertificationItem(nil), src.Certifications.V...)
	return &cp
}

func filterPromptConfirmedKeywords(keywords []string, userPrompt string) []string {
	if len(keywords) == 0 {
		return nil
	}
	promptLower := strings.ToLower(userPrompt)
	negations := []string{"not", "don't", "do not", "never", "jangan", "tidak", "tanpa", "bukan", "without", "exclude", "skip"}
	var out []string
	for _, kw := range keywords {
		clean := strings.TrimSpace(kw)
		if clean == "" {
			continue
		}
		needle := strings.ToLower(clean)
		if !cveval.HasWholeWord(promptLower, needle) {
			continue
		}
		idx := strings.Index(promptLower, needle)
		if idx > 0 {
			windowStart := max(0, idx-45)
			prefix := promptLower[windowStart:idx]
			negated := false
			for _, neg := range negations {
				if cveval.HasWholeWord(prefix, neg) {
					negated = true
					break
				}
			}
			if negated {
				continue
			}
		}
		out = append(out, clean)
	}
	return out
}
