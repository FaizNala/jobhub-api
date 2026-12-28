package actions

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/app/ai"
	"app/app/ats"
	"app/app/billing"
	"app/app/cveval"
	"app/models"
	"app/services"
)

const MinTailorCreditsMicroUSD int64 = 25_000

var (
	ErrTailorSourceRequired          = errors.New("a base CV is required before tailoring")
	ErrTailorSourceMustBeBase        = errors.New("only a base Role CV can be used as the tailoring source")
	ErrTailorInProgress              = errors.New("a CV tailoring request with this idempotency key is already running")
	ErrTailorVacancyDetailsPending   = errors.New("vacancy details are not available yet")
	ErrTailorVacancyDetailsUnavailable = errors.New("vacancy has no description or requirements")
)

type TailorCVInput struct {
	VacancyID          int64
	SourceCVID         int64
	AuditID            int64
	CustomInstructions string
	IdempotencyKey     string
}

type CVTailorExecution struct {
	CVDocument   *models.CVDocument          `json:"cv_document"`
	ATSBefore    ats.MatchResult             `json:"ats_before"`
	ATSAfter     ats.MatchResult             `json:"ats_after"`
	Report       ai.TailorVerificationReport `json:"report"`
	Subscription *SubscriptionView           `json:"subscription"`
	Wallet       *WalletView                 `json:"wallet"`
	Updated      bool                        `json:"updated"`
	Replayed     bool                        `json:"-"`
	ModelUsed    string                      `json:"model_used"`
	CostMicroUSD int64                       `json:"cost_micro_usd"`
}

type tailorWithoutHoldResult struct {
	CVDocument *models.CVDocument
	ATSBefore  ats.MatchResult
	ATSAfter   ats.MatchResult
	Report     ai.TailorVerificationReport
	Usage      ai.CompletionUsage
	ModelUsed  string
	Updated    bool
}

