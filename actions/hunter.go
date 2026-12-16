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
	"app/app/billing"
	"app/app/scraper"
	"app/models"
	"app/services"
)

var ErrHunterInProgress = errors.New("a hunter discovery stream is already running")

type HunterExecutionOutcome struct {
	Message      *models.HunterMessage `json:"message"`
	Session      *models.HunterSession `json:"session"`
	Subscription *SubscriptionView     `json:"subscription"`
	Wallet       *WalletView           `json:"wallet"`
	Mutated      []string              `json:"mutated,omitempty"`
	Replayed     bool                  `json:"-"`
}

type HunterFocusInput struct {
	PipelineItemID int64
	VacancyID      int64
}

type PreparedHunterExecution struct {
	User           *models.User
	Session        models.HunterSession
	Prompt         string
	IdempotencyKey string
	Attachment     *ai.HunterAttachment
	Profile        *models.CandidateProfile
	Focus          *ai.HunterFocusContext
	History        []models.HunterMessage
	Pricing        models.AIModelPricing
	Hold           *models.CreditHold
	PlanContextMax int
	ReplayOutcome  *HunterExecutionOutcome
}

type HunterStreamCallbacks struct {
	OnStep  func(models.HunterStatusStep) error
	OnJobs  func([]models.Vacancy) error
	OnDelta func(string) error
}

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
	title := cmp.Or(strings.TrimSpace(rawTitle), "New Hunt")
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

func PrepareHunterExecution(
	ctx context.Context,
	user *models.User,
	sessionID int64,
	rawPrompt string,
	rawIdempotencyKey string,
	attachment *ai.HunterAttachment,
) (*PreparedHunterExecution, error) {
	return PrepareHunterExecutionWithFocus(
		ctx,
		user,
		sessionID,
		rawPrompt,
		rawIdempotencyKey,
		attachment,
		HunterFocusInput{},
	)
}

func PrepareHunterExecutionWithFocus(
	ctx context.Context,
	user *models.User,
	sessionID int64,
	rawPrompt string,
	rawIdempotencyKey string,
	attachment *ai.HunterAttachment,
	focusInput HunterFocusInput,
) (*PreparedHunterExecution, error) {
	prompt := strings.TrimSpace(rawPrompt)
	if prompt == "" && attachment != nil {
		prompt = "Extract my attached CV and update my CV Studio profile"
	}
	var (
		session models.HunterSession
		err     error
	)

	if sessionID > 0 {
		session, err = FindOwnedHunterSession(ctx, user.ID, sessionID)
		if err != nil {
			return nil, err
		}
	} else {
		sessions, listErr := ListHunterSessions(ctx, user)
		if listErr != nil {
			return nil, listErr
		}
		if len(sessions) > 0 {
			session = sessions[0]
		} else {
			created, createErr := CreateHunterSession(ctx, user, "New Hunt")
			if createErr != nil {
				return nil, createErr
			}
			session = *created
		}
	}

	key := strings.TrimSpace(rawIdempotencyKey)
	if key != "" {
		existing, findErr := model.Query[models.HunterMessage]().
			WhereEq("session_id", session.ID).
			WhereEq("idempotency_key", key).
			First(ctx)
		if findErr == nil {
			subView, walletView, snapErr := LoadBillingSnapshot(ctx, user.ID)
			if snapErr != nil {
				return nil, snapErr
			}
			return &PreparedHunterExecution{
				ReplayOutcome: &HunterExecutionOutcome{
					Message:      &existing,
					Session:      &session,
					Subscription: subView,
					Wallet:       walletView,
					Replayed:     true,
				},
			}, nil
		} else if !db.IsNotFound(findErr) {
			return nil, fmt.Errorf("lookup idempotent hunter message: %w", findErr)
		}
	}

	// Enforce 1 active stream per user to prevent parallel double-spend or overlapping writes.
	activeHold, holdErr := model.Query[models.CreditHold]().
		WhereEq("user_id", user.ID).
		WhereEq("reference_type", "hunter_prompt").
		WhereEq("status", models.HoldStatusHeld).
		First(ctx)
	if holdErr == nil && activeHold.ID > 0 && activeHold.ExpiresAt.After(date.Now(ctx).UTC()) {
		return nil, ErrHunterInProgress
	} else if holdErr != nil && !db.IsNotFound(holdErr) {
		return nil, fmt.Errorf("check active hunter hold: %w", holdErr)
	}

	if strings.TrimSpace(services.From(ctx).AI.APIKey) == "" {
		return nil, ai.ErrAINotConfigured
	}

	profile, err := GetOrBuildCandidateProfile(ctx, user)
	if err != nil {
		return nil, err
	}

	focus := resolveHunterFocusContext(ctx, user.ID, focusInput)

	history, err := ListHunterMessages(ctx, user, session.ID)
	if err != nil {
		return nil, err
	}

	subView, walletView, err := LoadBillingSnapshot(ctx, user.ID)
	if err != nil {
		return nil, err
	}

	planSlug := models.PlanSlugFree
	planContextTokens := 16000
	if subView != nil {
		if subView.PlanSlug != "" {
			planSlug = subView.PlanSlug
		}
		if subView.MaxContextTokens > 0 {
			planContextTokens = subView.MaxContextTokens
		}
	}

	pricing, err := SelectAuditModel(ctx, planSlug)
	if err != nil {
		return nil, err
	}

	budget := ai.EffectiveContextTokens(pricing.MaxContextTokens, planContextTokens)
	_, estChars := ai.ShapeHunterMessages(history, profile, prompt, nil, budget)
	if attachment != nil {
		estChars += min(len(attachment.Data)/8, 12000)
	}
	holdMicroUSD := ai.EstimateMaxCostMicroUSD(pricing, estChars+1200)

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

	refID := cmp.Or(key, fmt.Sprintf("hunt_%d_%d", user.ID, date.Now(ctx).UnixNano()))
	hold, err := billing.ReserveCredits(ctx, billing.ReserveInput{
		UserID:         user.ID,
		ReferenceType:  "hunter_prompt",
		ReferenceID:    refID,
		AmountMicroUSD: holdMicroUSD,
		TTL:            5 * time.Minute,
	})
	if err != nil {
		if errors.Is(err, billing.ErrInsufficientCredits) {
			return nil, &InsufficientAuditCreditsError{
				RequiredMicroUSD:  holdMicroUSD,
				AvailableMicroUSD: availMicro,
			}
		}
		return nil, err
	}

	return &PreparedHunterExecution{
		User:           user,
		Session:        session,
		Prompt:         prompt,
		IdempotencyKey: key,
		Attachment:     attachment,
		Profile:        profile,
		Focus:          focus,
		History:        history,
		Pricing:        pricing,
		Hold:           hold,
		PlanContextMax: budget,
	}, nil
}

