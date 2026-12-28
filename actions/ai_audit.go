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

var (
	ErrAuditInProgress              = errors.New("a CV audit with this idempotency key is already running")
	ErrAuditModelNotFound           = errors.New("AI_MODEL is not configured")
	ErrAuditKeyConflict             = errors.New("idempotency key was already used for a different audit target")
	ErrAuditEmptyCV                 = errors.New("cv has no content to audit")
	ErrTailoredAuditVacancyMismatch = errors.New("tailored CV can only be audited against its target vacancy")
)

type InsufficientAuditCreditsError struct {
	RequiredMicroUSD  int64
	AvailableMicroUSD int64
}

func (e *InsufficientAuditCreditsError) Error() string {
	return billing.ErrInsufficientCredits.Error()
}

func (e *InsufficientAuditCreditsError) Unwrap() error {
	return billing.ErrInsufficientCredits
}

type CVAuditView struct {
	models.CVAudit
	CurrentCVVersion *int   `json:"current_cv_version,omitempty"`
	CVKind           string `json:"cv_kind,omitempty"`
	SourceCVID       *int64 `json:"source_cv_id,omitempty"`
	IsStale          bool   `json:"is_stale"`
	CanApply         bool   `json:"can_apply"`
	IsVacancyActive  *bool  `json:"is_vacancy_active,omitempty"`
}

type CVAuditDashboardMeta struct {
	Tier             string `json:"tier"`
	EstimatedCredits int64  `json:"estimated_credits"`
	AvailableCredits int64  `json:"available_credits"`
	AIConfigured     bool   `json:"ai_configured"`
}

type CVAuditDashboard struct {
	Audits []CVAuditView        `json:"audits"`
	Meta   CVAuditDashboardMeta `json:"meta"`
}

type CVAuditExecution struct {
	Audit        *CVAuditView      `json:"audit"`
	Subscription *SubscriptionView `json:"subscription"`
	Wallet       *WalletView       `json:"wallet"`
	Replayed     bool              `json:"-"`
}

func SelectAuditModel(ctx context.Context, planSlug string) (models.AIModelConfig, error) {
	desiredTier := models.AITierStandard
	if planSlug == models.PlanSlugPro {
		desiredTier = models.AITierDeep
	}

	aiCfg := services.From(ctx).AI
	envModel := strings.TrimSpace(aiCfg.Model)
	if desiredTier == models.AITierDeep {
		envModel = cmp.Or(strings.TrimSpace(aiCfg.DeepModel), envModel)
	}
	if envModel == "" {
		return models.AIModelConfig{}, ErrAuditModelNotFound
	}

	pricing := models.AIModelConfig{
		ModelID:                  envModel,
		Tier:                     desiredTier,
		InputMicroUSDPer1M:       aiCfg.StandardInputMicroUSDPer1M,
		CachedInputMicroUSDPer1M: aiCfg.StandardInputMicroUSDPer1M / 2,
		OutputMicroUSDPer1M:      aiCfg.StandardOutputMicroUSDPer1M,
		MaxContextTokens:         128000,
		MaxOutputTokens:          1500,
		MarkupBps:                2500,
		SupportsJSONSchema:       true,
	}
	if desiredTier == models.AITierDeep {
		pricing.InputMicroUSDPer1M = aiCfg.DeepInputMicroUSDPer1M
		pricing.CachedInputMicroUSDPer1M = aiCfg.DeepInputMicroUSDPer1M / 2
		pricing.OutputMicroUSDPer1M = aiCfg.DeepOutputMicroUSDPer1M
		pricing.MaxContextTokens = 200000
		pricing.MaxOutputTokens = 2000
	}
	if !ai.IsOpenRouterURL(aiCfg.BaseURL) {
		pricing.SupportsJSONSchema = strings.Contains(strings.ToLower(aiCfg.BaseURL), "api.openai.com")
	}
	return pricing, nil
}

func LoadCVAuditDashboard(ctx context.Context, user *models.User) (*CVAuditDashboard, error) {
	return LoadCVAuditDashboardFiltered(ctx, user, 0, 0)
}