func ExecuteCVTailor(ctx context.Context, user *models.User, input TailorCVInput) (*CVTailorExecution, error) {
	key := strings.TrimSpace(input.IdempotencyKey)
	if key != "" {
		existingHold, holdErr := model.Query[models.CreditHold]().
			WhereEq("user_id", user.ID).
			WhereEq("reference_type", "cv_tailor").
			WhereEq("reference_id", key).
			OrderByDesc("id").
			First(ctx)
		if holdErr == nil && existingHold.ID > 0 {
			if existingHold.Status == models.HoldStatusHeld && existingHold.ExpiresAt.After(date.Now(ctx).UTC()) {
				return nil, ErrTailorInProgress
			}
			if existingHold.Status == models.HoldStatusSettled {
				existingDoc, docErr := model.Query[models.CVDocument]().
					WhereEq("user_id", user.ID).
					WhereEq("target_vacancy_id", input.VacancyID).
					WhereEq("kind", models.CVKindTailored).
					WhereNull("archived_at").
					First(ctx)
				if docErr != nil {
					return nil, ErrAuditKeyConflict
				}
				if input.SourceCVID > 0 && existingDoc.SourceCVID != nil && *existingDoc.SourceCVID != input.SourceCVID {
					return nil, ErrAuditKeyConflict
				}
				vac, vacErr := model.Find[models.Vacancy](ctx, input.VacancyID)
				if vacErr != nil {
					return nil, ErrAuditKeyConflict
				}
				snap := vacancyToSnapshot(&vac)
				var replayProfile *models.CandidateProfile
				if p, pErr := GetOrBuildCandidateProfile(ctx, user); pErr == nil {
					replayProfile = p
				}
				atsAfter := ats.ScoreMatch(cvDocumentToSnapshot(&existingDoc, replayProfile, nil), snap)
				atsBefore := atsAfter
				report := ai.TailorVerificationReport{Verified: true}
				modelUsed := ""
				if existingDoc.LastTailorReport != nil {
					saved := existingDoc.LastTailorReport.V
					report = ai.TailorVerificationReport{
						Verified:                 saved.Verified,
						UnverifiedClaims:         saved.UnverifiedClaims,
						DroppedUnknownIDs:        saved.DroppedUnknownIDs,
						SuggestedSkillsToConfirm: saved.SuggestedSkillsToConfirm,
						Rationale:                saved.Rationale,
					}
					modelUsed = saved.ModelUsed
					if saved.ATSBeforeScore > 0 || saved.ATSAfterScore > 0 {
						atsBefore.Score = saved.ATSBeforeScore
						atsAfter.Score = saved.ATSAfterScore
					}
				}
				subView, walletView, _ := LoadBillingSnapshot(ctx, user.ID)
				return &CVTailorExecution{
					CVDocument:   &existingDoc,
					ATSBefore:    atsBefore,
					ATSAfter:     atsAfter,
					Report:       report,
					Subscription: subView,
					Wallet:       walletView,
					Updated:      true,
					Replayed:     true,
					ModelUsed:    modelUsed,
					CostMicroUSD: existingHold.SettledMicroUSD,
				}, nil
			}
		} else if holdErr != nil && !db.IsNotFound(holdErr) {
			return nil, fmt.Errorf("lookup tailor idempotency hold: %w", holdErr)
		}
	}

	aiCfg := services.From(ctx).AI
	if strings.TrimSpace(aiCfg.APIKey) == "" {
		return nil, ai.ErrAINotConfigured
	}

	vacancy, err := model.Query[models.Vacancy]().
		WhereEq("id", input.VacancyID).
		WhereEq("is_active", true).
		First(ctx)
	if err != nil {
		return nil, err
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
			return nil, ErrTailorVacancyDetailsUnavailable
		}
		return nil, ErrTailorVacancyDetailsPending
	}

	sourceCV, err := resolveTailorSourceCV(ctx, user, input.SourceCVID)
	if err != nil {
		return nil, err
	}

	profile, err := GetOrBuildCandidateProfile(ctx, user)
	if err != nil {
		return nil, err
	}

	ent, err := ResolveEntitlements(ctx, user.ID)
	if err != nil {
		return nil, err
	}
	pricing, err := SelectAuditModel(ctx, ent.EffectivePlanSlug)
	if err != nil {
		return nil, err
	}

	instructions := strings.TrimSpace(input.CustomInstructions)
	var (
		auditGaps            []string
		auditMissingKeywords []string
	)
	if input.AuditID > 0 {
		if audit, aErr := model.Query[models.CVAudit]().
			WhereEq("id", input.AuditID).
			WhereEq("user_id", user.ID).
			First(ctx); aErr == nil {
			sameVac := audit.VacancyID == nil || *audit.VacancyID == input.VacancyID
			sameCV := audit.CVDocumentID == nil || *audit.CVDocumentID == sourceCV.ID
			if sameVac && sameCV {
				auditGaps = slices.Clone(audit.Result.V.Gaps)
				auditMissingKeywords = slices.Clone(audit.Result.V.MissingKeywords)
			}
		}
	}

	vacSnap := vacancyToSnapshot(&vacancy)
	atsBefore := ats.ScoreMatch(cvDocumentToSnapshot(sourceCV, profile, nil), vacSnap)
	contextBudget := ai.EffectiveContextTokens(pricing.MaxContextTokens, ent.MaxContextTokens)
	systemPrompt, userPrompt := ai.ShapeTailorPrompt(profile, sourceCV, &vacancy, ai.ATSBaseline{
		Score:                atsBefore.Score,
		MatchedKeywords:      atsBefore.MatchedKeywords,
		MissingKeywords:      atsBefore.MissingKeywords,
		AuditGaps:            auditGaps,
		AuditMissingKeywords: auditMissingKeywords,
	}, instructions, contextBudget)

	holdMicroUSD := ai.EstimateMaxCostMicroUSD(pricing, len(systemPrompt)+len(userPrompt))
	// Require the 25-credit floor to start tailoring, while settling actual upstream token cost.
	requiredFloor := max(holdMicroUSD, MinTailorCreditsMicroUSD)

	_, walletView, err := LoadBillingSnapshot(ctx, user.ID)
	if err != nil {
		return nil, err
	}
	var availMicro int64
	if walletView != nil {
		availMicro = walletView.AvailableMicroUSD
	}
	if availMicro < requiredFloor {
		return nil, &InsufficientAuditCreditsError{
			RequiredMicroUSD:  requiredFloor,
			AvailableMicroUSD: availMicro,
		}
	}

	refID := cmp.Or(key, fmt.Sprintf("tailor_%d_%d_%d", user.ID, vacancy.ID, date.Now(ctx).UnixNano()))
	hold, err := billing.ReserveCredits(ctx, billing.ReserveInput{
		UserID:         user.ID,
		ReferenceType:  "cv_tailor",
		ReferenceID:    refID,
		AmountMicroUSD: holdMicroUSD,
		TTL:            5 * time.Minute,
	})
	if err != nil {
		if db.IsUniqueViolation(err) {
			return nil, ErrTailorInProgress
		}
		if errors.Is(err, billing.ErrInsufficientCredits) {
			return nil, &InsufficientAuditCreditsError{
				RequiredMicroUSD:  requiredFloor,
				AvailableMicroUSD: availMicro,
			}
		}
		return nil, err
	}

	res, err := ai.CompleteTailorJSON(ctx, aiCfg, pricing, systemPrompt, userPrompt)
	detached, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()

	if err != nil {
		_, _ = billing.RefundHold(detached, hold.ID, models.HoldStatusRefunded)
		return nil, err
	}

	projected, report := ai.ApplyTailorProjection(sourceCV, res.Projection)
	forbiddenTech := append(slices.Clone(atsBefore.MissingKeywords), auditMissingKeywords...)
	verifyAndSanitizeTailoredCV(profile, sourceCV, &projected, forbiddenTech, &report)
	atsAfterProjected := applyATSRegressionGuard(profile, sourceCV, &projected, vacSnap, atsBefore)
	reportSnap := models.TailorReportSnapshot{
		Verified:                 report.Verified,
		UnverifiedClaims:         report.UnverifiedClaims,
		DroppedUnknownIDs:        report.DroppedUnknownIDs,
		SuggestedSkillsToConfirm: report.SuggestedSkillsToConfirm,
		Rationale:                report.Rationale,
		ATSBeforeScore:           atsBefore.Score,
		ATSAfterScore:            atsAfterProjected.Score,
		ModelUsed:                res.ModelUsed,
		VacancyID:                vacancy.ID,
		SourceCVID:               sourceCV.ID,
	}
	actualMicroUSD := ai.CalculateActualCostMicroUSD(pricing, res.Usage, hold.HeldMicroUSD)

	var (
		savedDoc models.CVDocument
		updated  bool
	)
	txErr := db.TransactionWithAttempts(detached, 3, func(tx context.Context) error {
		if _, settleErr := billing.SettleCredits(tx, billing.SettleInput{
			HoldID:         hold.ID,
			ActualMicroUSD: actualMicroUSD,
			Metadata: map[string]any{
				"vacancy_id":        vacancy.ID,
				"source_cv_id":      sourceCV.ID,
				"model_used":        res.ModelUsed,
				"prompt_tokens":     res.Usage.PromptTokens,
				"completion_tokens": res.Usage.CompletionTokens,
			},
		}); settleErr != nil {
			return settleErr
		}

		var upErr error
		savedDoc, updated, upErr = upsertTailoredCVDocumentTx(tx, user.ID, sourceCV, &vacancy, projected, reportSnap)
		return upErr
	})
	if txErr != nil {
		refundCtx, refundCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer refundCancel()
		_, _ = billing.RefundHold(refundCtx, hold.ID, models.HoldStatusRefunded)
		return nil, fmt.Errorf("finalize tailored cv: %w", txErr)
	}

	atsAfter := atsAfterProjected
	nextSub, nextWallet, snapErr := LoadBillingSnapshot(detached, user.ID)
	if snapErr != nil {
		return nil, snapErr
	}

	return &CVTailorExecution{
		CVDocument:   &savedDoc,
		ATSBefore:    atsBefore,
		ATSAfter:     atsAfter,
		Report:       report,
		Subscription: nextSub,
		Wallet:       nextWallet,
		Updated:      updated,
		ModelUsed:    res.ModelUsed,
		CostMicroUSD: actualMicroUSD,
	}, nil
}