func resolveHunterFocusContext(ctx context.Context, userID int64, input HunterFocusInput) *ai.HunterFocusContext {
	if input.PipelineItemID > 0 {
		item, err := model.Query[models.PipelineItem]().
			WhereEq("id", input.PipelineItemID).
			WhereEq("user_id", userID).
			With("vacancy").
			First(ctx)
		if err == nil {
			return &ai.HunterFocusContext{PipelineItem: &item}
		}
	}
	if input.VacancyID > 0 {
		v, err := model.Query[models.Vacancy]().
			WhereEq("id", input.VacancyID).
			WhereEq("is_active", true).
			First(ctx)
		if err == nil {
			return &ai.HunterFocusContext{Vacancy: &v}
		}
	}
	return nil
}

func RunHunterExecution(
	ctx context.Context,
	prep *PreparedHunterExecution,
	callbacks HunterStreamCallbacks,
) (*HunterExecutionOutcome, error) {
	if prep.ReplayOutcome != nil {
		return prep.ReplayOutcome, nil
	}

	aiCfg := services.From(ctx).AI
	nowMs := date.Now(ctx).UnixMilli()
	steps := make([]models.HunterStatusStep, 0, 4)

	pushStep := func(id, label, status string, meta map[string]any) error {
		step := models.HunterStatusStep{
			ID:        id,
			Label:     label,
			Status:    status,
			Timestamp: date.Now(ctx).UnixMilli(),
			Meta:      meta,
		}
		replaced := false
		for i := range steps {
			if steps[i].ID == id {
				steps[i] = step
				replaced = true
				break
			}
		}
		if !replaced {
			steps = append(steps, step)
		}
		if callbacks.OnStep != nil {
			return callbacks.OnStep(step)
		}
		return nil
	}

	if err := pushStep("step-intent", "Analyzing request and workspace context", models.HunterStepRunning, nil); err != nil {
		refundHunterHold(ctx, prep.Hold.ID)
		return nil, err
	}

	const maxToolTurns = 3
	planMessages := ai.BuildHunterPlanMessages(prep.History, prep.Profile, prep.Prompt, prep.Focus, prep.Attachment)
	state := &hunterExecState{
		vacancies: []models.Vacancy{},
		mutated:   make(map[string]bool),
	}

	var (
		totalUsage    ai.CompletionUsage
		lastModelUsed string
		directReply   string
		intentPlanned bool
	)

	for turnIdx := 0; turnIdx < maxToolTurns; turnIdx++ {
		turn, turnErr := ai.RunHunterPlanTurn(
			ctx,
			aiCfg,
			prep.Pricing,
			planMessages,
			turnIdx == 0 && prep.Attachment != nil,
		)
		if turnErr != nil {
			refundHunterHold(ctx, prep.Hold.ID)
			return nil, turnErr
		}
		if !intentPlanned {
			if err := pushStep("step-intent", "Planned career co-pilot actions", models.HunterStepCompleted, nil); err != nil {
				refundHunterHold(ctx, prep.Hold.ID)
				return nil, err
			}
			intentPlanned = true
		}

		totalUsage.PromptTokens += turn.Usage.PromptTokens
		totalUsage.CompletionTokens += turn.Usage.CompletionTokens
		totalUsage.CachedTokens += turn.Usage.CachedTokens
		totalUsage.CostUSD += turn.Usage.CostUSD
		lastModelUsed = cmp.Or(turn.ModelUsed, lastModelUsed)

		if len(turn.ToolCalls) == 0 {
			if turnIdx == 0 && ai.LooksLikeLegacyIntentJSON(turn.Content) {
				intent := ai.ParseHunterIntentArgs(turn.Content)
				if ai.HasIntentCriteria(intent) {
					if searchErr := runHunterVacancySearch(ctx, state, intent, pushStep, callbacks); searchErr != nil {
						refundHunterHold(ctx, prep.Hold.ID)
						return nil, searchErr
					}
					break
				}
			}
			if turn.Content != "" && len(state.actionSummaries) == 0 && !state.cvUpdated && len(state.vacancies) == 0 {
				directReply = turn.Content
			}
			break
		}

		toolMessages, hasReadTool, execErr := executeHunterToolCalls(ctx, prep, state, turn.ToolCalls, pushStep, callbacks)
		if execErr != nil {
			refundHunterHold(ctx, prep.Hold.ID)
			return nil, execErr
		}
		if !hasReadTool || turnIdx+1 >= maxToolTurns {
			break
		}
		planMessages = append(planMessages, turn.AssistantMessage)
		planMessages = append(planMessages, toolMessages...)
	}

	vacancies := state.vacancies
	var synthRes *ai.HunterSynthesisResult
	if directReply != "" {
		if callbacks.OnDelta != nil {
			if cbErr := callbacks.OnDelta(directReply); cbErr != nil {
				refundHunterHold(ctx, prep.Hold.ID)
				return nil, cbErr
			}
		}
		synthRes = &ai.HunterSynthesisResult{
			Content:          directReply,
			SuggestedPrompts: ai.BuildSuggestedFollowups(vacancies, false),
			ModelUsed:        lastModelUsed,
		}
	} else {
		if err := pushStep("step-synth", "Preparing career co-pilot brief", models.HunterStepRunning, nil); err != nil {
			refundHunterHold(ctx, prep.Hold.ID)
			return nil, err
		}

		messages, promptChars := ai.ShapeHunterMessagesWithActions(
			prep.History,
			prep.Profile,
			prep.Prompt,
			vacancies,
			state.cvUpdateSummary,
			state.actionSummaries,
			state.searchExecuted,
			prep.PlanContextMax,
		)
		var streamErr error
		synthRes, streamErr = ai.StreamHunterSynthesis(
			ctx,
			aiCfg,
			prep.Pricing,
			messages,
			promptChars,
			vacancies,
			callbacks.OnDelta,
		)
		if streamErr != nil && (synthRes == nil || strings.TrimSpace(synthRes.Content) == "") {
			refundHunterHold(ctx, prep.Hold.ID)
			return nil, streamErr
		}
		if !state.searchExecuted && state.mutated["pipeline"] && len(vacancies) == 0 {
			synthRes.SuggestedPrompts = []string{
				"Review my tracked applications",
				"Draft a follow-up email for my top application",
				"Find more roles matching my CV",
			}
		} else if state.cvUpdated && len(vacancies) == 0 {
			synthRes.SuggestedPrompts = ai.BuildSuggestedFollowups(vacancies, true)
		}

		_ = pushStep("step-synth", "Completed discovery brief", models.HunterStepCompleted, nil)
	}

	// Detach settlement & persistence from client cancellation so partial/completed streams never leak open holds.
	detached, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()

	totalUsage.PromptTokens += synthRes.Usage.PromptTokens
	totalUsage.CompletionTokens += synthRes.Usage.CompletionTokens
	totalUsage.CachedTokens += synthRes.Usage.CachedTokens
	totalUsage.CostUSD += synthRes.Usage.CostUSD
	actualMicroUSD := ai.CalculateActualCostMicroUSD(prep.Pricing, totalUsage, prep.Hold.HeldMicroUSD)

	var keyPtr *string
	if prep.IdempotencyKey != "" {
		keyPtr = &prep.IdempotencyKey
	}
	modelUsed := cmp.Or(synthRes.ModelUsed, lastModelUsed, prep.Pricing.ModelID)

	userContent := prep.Prompt
	if prep.Attachment != nil && strings.TrimSpace(prep.Attachment.Name) != "" {
		userContent = fmt.Sprintf("[Attached PDF: %s]\n%s", strings.TrimSpace(prep.Attachment.Name), prep.Prompt)
	}

	userMsg := models.HunterMessage{
		SessionID:        prep.Session.ID,
		Role:             models.HunterRoleUser,
		Content:          userContent,
		Steps:            db.NewJSON([]models.HunterStatusStep{}),
		Jobs:             db.NewJSON([]models.Vacancy{}),
		SuggestedPrompts: db.NewJSON([]string{}),
	}
	agentMsg := models.HunterMessage{
		SessionID:        prep.Session.ID,
		Role:             models.HunterRoleAgent,
		Content:          synthRes.Content,
		Steps:            db.NewJSON(steps),
		Jobs:             db.NewJSON(vacancies),
		SuggestedPrompts: db.NewJSON(synthRes.SuggestedPrompts),
		HoldID:           &prep.Hold.ID,
		ModelUsed:        &modelUsed,
		PromptTokens:     totalUsage.PromptTokens,
		CompletionTokens: totalUsage.CompletionTokens,
		CachedTokens:     totalUsage.CachedTokens,
		CostMicroUSD:     actualMicroUSD,
		IdempotencyKey:   keyPtr,
	}

	nextTitle := prep.Session.Title
	if strings.EqualFold(strings.TrimSpace(nextTitle), "New Hunt") || strings.TrimSpace(nextTitle) == "" {
		runes := []rune(prep.Prompt)
		if len(runes) > 36 {
			nextTitle = strings.TrimSpace(string(runes[:36])) + "..."
		} else {
			nextTitle = prep.Prompt
		}
	}
	snippet := fmt.Sprintf("Found %d active %s.", len(vacancies), pluralizeRole(len(vacancies)))
	if len(vacancies) == 0 {
		if state.mutated["pipeline"] && state.cvUpdated {
			snippet = "Updated CV Studio & Tracker."
		} else if state.mutated["pipeline"] {
			snippet = "Updated Application Tracker."
		} else if state.cvUpdated {
			snippet = "Updated CV Studio profile."
		}
	}

	mutated := make([]string, 0, len(state.mutated))
	for k := range state.mutated {
		mutated = append(mutated, k)
	}
	slices.Sort(mutated)

	if txErr := db.TransactionWithAttempts(detached, 3, func(tx context.Context) error {
		if _, settleErr := billing.SettleCredits(tx, billing.SettleInput{
			HoldID:         prep.Hold.ID,
			ActualMicroUSD: actualMicroUSD,
			Metadata: map[string]any{
				"session_id":        prep.Session.ID,
				"model_used":        modelUsed,
				"prompt_tokens":     totalUsage.PromptTokens,
				"completion_tokens": totalUsage.CompletionTokens,
				"timestamp_ms":      nowMs,
			},
		}); settleErr != nil {
			return settleErr
		}
		if err := model.Create(tx, &userMsg); err != nil {
			return err
		}
		if err := model.Create(tx, &agentMsg); err != nil {
			return err
		}
		return model.Update(tx, &prep.Session, db.Values{
			"title":            nextTitle,
			"last_snippet":     snippet,
			"jobs_found_count": prep.Session.JobsFoundCount + len(vacancies),
		})
	}); txErr != nil {
		_, _ = billing.RefundHold(detached, prep.Hold.ID, models.HoldStatusRefunded)
		return nil, fmt.Errorf("finalize hunter execution: %w", txErr)
	}

	nextSub, nextWallet, snapErr := LoadBillingSnapshot(detached, prep.User.ID)
	if snapErr != nil {
		return nil, snapErr
	}

	return &HunterExecutionOutcome{
		Message:      &agentMsg,
		Session:      &prep.Session,
		Subscription: nextSub,
		Wallet:       nextWallet,
		Mutated:      mutated,
		Replayed:     false,
	}, nil
}