func LoadCVAuditDashboardFiltered(ctx context.Context, user *models.User, cvDocumentID, vacancyID int64) (*CVAuditDashboard, error) {
	q := model.Query[models.CVAudit]().
		WhereEq("user_id", user.ID)
	if cvDocumentID > 0 {
		q = q.WhereEq("cv_document_id", cvDocumentID)
	}
	if vacancyID > 0 {
		q = q.WhereEq("vacancy_id", vacancyID)
	}
	audits, err := q.OrderByDesc("id").Limit(20).Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load cv audits: %w", err)
	}

	views := buildCVAuditViews(ctx, user.ID, audits)

	_, walletView, err := LoadBillingSnapshot(ctx, user.ID)
	if err != nil {
		return nil, err
	}

	planSlug := models.PlanSlugFree
	if ent, entErr := ResolveEntitlements(ctx, user.ID); entErr == nil {
		planSlug = ent.EffectivePlanSlug
	}
	var availCredits int64
	if walletView != nil {
		availCredits = walletView.AvailableCredits
	}

	tier := models.AITierStandard
	var estCredits int64 = 5
	if pricing, pErr := SelectAuditModel(ctx, planSlug); pErr == nil {
		tier = pricing.Tier
		estMicro := ai.EstimateMaxCostMicroUSD(pricing, 3200)
		estCredits = max(1, (estMicro+models.MicroUSDPerCredit-1)/models.MicroUSDPerCredit)
	}

	configured := strings.TrimSpace(services.From(ctx).AI.APIKey) != ""

	return &CVAuditDashboard{
		Audits: views,
		Meta: CVAuditDashboardMeta{
			Tier:             tier,
			EstimatedCredits: estCredits,
			AvailableCredits: availCredits,
			AIConfigured:     configured,
		},
	}, nil
}

func LoadCVAuditView(ctx context.Context, user *models.User, auditID int64) (*CVAuditView, error) {
	audit, err := model.Query[models.CVAudit]().
		WhereEq("id", auditID).
		WhereEq("user_id", user.ID).
		First(ctx)
	if err != nil {
		return nil, err
	}
	views := buildCVAuditViews(ctx, user.ID, []models.CVAudit{audit})
	return &views[0], nil
}

func buildCVAuditViews(ctx context.Context, userID int64, audits []models.CVAudit) []CVAuditView {
	views := make([]CVAuditView, len(audits))
	if len(audits) == 0 {
		return views
	}

	maxBaseCVs := 1
	if ent, err := ResolveEntitlements(ctx, userID); err == nil {
		maxBaseCVs = ent.MaxBaseCVs
	}
	docs, _ := model.Query[models.CVDocument]().
		WhereEq("user_id", userID).
		WhereNull("archived_at").
		OrderByDesc("is_primary").
		OrderBy("kind").
		OrderBy("id").
		Get(ctx)
	roIDs := computeReadOnlyBaseCVIDs(docs, maxBaseCVs)
	docsByID := make(map[int64]models.CVDocument, len(docs))
	for i := range docs {
		if _, ro := roIDs[docs[i].ID]; ro {
			docs[i].IsReadOnly = true
		}
		docsByID[docs[i].ID] = docs[i]
	}

	vacIDs := make([]int64, 0, len(audits))
	seenVac := make(map[int64]struct{})
	for _, a := range audits {
		if a.VacancyID != nil && *a.VacancyID > 0 {
			if _, ok := seenVac[*a.VacancyID]; !ok {
				seenVac[*a.VacancyID] = struct{}{}
				vacIDs = append(vacIDs, *a.VacancyID)
			}
		}
	}
	vacsByID := make(map[int64]models.Vacancy, len(vacIDs))
	if len(vacIDs) > 0 {
		if vacs, err := model.Query[models.Vacancy]().WhereIn("id", vacIDs).Get(ctx); err == nil {
			for _, v := range vacs {
				vacsByID[v.ID] = v
			}
		}
	}

	for i, a := range audits {
		view := CVAuditView{CVAudit: a}
		if a.CVDocumentID != nil && *a.CVDocumentID > 0 {
			if doc, ok := docsByID[*a.CVDocumentID]; ok {
				curVer := doc.Version
				view.CurrentCVVersion = &curVer
				view.CVKind = doc.Kind
				view.SourceCVID = doc.SourceCVID
				view.CanApply = !doc.IsReadOnly
				if view.CVTitle == nil || strings.TrimSpace(*view.CVTitle) == "" {
					title := cmp.Or(doc.Title, doc.TargetRole)
					if title != "" {
						view.CVTitle = &title
					}
				}
				if a.CVVersion != nil {
					effectiveVer := *a.CVVersion
					if a.AppliedCVVersion != nil && *a.AppliedCVVersion > effectiveVer {
						effectiveVer = *a.AppliedCVVersion
					}
					if doc.Version > effectiveVer {
						view.IsStale = true
					}
				}
			}
		}
		if a.VacancyID != nil && *a.VacancyID > 0 {
			if v, ok := vacsByID[*a.VacancyID]; ok {
				active := v.IsActive
				view.IsVacancyActive = &active
				if view.VacancyTitle == nil || strings.TrimSpace(*view.VacancyTitle) == "" {
					t := v.Title
					view.VacancyTitle = &t
				}
				if view.VacancyCompany == nil || strings.TrimSpace(*view.VacancyCompany) == "" {
					c := v.Company
					view.VacancyCompany = &c
				}
			} else {
				inactive := false
				view.IsVacancyActive = &inactive
			}
		}
		views[i] = view
	}
	return views
}

