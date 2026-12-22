package actions

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/app/ai"
	"app/app/ats"
	"app/app/billing"
	"app/models"
	"app/services"
)

const MinTailorCreditsMicroUSD int64 = 25_000

var (
	ErrTailorSourceRequired   = errors.New("a base CV is required before tailoring")
	ErrTailorSourceMustBeBase = errors.New("only a base Role CV can be used as the tailoring source")
)

type TailorCVInput struct {
	VacancyID          int64
	SourceCVID         int64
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

	vacSnap := vacancyToSnapshot(&vacancy)
	atsBefore := ats.ScoreMatch(cvDocumentToSnapshot(sourceCV, nil), vacSnap)
	contextBudget := ai.EffectiveContextTokens(pricing.MaxContextTokens, ent.MaxContextTokens)
	systemPrompt, userPrompt := ai.ShapeTailorPrompt(profile, sourceCV, &vacancy, ai.ATSBaseline{
		Score:           atsBefore.Score,
		MatchedKeywords: atsBefore.MatchedKeywords,
		MissingKeywords: atsBefore.MissingKeywords,
	}, input.CustomInstructions, contextBudget)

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

	refID := cmp.Or(strings.TrimSpace(input.IdempotencyKey), fmt.Sprintf("tailor_%d_%d_%d", user.ID, vacancy.ID, time.Now().UnixNano()))
	hold, err := billing.ReserveCredits(ctx, billing.ReserveInput{
		UserID:         user.ID,
		ReferenceType:  "cv_tailor",
		ReferenceID:    refID,
		AmountMicroUSD: holdMicroUSD,
		TTL:            5 * time.Minute,
	})
	if err != nil {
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
		savedDoc, updated, upErr = upsertTailoredCVDocumentTx(tx, user.ID, sourceCV, &vacancy, projected)
		return upErr
	})
	if txErr != nil {
		_, _ = billing.RefundHold(detached, hold.ID, models.HoldStatusRefunded)
		return nil, fmt.Errorf("finalize tailored cv: %w", txErr)
	}

	atsAfter := ats.ScoreMatch(cvDocumentToSnapshot(&savedDoc, nil), vacSnap)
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
	pricing models.AIModelPricing,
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
	atsBefore := ats.ScoreMatch(cvDocumentToSnapshot(sourceCV, nil), vacSnap)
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
	var (
		savedDoc models.CVDocument
		updated  bool
	)
	if txErr := db.TransactionWithAttempts(ctx, 3, func(tx context.Context) error {
		var upErr error
		savedDoc, updated, upErr = upsertTailoredCVDocumentTx(tx, user.ID, sourceCV, vacancy, projected)
		return upErr
	}); txErr != nil {
		return nil, fmt.Errorf("persist tailored cv: %w", txErr)
	}

	atsAfter := ats.ScoreMatch(cvDocumentToSnapshot(&savedDoc, nil), vacSnap)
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
	return doc, false, nil
}