// TailorCVDocumentWithoutHold executes grounded tailoring under an existing caller credit hold (e.g. Hunter).
func TailorCVDocumentWithoutHold(
	ctx context.Context,
	user *models.User,
	profile *models.CandidateProfile,
	sourceCV *models.CVDocument,
	vacancy *models.Vacancy,
	pricing models.AIModelConfig,
	budgetTokens int,
	customInstructions string,
) (*tailorWithoutHoldResult, error) {
	if sourceCV == nil {
		return nil, ErrTailorSourceRequired
	}
	if sourceCV.Kind != models.CVKindBase {
		return nil, ErrTailorSourceMustBeBase
	}

	aiCfg := services.From(ctx).AI
	vacSnap := vacancyToSnapshot(vacancy)
	atsBefore := ats.ScoreMatch(cvDocumentToSnapshot(sourceCV, profile, nil), vacSnap)
	systemPrompt, userPrompt := ai.ShapeTailorPrompt(profile, sourceCV, vacancy, ai.ATSBaseline{
		Score:           atsBefore.Score,
		MatchedKeywords: atsBefore.MatchedKeywords,
		MissingKeywords: atsBefore.MissingKeywords,
	}, customInstructions, budgetTokens)

	res, err := ai.CompleteTailorJSON(ctx, aiCfg, pricing, systemPrompt, userPrompt)
	if err != nil {
		return nil, err
	}

	projected, report := ai.ApplyTailorProjection(sourceCV, res.Projection)
	verifyAndSanitizeTailoredCV(profile, sourceCV, &projected, atsBefore.MissingKeywords, &report)
	atsAfter := applyATSRegressionGuard(profile, sourceCV, &projected, vacSnap, atsBefore)
	reportSnap := models.TailorReportSnapshot{
		Verified:                 report.Verified,
		UnverifiedClaims:         report.UnverifiedClaims,
		DroppedUnknownIDs:        report.DroppedUnknownIDs,
		SuggestedSkillsToConfirm: report.SuggestedSkillsToConfirm,
		Rationale:                report.Rationale,
		ATSBeforeScore:           atsBefore.Score,
		ATSAfterScore:            atsAfter.Score,
		ModelUsed:                res.ModelUsed,
		VacancyID:                vacancy.ID,
		SourceCVID:               sourceCV.ID,
	}
	var (
		savedDoc models.CVDocument
		updated  bool
	)
	if txErr := db.TransactionWithAttempts(ctx, 3, func(tx context.Context) error {
		var upErr error
		savedDoc, updated, upErr = upsertTailoredCVDocumentTx(tx, user.ID, sourceCV, vacancy, projected, reportSnap)
		return upErr
	}); txErr != nil {
		// Return usage even on DB failure so the caller settles actual upstream spend.
		return &tailorWithoutHoldResult{
			Usage:     res.Usage,
			ModelUsed: res.ModelUsed,
		}, fmt.Errorf("persist tailored cv: %w", txErr)
	}

	return &tailorWithoutHoldResult{
		CVDocument: &savedDoc,
		ATSBefore:  atsBefore,
		ATSAfter:   atsAfter,
		Report:     report,
		Usage:      res.Usage,
		ModelUsed:  res.ModelUsed,
		Updated:    updated,
	}, nil
}