func ExecuteCVAudit(ctx context.Context, user *models.User, vacancyID int64, rawIdempotencyKey string) (*CVAuditExecution, error) {
	return ExecuteCVAuditForDocument(ctx, user, vacancyID, 0, rawIdempotencyKey)
}

func ExecuteCVAuditForDocument(ctx context.Context, user *models.User, vacancyID int64, cvDocumentID int64, rawIdempotencyKey string) (*CVAuditExecution, error) {
	key := strings.TrimSpace(rawIdempotencyKey)
	if key != "" {
		existing, findErr := model.Query[models.CVAudit]().
			WhereEq("user_id", user.ID).
			WhereEq("idempotency_key", key).
			First(ctx)
		if findErr == nil {
			sameVac := (existing.VacancyID == nil && vacancyID == 0) || (existing.VacancyID != nil && *existing.VacancyID == vacancyID)
			expectedCVID := cvDocumentID
			if expectedCVID == 0 {
				if primary, pErr := findPrimaryCVDocument(ctx, user.ID); pErr == nil && primary != nil {
					expectedCVID = primary.ID
				}
			}
			sameCV := (expectedCVID == 0 && existing.CVDocumentID == nil) || (existing.CVDocumentID != nil && *existing.CVDocumentID == expectedCVID)
			if !sameVac || !sameCV {
				return nil, ErrAuditKeyConflict
			}
			subView, walletView, snapErr := LoadBillingSnapshot(ctx, user.ID)
			if snapErr != nil {
				return nil, snapErr
			}
			views := buildCVAuditViews(ctx, user.ID, []models.CVAudit{existing})
			return &CVAuditExecution{
				Audit:        &views[0],
				Subscription: subView,
				Wallet:       walletView,
				Replayed:     true,
			}, nil
		} else if !db.IsNotFound(findErr) {
			return nil, fmt.Errorf("lookup idempotent cv audit: %w", findErr)
		}

		activeHold, holdErr := model.Query[models.CreditHold]().
			WhereEq("user_id", user.ID).
			WhereEq("reference_type", "cv_audit").
			WhereEq("reference_id", key).
			WhereEq("status", models.HoldStatusHeld).
			First(ctx)
		if holdErr == nil && activeHold.ID > 0 && activeHold.ExpiresAt.After(date.Now(ctx).UTC()) {
			return nil, ErrAuditInProgress
		} else if holdErr != nil && !db.IsNotFound(holdErr) {
			return nil, fmt.Errorf("lookup in-flight audit hold: %w", holdErr)
		}
	}

	aiCfg := services.From(ctx).AI
	if strings.TrimSpace(aiCfg.APIKey) == "" {
		return nil, ai.ErrAINotConfigured
	}

	profile, err := GetOrBuildCandidateProfile(ctx, user)
	if err != nil {
		return nil, err
	}
	var (
		targetDoc      *models.CVDocument
		auditCVID      *int64
		auditCVVersion *int
		auditCVTitle   *string
	)
	if cvDocumentID > 0 {
		doc, docErr := FindOwnedCVDocument(ctx, user, cvDocumentID)
		if docErr != nil {
			return nil, docErr
		}
		targetDoc = &doc
		profile = hydrateProfileWithCVDocument(profile, &doc)
		docID := doc.ID
		docVer := doc.Version
		docTitle := trimPipelineRunes(cmp.Or(doc.Title, doc.TargetRole), 255)
		auditCVID = &docID
		auditCVVersion = &docVer
		if docTitle != "" {
			auditCVTitle = &docTitle
		}
	} else if primaryDoc, pErr := findPrimaryCVDocument(ctx, user.ID); pErr == nil && primaryDoc != nil {
		// Always hydrate with the primary CV so audited content matches the recorded cv_document_id.
		targetDoc = primaryDoc
		profile = hydrateProfileWithCVDocument(profile, primaryDoc)
		docID := primaryDoc.ID
		docVer := primaryDoc.Version
		docTitle := trimPipelineRunes(cmp.Or(primaryDoc.Title, primaryDoc.TargetRole), 255)
		auditCVID = &docID
		auditCVVersion = &docVer
		if docTitle != "" {
			auditCVTitle = &docTitle
		}
	}

	if targetDoc != nil && targetDoc.Kind == models.CVKindTailored && targetDoc.TargetVacancyID != nil && *targetDoc.TargetVacancyID > 0 {
		if vacancyID == 0 {
			vacancyID = *targetDoc.TargetVacancyID
		} else if vacancyID != *targetDoc.TargetVacancyID {
			return nil, ErrTailoredAuditVacancyMismatch
		}
	}

	var (
		vacancyPtr     *models.Vacancy
		vacancyIDPtr   *int64
		vacancyTitle   *string
		vacancyCompany *string
	)
	vacancySnap := ats.VacancySnapshot{}
	if vacancyID > 0 {
		v, findErr := model.Query[models.Vacancy]().
			WhereEq("id", vacancyID).
			WhereEq("is_active", true).
			First(ctx)
		if findErr != nil {
			return nil, findErr
		}
		if refreshed, ok := HydrateVacancyOnDemand(ctx, &v); ok && refreshed != nil {
			v = *refreshed
		}
		hasDesc := v.Description != nil && strings.TrimSpace(*v.Description) != ""
		hasReqs := len(v.Requirements.V) > 0
		if !hasDesc && !hasReqs {
			if v.SourceProvider == "manual" ||
				v.HydrationAttempts >= maxHydrationAttempts ||
				v.RawURL == nil ||
				strings.TrimSpace(*v.RawURL) == "" {
				return nil, ErrTailorVacancyDetailsUnavailable
			}
			return nil, ErrTailorVacancyDetailsPending
		}
		vacancyPtr = &v
		vacancyIDPtr = &v.ID
		vt := trimPipelineRunes(v.Title, 255)
		vc := trimPipelineRunes(v.Company, 255)
		vacancyTitle = &vt
		vacancyCompany = &vc
		vacancySnap = vacancyToSnapshot(&v)
	}

	_, walletView, err := LoadBillingSnapshot(ctx, user.ID)
	if err != nil {
		return nil, err
	}

	ent, err := ResolveEntitlements(ctx, user.ID)
	if err != nil {
		return nil, err
	}
	planSlug := ent.EffectivePlanSlug
	planContextTokens := ent.MaxContextTokens

	pricing, err := SelectAuditModel(ctx, planSlug)
	if err != nil {
		return nil, err
	}

	baseline := ats.ScoreMatch(profileToSnapshot(profile), vacancySnap)
	diag := cveval.AnalyzeCV(profile, targetDoc, baseline.Score, vacancyPtr != nil)
	issueSummaries := formatCVDiagnosticSummaries(diag.Issues, 8)
	contextBudget := ai.EffectiveContextTokens(pricing.MaxContextTokens, planContextTokens)
	systemPrompt, userPrompt := ai.ShapeAuditPrompt(profile, vacancyPtr, ai.ATSBaseline{
		Score:           diag.DeterministicScore,
		MatchedKeywords: baseline.MatchedKeywords,
		MissingKeywords: baseline.MissingKeywords,
		DetectedIssues:  issueSummaries,
	}, contextBudget)
	holdMicroUSD := ai.EstimateMaxCostMicroUSD(pricing, len(systemPrompt)+len(userPrompt))

	var availMicro int64
	if walletView != nil {
		availMicro = walletView.AvailableMicroUSD
	}
	if availMicro < holdMicroUSD {
		return nil, &InsufficientAuditCreditsError{
			RequiredMicroUSD:  holdMicroUSD,
			AvailableMicroUSD: availMicro,
		}
	}

	if isAuditableCVEmpty(profile, targetDoc) {
		return nil, ErrAuditEmptyCV
	}

	refID := cmp.Or(key, fmt.Sprintf("audit_%d_%d", user.ID, date.Now(ctx).UnixNano()))
	hold, err := billing.ReserveCredits(ctx, billing.ReserveInput{
		UserID:         user.ID,
		ReferenceType:  "cv_audit",
		ReferenceID:    refID,
		AmountMicroUSD: holdMicroUSD,
		TTL:            10 * time.Minute,
	})
	if err != nil {
		if db.IsUniqueViolation(err) {
			return nil, ErrAuditInProgress
		}
		if errors.Is(err, billing.ErrInsufficientCredits) {
			return nil, &InsufficientAuditCreditsError{
				RequiredMicroUSD:  holdMicroUSD,
				AvailableMicroUSD: availMicro,
			}
		}
		return nil, err
	}

	result, err := ai.CompleteAuditJSON(ctx, aiCfg, pricing, systemPrompt, userPrompt)

	// Detach settlement and refund from request cancellation so Postgres never leaks an open hold.
	detached, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()

	if err != nil {
		_, _ = billing.RefundHold(detached, hold.ID, models.HoldStatusRefunded)
		return nil, err
	}

	result.Audit.MissingKeywords = cveval.SanitizeSkillTerms(result.Audit.MissingKeywords, 8)
	ai.VerifyAuditRewrites(profile, &result.Audit)
	allMissingKW := append(slices.Clone(baseline.MissingKeywords), result.Audit.MissingKeywords...)
	keptRewrites, _ := cveval.FinalizeAuditRewrites(profile, targetDoc, baseline.MatchedKeywords, allMissingKW, result.Audit.BulletRewrites)
	result.Audit.BulletRewrites = keptRewrites

	scoreMode := "general_cv"
	if vacancyPtr != nil {
		scoreMode = "vacancy_match"
	}
	finalScore, semScore, _ := cveval.ComputeHybridScoreCalibrated(
		scoreMode,
		diag.DeterministicScore,
		result.Audit.OverallScore,
		result.Audit.SemanticChecks,
		cveval.ScoreCalibration{
			GapsCount:          len(result.Audit.Gaps),
			MissingKeywords:    len(allMissingKW),
			UnprovenSkillCount: diag.UnprovenSkillCount,
			ATSBaselineScore:   baseline.Score,
		},
	)
	baselineScore := baseline.Score
	detScore := diag.DeterministicScore

	result.Audit.OverallScore = finalScore
	result.Audit.BaselineScore = &baselineScore
	result.Audit.ScoreMode = scoreMode
	result.Audit.RubricVersion = diag.RubricVersion
	result.Audit.DeterministicScore = &detScore
	result.Audit.SemanticScore = &semScore
	if len(issueSummaries) > 0 {
		result.Audit.DetectedIssues = issueSummaries
	}

	actualMicroUSD := ai.CalculateActualCostMicroUSD(pricing, result.Usage, hold.HeldMicroUSD)
	var keyPtr *string
	if key != "" {
		keyPtr = &key
	}

	audit := models.CVAudit{
		UserID:           user.ID,
		VacancyID:        vacancyIDPtr,
		CVDocumentID:     auditCVID,
		CVVersion:        auditCVVersion,
		CVTitle:          auditCVTitle,
		VacancyTitle:     vacancyTitle,
		VacancyCompany:   vacancyCompany,
		HoldID:           &hold.ID,
		Tier:             pricing.Tier,
		ModelUsed:        result.ModelUsed,
		IdempotencyKey:   keyPtr,
		Result:           db.NewJSON(result.Audit),
		PromptTokens:     result.Usage.PromptTokens,
		CompletionTokens: result.Usage.CompletionTokens,
		CachedTokens:     result.Usage.CachedTokens,
		CostMicroUSD:     actualMicroUSD,
	}

	txErr := db.TransactionWithAttempts(detached, 3, func(tx context.Context) error {
		if _, settleErr := billing.SettleCredits(tx, billing.SettleInput{
			HoldID:         hold.ID,
			ActualMicroUSD: actualMicroUSD,
			Metadata: map[string]any{
				"tier":              pricing.Tier,
				"model_used":        result.ModelUsed,
				"prompt_tokens":     result.Usage.PromptTokens,
				"completion_tokens": result.Usage.CompletionTokens,
			},
		}); settleErr != nil {
			return settleErr
		}

		return model.Create(tx, &audit)
	})
	if txErr != nil {
		refundCtx, refundCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer refundCancel()
		_, _ = billing.RefundHold(refundCtx, hold.ID, models.HoldStatusRefunded)
		if key != "" {
			if existing, findErr := model.Query[models.CVAudit]().
				WhereEq("user_id", user.ID).
				WhereEq("idempotency_key", key).
				First(refundCtx); findErr == nil {
				sameVac := (existing.VacancyID == nil && vacancyID == 0) || (existing.VacancyID != nil && *existing.VacancyID == vacancyID)
				sameCV := (existing.CVDocumentID == nil && cvDocumentID == 0) || (existing.CVDocumentID != nil && *existing.CVDocumentID == cvDocumentID) || (cvDocumentID == 0 && existing.CVDocumentID != nil && auditCVID != nil && *existing.CVDocumentID == *auditCVID)
				if !sameVac || !sameCV {
					return nil, ErrAuditKeyConflict
				}
				nextSub, nextWallet, _ := LoadBillingSnapshot(refundCtx, user.ID)
				views := buildCVAuditViews(refundCtx, user.ID, []models.CVAudit{existing})
				return &CVAuditExecution{
					Audit:        &views[0],
					Subscription: nextSub,
					Wallet:       nextWallet,
					Replayed:     true,
				}, nil
			}
		}
		return nil, fmt.Errorf("finalize cv audit: %w", txErr)
	}

	nextSub, nextWallet, snapErr := LoadBillingSnapshot(detached, user.ID)
	if snapErr != nil {
		return nil, snapErr
	}
	views := buildCVAuditViews(detached, user.ID, []models.CVAudit{audit})

	return &CVAuditExecution{
		Audit:        &views[0],
		Subscription: nextSub,
		Wallet:       nextWallet,
		Replayed:     false,
	}, nil
}