func refundHunterHold(ctx context.Context, holdID int64) {
	detached, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_, _ = billing.RefundHold(detached, holdID, models.HoldStatusRefunded)
}

func searchHunterVacancies(ctx context.Context, intent ai.HunterIntent) ([]models.Vacancy, error) {
	runQuery := func(withCategory, withKeywords bool) ([]models.Vacancy, error) {
		q := model.Query[models.Vacancy]().WhereEq("is_active", true)

		if intent.WorkplaceType != "" {
			q = q.WhereEq("workplace_type", intent.WorkplaceType)
		}
		if withCategory && intent.Category != "" {
			q = q.WhereEq("category", intent.Category)
		}
		if intent.Location != "" && !strings.EqualFold(intent.Location, "remote") {
			countryCode := scraper.InferCountryCode(intent.Location)
			locPattern := "%" + intent.Location + "%"
			if countryCode != nil {
				cc := *countryCode
				q = q.WhereGroup(func(group *model.Builder[models.Vacancy]) *model.Builder[models.Vacancy] {
					group = group.WhereEq("country_code", cc).OrWhereLike("location", locPattern, false)
					if intent.WorkplaceType == "" || intent.WorkplaceType == models.WorkplaceRemote {
						group = group.OrWhereGroup(func(rem *model.Builder[models.Vacancy]) *model.Builder[models.Vacancy] {
							return rem.WhereEq("workplace_type", models.WorkplaceRemote).WhereNull("country_code")
						})
					}
					return group
				})
			} else {
				q = q.WhereLike("location", locPattern, false)
			}
		}
		if withKeywords && len(intent.Keywords) > 0 {
			kws := intent.Keywords
			q = q.WhereGroup(func(group *model.Builder[models.Vacancy]) *model.Builder[models.Vacancy] {
				for idx, kw := range kws {
					pat := "%" + kw + "%"
					if idx == 0 {
						group = group.WhereLike("title", pat, false).
							OrWhereLike("company", pat, false)
					} else {
						group = group.OrWhereLike("title", pat, false).
							OrWhereLike("company", pat, false)
					}
				}
				return group
			})
		}

		return q.OrderByDesc("is_featured").OrderByDesc("id").Limit(5).Get(ctx)
	}

	items, err := runQuery(true, true)
	if err != nil {
		return nil, fmt.Errorf("search hunter vacancies: %w", err)
	}
	if len(items) > 0 {
		return items, nil
	}

	// Broaden cleanly without category constraint, then keyword-only if strict filters match nothing.
	if intent.Category != "" {
		if relaxed, rErr := runQuery(false, true); rErr == nil && len(relaxed) > 0 {
			return relaxed, nil
		}
	}
	if intent.WorkplaceType != "" || intent.Location != "" {
		broad := ai.HunterIntent{Keywords: intent.Keywords}
		if len(broad.Keywords) > 0 {
			q := model.Query[models.Vacancy]().WhereEq("is_active", true)
			kws := broad.Keywords
			q = q.WhereGroup(func(group *model.Builder[models.Vacancy]) *model.Builder[models.Vacancy] {
				for idx, kw := range kws {
					pat := "%" + kw + "%"
					if idx == 0 {
						group = group.WhereLike("title", pat, false).OrWhereLike("company", pat, false)
					} else {
						group = group.OrWhereLike("title", pat, false).OrWhereLike("company", pat, false)
					}
				}
				return group
			})
			if fallback, fErr := q.OrderByDesc("is_featured").OrderByDesc("id").Limit(5).Get(ctx); fErr == nil && len(fallback) > 0 {
				return fallback, nil
			}
		}
	}

	return []models.Vacancy{}, nil
}

func enqueueHunterDemand(ctx context.Context, intent ai.HunterIntent) {
	query := strings.TrimSpace(strings.Join(intent.Keywords, " "))
	if query == "" {
		query = intent.Category
	}
	if query == "" {
		return
	}
	_ = RecordScrapeDemand(ctx, ScrapeDemandInput{
		Query:         query,
		Location:      intent.Location,
		CountryCode:   scraper.InferCountryCode(intent.Location),
		WorkplaceType: intent.WorkplaceType,
		Category:      intent.Category,
	})
}

func pluralizeRole(n int) string {
	if n == 1 {
		return "role"
	}
	return "roles"
}
