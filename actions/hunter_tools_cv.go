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
	"app/models"
)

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
	appliedMode, summaryItems := applyHunterCVPatch(tempProfile, &ai.HunterCVPatch{
		Mode:           patch.Mode,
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
	return marshalToolResult(map[string]any{
		"ok":             true,
		"cv_handle":      fmt.Sprintf("cv_%d", updated.ID),
		"cv_document_id": updated.ID,
		"mode":           appliedMode,
		"summary_items":  summaryItems,
	}), nil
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

	sourceCV := resolveHunterTailorSourceCV(prep, args.SourceCVID)
	if sourceCV == nil {
		return marshalToolError("no base Role CV found to tailor from"), nil
	}
	if sourceCV.Kind != models.CVKindBase {
		return marshalToolError("source_cv_handle must reference a base Role CV"), nil
	}

	// Enforce the same 25-credit tailoring floor as POST /api/v1/cv/tailor.
	_, walletView, wErr := LoadBillingSnapshot(ctx, prep.User.ID)
	if wErr == nil && walletView != nil {
		var held int64
		if prep.Hold != nil {
			held = prep.Hold.HeldMicroUSD
		}
		if walletView.AvailableMicroUSD+held < MinTailorCreditsMicroUSD {
			return marshalToolError("insufficient AI credits: tailoring a CV requires at least 25 credits available"), nil
		}
	}

	stepID := fmt.Sprintf("step-cv-tailor-%d", vacancy.ID)
	if err := pushStep(stepID, fmt.Sprintf("Tailoring CV for %s", vacancy.Company), models.HunterStepRunning, nil); err != nil {
		return "", err
	}

	// Accumulate usage onto state.extraUsage so Hunter settles once under its existing credit hold.
	res, err := TailorCVDocumentWithoutHold(ctx, prep.User, prep.Profile, sourceCV, &vacancy, prep.Pricing, prep.PlanContextMax, args.Instructions)
	if err != nil {
		slog.Warn("hunter tailor cv failed", "user_id", prep.User.ID, "vacancy_id", vacancy.ID, "source_cv_id", sourceCV.ID, "error", err)
		_ = pushStep(stepID, fmt.Sprintf("Tailoring failed for %s", vacancy.Company), models.HunterStepFailed, nil)
		if errors.Is(err, ai.ErrUpstreamUnavailable) || errors.Is(err, ai.ErrInvalidStructuredOutput) {
			return marshalToolError("tailoring failed cleanly; try again"), nil
		}
		return "", err
	}

	state.extraUsage.PromptTokens += res.Usage.PromptTokens
	state.extraUsage.CompletionTokens += res.Usage.CompletionTokens
	state.extraUsage.CachedTokens += res.Usage.CachedTokens
	state.extraUsage.CostUSD += res.Usage.CostUSD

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