func isAuditableCVEmpty(profile *models.CandidateProfile, doc *models.CVDocument) bool {
	if doc != nil {
		return strings.TrimSpace(doc.Headline) == "" &&
			strings.TrimSpace(doc.Summary) == "" &&
			len(doc.Skills.V) == 0 &&
			len(doc.HardSkills.V) == 0 &&
			len(doc.SoftSkills.V) == 0 &&
			len(doc.Experiences.V) == 0 &&
			len(doc.Projects.V) == 0 &&
			len(doc.Organizations.V) == 0 &&
			len(doc.Education.V) == 0 &&
			len(doc.Certifications.V) == 0
	}
	if profile == nil {
		return true
	}
	return strings.TrimSpace(profile.Headline) == "" &&
		strings.TrimSpace(profile.Summary) == "" &&
		len(profile.Skills.V) == 0 &&
		len(profile.HardSkills.V) == 0 &&
		len(profile.SoftSkills.V) == 0 &&
		len(profile.Experiences.V) == 0 &&
		len(profile.Projects.V) == 0 &&
		len(profile.Organizations.V) == 0 &&
		len(profile.Education.V) == 0 &&
		len(profile.Certifications.V) == 0
}

func formatCVDiagnosticSummaries(issues []cveval.Issue, limit int) []string {
	if len(issues) == 0 || limit <= 0 {
		return nil
	}
	out := make([]string, 0, min(len(issues), limit))
	for _, iss := range issues {
		if len(out) >= limit {
			break
		}
		out = append(out, fmt.Sprintf("%s: %s", iss.Code, iss.Detail))
	}
	return out
}