func verifyAndSanitizeTailoredCV(
	profile *models.CandidateProfile,
	sourceCV *models.CVDocument,
	projected *models.CVDocument,
	forbiddenTech []string,
	report *ai.TailorVerificationReport,
) {
	placeholderReverted := false
	fullOwnedCorpus := cveval.BuildGroundingCorpus(profile, sourceCV)
	var unverified []string
	seen := make(map[string]struct{})
	recordClaims := func(claims []string) {
		for _, c := range claims {
			k := strings.ToLower(strings.TrimSpace(c))
			if k == "" {
				continue
			}
			if _, dup := seen[k]; dup {
				continue
			}
			seen[k] = struct{}{}
			unverified = append(unverified, c)
		}
	}

	if cveval.HasPlaceholder(projected.Headline) && !cveval.HasPlaceholder(sourceCV.Headline) {
		projected.Headline = sourceCV.Headline
		placeholderReverted = true
	} else if claims := append(cveval.FindUnverifiedClaims(fullOwnedCorpus, projected.Headline), cveval.FindUnverifiedTechClaims(fullOwnedCorpus, projected.Headline, forbiddenTech)...); len(claims) > 0 {
		projected.Headline = sourceCV.Headline
		recordClaims(claims)
	}

	if cveval.HasPlaceholder(projected.Summary) && !cveval.HasPlaceholder(sourceCV.Summary) {
		projected.Summary = sourceCV.Summary
		placeholderReverted = true
	} else if claims := append(cveval.FindUnverifiedClaims(fullOwnedCorpus, projected.Summary), cveval.FindUnverifiedTechClaims(fullOwnedCorpus, projected.Summary, forbiddenTech)...); len(claims) > 0 {
		projected.Summary = sourceCV.Summary
		recordClaims(claims)
	}

	srcExpsByID := make(map[string]models.WorkExperience, len(sourceCV.Experiences.V))
	for i, e := range sourceCV.Experiences.V {
		id := strings.TrimSpace(e.ID)
		if id == "" {
			id = fmt.Sprintf("exp-%d", i+1)
		}
		srcExpsByID[id] = e
	}
	for i := range projected.Experiences.V {
		e := &projected.Experiences.V[i]
		eid := strings.TrimSpace(e.ID)
		if eid == "" {
			eid = fmt.Sprintf("exp-%d", i+1)
		}
		src := srcExpsByID[eid]
		entityCorpus := cveval.BuildEntityCorpus(profile, sourceCV, "experience", eid)
		for j, h := range e.Highlights {
			if cveval.HasPlaceholder(h) {
				if j < len(src.Highlights) && !cveval.HasPlaceholder(src.Highlights[j]) {
					e.Highlights[j] = src.Highlights[j]
				} else {
					e.Highlights[j] = ""
				}
				placeholderReverted = true
				continue
			}
			claims := append(cveval.FindUnverifiedClaims(entityCorpus, h), cveval.FindUnverifiedTechClaims(fullOwnedCorpus, h, forbiddenTech)...)
			if len(claims) > 0 {
				recordClaims(claims)
				if j < len(src.Highlights) {
					e.Highlights[j] = src.Highlights[j]
				} else {
					e.Highlights[j] = ""
				}
			}
		}
		e.Highlights = filterNonEmpty(e.Highlights)
	}

	srcProjsByID := make(map[string]models.ProjectItem, len(sourceCV.Projects.V))
	for i, p := range sourceCV.Projects.V {
		id := strings.TrimSpace(p.ID)
		if id == "" {
			id = fmt.Sprintf("proj-%d", i+1)
		}
		srcProjsByID[id] = p
	}
	for i := range projected.Projects.V {
		p := &projected.Projects.V[i]
		pid := strings.TrimSpace(p.ID)
		if pid == "" {
			pid = fmt.Sprintf("proj-%d", i+1)
		}
		src := srcProjsByID[pid]
		entityCorpus := cveval.BuildEntityCorpus(profile, sourceCV, "project", pid)
		if p.Overview != nil {
			if cveval.HasPlaceholder(*p.Overview) {
				p.Overview = src.Overview
				placeholderReverted = true
			} else if claims := append(cveval.FindUnverifiedClaims(entityCorpus, *p.Overview), cveval.FindUnverifiedTechClaims(fullOwnedCorpus, *p.Overview, forbiddenTech)...); len(claims) > 0 {
				recordClaims(claims)
				p.Overview = src.Overview
			}
		}
		for j, h := range p.Highlights {
			if cveval.HasPlaceholder(h) {
				if j < len(src.Highlights) && !cveval.HasPlaceholder(src.Highlights[j]) {
					p.Highlights[j] = src.Highlights[j]
				} else {
					p.Highlights[j] = ""
				}
				placeholderReverted = true
				continue
			}
			claims := append(cveval.FindUnverifiedClaims(entityCorpus, h), cveval.FindUnverifiedTechClaims(fullOwnedCorpus, h, forbiddenTech)...)
			if len(claims) > 0 {
				recordClaims(claims)
				if j < len(src.Highlights) {
					p.Highlights[j] = src.Highlights[j]
				} else {
					p.Highlights[j] = ""
				}
			}
		}
		p.Highlights = filterNonEmpty(p.Highlights)
	}

	if unverified == nil {
		unverified = []string{}
	}
	report.UnverifiedClaims = unverified
	report.Verified = !placeholderReverted && len(report.UnverifiedClaims) == 0 && len(report.DroppedUnknownIDs) == 0
}

func applyATSRegressionGuard(
	profile *models.CandidateProfile,
	sourceCV *models.CVDocument,
	projected *models.CVDocument,
	vacSnap ats.VacancySnapshot,
	atsBefore ats.MatchResult,
) ats.MatchResult {
	atsAfter := ats.ScoreMatch(cvDocumentToSnapshot(projected, profile, nil), vacSnap)
	if atsAfter.Score >= atsBefore.Score {
		return atsAfter
	}
	// Keep reordered owned skills while falling back prose/bullets if tailoring lowered the ATS score.
	fallback := *projected
	fallback.Headline = sourceCV.Headline
	fallback.Summary = sourceCV.Summary
	fallback.Experiences = sourceCV.Experiences
	fallback.Projects = sourceCV.Projects
	fallbackATS := ats.ScoreMatch(cvDocumentToSnapshot(&fallback, profile, nil), vacSnap)
	if fallbackATS.Score >= atsAfter.Score {
		*projected = fallback
		return fallbackATS
	}
	return atsAfter
}

func filterNonEmpty(items []string) []string {
	out := make([]string, 0, len(items))
	for _, s := range items {
		if t := strings.TrimSpace(s); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func resolveTailorSourceCV(ctx context.Context, user *models.User, sourceCVID int64) (*models.CVDocument, error) {
	var (
		doc *models.CVDocument
		err error
	)
	if sourceCVID > 0 {
		found, fErr := FindOwnedCVDocument(ctx, user, sourceCVID)
		if fErr != nil {
			return nil, fErr
		}
		doc = &found
	} else {
		doc, err = findPrimaryCVDocument(ctx, user.ID)
		if err != nil {
			return nil, err
		}
	}
	if doc == nil {
		return nil, ErrTailorSourceRequired
	}
	if doc.Kind != models.CVKindBase {
		return nil, ErrTailorSourceMustBeBase
	}
	return doc, nil
}

func upsertTailoredCVDocumentTx(
	tx context.Context,
	userID int64,
	sourceCV *models.CVDocument,
	vacancy *models.Vacancy,
	projected models.CVDocument,
	reportSnap models.TailorReportSnapshot,
) (models.CVDocument, bool, error) {
	existing, err := model.Query[models.CVDocument]().
		WhereEq("user_id", userID).
		WhereEq("target_vacancy_id", vacancy.ID).
		WhereEq("kind", models.CVKindTailored).
		WhereNull("archived_at").
		LockForUpdate().
		First(tx)
	if err != nil && !db.IsNotFound(err) {
		return models.CVDocument{}, false, fmt.Errorf("lookup existing tailored cv: %w", err)
	}

	vacID := vacancy.ID
	vacTitle := trimPipelineRunes(vacancy.Title, 255)
	vacCompany := trimPipelineRunes(vacancy.Company, 255)
	srcID := sourceCV.ID
	srcVer := sourceCV.Version
	now := date.Now(tx).UTC()
	reportJSON := db.NewJSON(reportSnap)
	title := trimPipelineRunes(fmt.Sprintf("%s @ %s", vacancy.Title, vacancy.Company), 255)

	if err == nil {
		// Preserve user customizations on the existing tailored CV when refreshing.
		templateID := cmp.Or(existing.TemplateID, sourceCV.TemplateID, models.TemplateClassicATS)
		contactOverride := existing.ContactOverride
		if contactOverride == nil {
			contactOverride = sourceCV.ContactOverride
		}
		values := db.Values{
			"title":                title,
			"target_role":          vacTitle,
			"target_vacancy_title": vacTitle,
			"target_company":       vacCompany,
			"source_cv_id":         srcID,
			"source_cv_version":    srcVer,
			"tailored_at":          now,
			"last_tailor_report":   reportJSON,
			"template_id":          templateID,
			"headline":             projected.Headline,
			"summary":              projected.Summary,
			"skills":               projected.Skills,
			"hard_skills":          projected.HardSkills,
			"soft_skills":          projected.SoftSkills,
			"experiences":          projected.Experiences,
			"projects":             projected.Projects,
			"organizations":        projected.Organizations,
			"education":            projected.Education,
			"certifications":       projected.Certifications,
			"contact_override":     contactOverride,
			"version":              existing.Version + 1,
		}
		if updErr := model.Update(tx, &existing, values); updErr != nil {
			return models.CVDocument{}, false, fmt.Errorf("update tailored cv: %w", updErr)
		}
		if linkErr := linkTailoredCVToPreApplyPipelineTx(tx, userID, vacancy.ID, existing.ID, reportSnap.ATSAfterScore); linkErr != nil {
			return models.CVDocument{}, false, linkErr
		}
		return existing, true, nil
	}

	doc := models.CVDocument{
		UserID:                 userID,
		Kind:                   models.CVKindTailored,
		Title:                  title,
		TargetRole:             vacTitle,
		Seniority:              sourceCV.Seniority,
		SalaryMinOverride:      sourceCV.SalaryMinOverride,
		WorkplaceTypesOverride: sourceCV.WorkplaceTypesOverride,
		IsPrimary:              false,
		IncludeInMatching:      false,
		TemplateID:             cmp.Or(sourceCV.TemplateID, models.TemplateClassicATS),
		ContactOverride:        sourceCV.ContactOverride,
		TargetVacancyID:        &vacID,
		TargetVacancyTitle:     &vacTitle,
		TargetCompany:          &vacCompany,
		SourceCVID:             &srcID,
		SourceCVVersion:        &srcVer,
		TailoredAt:             &now,
		LastTailorReport:       &reportJSON,
		Version:                1,
		Headline:               projected.Headline,
		Summary:                projected.Summary,
		Skills:                 projected.Skills,
		HardSkills:             projected.HardSkills,
		SoftSkills:             projected.SoftSkills,
		Experiences:            projected.Experiences,
		Projects:               projected.Projects,
		Organizations:          projected.Organizations,
		Education:              projected.Education,
		Certifications:         projected.Certifications,
	}
	if createErr := model.Create(tx, &doc); createErr != nil {
		return models.CVDocument{}, false, fmt.Errorf("create tailored cv: %w", createErr)
	}
	if linkErr := linkTailoredCVToPreApplyPipelineTx(tx, userID, vacancy.ID, doc.ID, reportSnap.ATSAfterScore); linkErr != nil {
		return models.CVDocument{}, false, linkErr
	}
	return doc, false, nil
}

func linkTailoredCVToPreApplyPipelineTx(tx context.Context, userID, vacancyID, tailoredDocID int64, atsScore int) error {
	item, err := model.Query[models.PipelineItem]().
		WhereEq("user_id", userID).
		WhereEq("vacancy_id", vacancyID).
		WhereNull("applied_cv_snapshot_id").
		LockForUpdate().
		First(tx)
	if db.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("lookup pre-apply pipeline item for tailored cv: %w", err)
	}
	if !models.IsPreApplyStage(item.Stage) {
		return nil
	}
	if updErr := model.Update(tx, &item, db.Values{
		"cv_document_id": tailoredDocID,
		"ats_score":      atsScore,
	}); updErr != nil {
		return fmt.Errorf("link tailored cv to pipeline item: %w", updErr)
	}
	return nil
}
