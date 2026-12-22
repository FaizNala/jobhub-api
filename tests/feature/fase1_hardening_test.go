package feature_test

import (
	"fmt"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/httpclienttest"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/actions"
	"app/app/billing"
	"app/database/factories"
	"app/models"
	"app/tests"
)

func TestSubscriptionExpiryDropsEntitlementsAndPreservesTopup(t *testing.T) {
	client := tests.New(t)
	_, userID := registerUserForTest(client, "expiring-pro@example.com")
	promoteUserToPro(t, client, userID, time.Now().UTC().Add(-2*time.Hour))

	if _, err := db.Table("credit_wallets").WhereEq("user_id", userID).Update(client.Context(), db.Values{
		"monthly_allowance_micro_usd": int64(2_000_000),
		"topup_balance_micro_usd":     int64(750_000),
	}); err != nil {
		t.Fatalf("seed wallet: %v", err)
	}

	ent, err := actions.ResolveEntitlements(client.Context(), userID)
	if err != nil {
		t.Fatalf("resolve entitlements: %v", err)
	}
	if ent.IsPro || ent.EffectivePlanSlug != models.PlanSlugFree || ent.MaxBaseCVs != 1 {
		t.Fatalf("expected expired Pro to downgrade to free entitlements, got %+v", ent)
	}

	expiredCount, err := billing.ExpireOverdueSubscriptions(client.Context())
	if err != nil || expiredCount != 1 {
		t.Fatalf("expected 1 expired subscription, got count=%d err=%v", expiredCount, err)
	}

	sub, err := model.Query[models.UserSubscription]().WhereEq("user_id", userID).First(client.Context())
	if err != nil || sub.Status != models.SubscriptionStatusExpired {
		t.Fatalf("expected subscription status expired, got %+v (err=%v)", sub, err)
	}
	wallet, err := model.Query[models.CreditWallet]().WhereEq("user_id", userID).First(client.Context())
	if err != nil || wallet.MonthlyAllowanceMicroUSD != 0 || wallet.TopupBalanceMicroUSD != 750_000 {
		t.Fatalf("expected monthly allowance zeroed and topup preserved, got %+v (err=%v)", wallet, err)
	}
}

func TestPipelineSnapshotFreezeDedupeUnapplyAndIDOR(t *testing.T) {
	client := tests.New(t)
	token, userID := registerUserForTest(client, "snap-owner@example.com")
	otherToken, _ := registerUserForTest(client, "snap-other@example.com")

	type docEnv struct {
		Data models.CVDocument `json:"data"`
	}
	doc := client.WithToken(token).PostJSON("/api/v1/cv/documents", map[string]any{
		"title":       "Backend CV",
		"target_role": "Go Engineer",
		"hard_skills": []string{"Go", "PostgreSQL"},
		"headline":    "Go Backend Engineer",
	}).AssertCreated().JSON[docEnv]().Data

	vac1 := client.Create(factories.Vacancy, func(v *models.Vacancy) {
		v.Title = "Go Engineer"
		v.Requirements = db.NewJSON([]string{"Go", "PostgreSQL"})
	})
	vac2 := client.Create(factories.Vacancy, func(v *models.Vacancy) {
		v.Title = "Backend Engineer"
		v.Requirements = db.NewJSON([]string{"Go", "Kubernetes"})
	})

	type pipeEnv struct {
		Data models.PipelineItem `json:"data"`
	}
	pipe1 := client.WithToken(token).PostJSON("/api/v1/pipeline", map[string]any{
		"vacancy_id":     vac1.ID,
		"cv_document_id": doc.ID,
		"stage":          models.StageShortlisted,
	}).AssertCreated().JSON[pipeEnv]().Data

	// Move to applied -> freezes snapshot and applied_ats_score.
	applied1 := client.WithToken(token).PutJSON(fmt.Sprintf("/api/v1/pipeline/%d/stage", pipe1.ID), map[string]any{
		"stage": models.StageApplied,
	}).AssertOK().JSON[pipeEnv]().Data
	if applied1.AppliedCVSnapshotID == nil || applied1.AppliedATSScore == nil {
		t.Fatalf("expected snapshot and applied_ats_score frozen on apply, got %+v", applied1)
	}
	frozenScore := *applied1.AppliedATSScore

	// Snapshot IDOR returns 404 to another user.
	client.WithToken(otherToken).GetJSON(fmt.Sprintf("/api/v1/cv/snapshots/%d", *applied1.AppliedCVSnapshotID)).AssertNotFound()
	client.WithToken(token).GetJSON(fmt.Sprintf("/api/v1/cv/snapshots/%d", *applied1.AppliedCVSnapshotID)).
		AssertOK().
		AssertJSONPath("data.title", "Backend CV")

	// Direct jump shortlisted -> interviewing on vac2 reuses the exact same deduped snapshot.
	pipe2 := client.WithToken(token).PostJSON("/api/v1/pipeline", map[string]any{
		"vacancy_id": vac2.ID,
		"stage":      models.StageShortlisted,
	}).AssertCreated().JSON[pipeEnv]().Data
	interview2 := client.WithToken(token).PutJSON(fmt.Sprintf("/api/v1/pipeline/%d/stage", pipe2.ID), map[string]any{
		"stage": models.StageInterviewing,
	}).AssertOK().JSON[pipeEnv]().Data
	if interview2.AppliedCVSnapshotID == nil || *interview2.AppliedCVSnapshotID != *applied1.AppliedCVSnapshotID {
		t.Fatalf("expected deduped snapshot reused across identical CV content, got %v vs %v", interview2.AppliedCVSnapshotID, applied1.AppliedCVSnapshotID)
	}

	// Mutating the CV later must NOT overwrite applied_ats_score or refreshed score on applied items.
	client.WithToken(token).PutJSON(fmt.Sprintf("/api/v1/cv/documents/%d", doc.ID), map[string]any{
		"hard_skills": []string{"Cooking"},
		"headline":    "Chef",
	}).AssertOK()

	reloaded1 := client.WithToken(token).GetJSON(fmt.Sprintf("/api/v1/pipeline/%d", pipe1.ID)).
		AssertOK().JSON[pipeEnv]().Data
	if reloaded1.AppliedATSScore == nil || *reloaded1.AppliedATSScore != frozenScore || reloaded1.ATSScore == nil || *reloaded1.ATSScore != frozenScore {
		t.Fatalf("expected frozen applied score %d preserved after CV edit, got %+v", frozenScore, reloaded1)
	}

	// Un-apply clears snapshot freeze and refreshes live ATS score.
	unapplied := client.WithToken(token).PutJSON(fmt.Sprintf("/api/v1/pipeline/%d/stage", pipe1.ID), map[string]any{
		"stage": models.StageShortlisted,
	}).AssertOK().JSON[pipeEnv]().Data
	if unapplied.AppliedCVSnapshotID != nil || unapplied.AppliedATSScore != nil {
		t.Fatalf("expected snapshot cleared on un-apply, got %+v", unapplied)
	}

	_ = userID
}

func TestCreditHoldExpandUniqueActiveHunterAndSettleOnDisconnect(t *testing.T) {
	client := tests.New(t, laraveltest.Env(map[string]string{
		"AI_BASE_URL":        "http://localhost:20128/v1",
		"AI_API_KEY":         "test-key",
		"AI_MODEL":           "test-model",
		"AI_TIMEOUT_SECONDS": "15",
	}))
	_, userID := registerUserForTest(client, "hold-user@example.com")
	if _, err := db.Table("credit_wallets").WhereEq("user_id", userID).Update(client.Context(), db.Values{
		"topup_balance_micro_usd": int64(200_000),
	}); err != nil {
		t.Fatalf("fund wallet: %v", err)
	}

	// ExpandHold increments both hold.held_micro_usd and wallet.reserved_micro_usd.
	hold, err := billing.ReserveCredits(client.Context(), billing.ReserveInput{
		UserID:         userID,
		ReferenceType:  "hunter_prompt",
		ReferenceID:    "ref-1",
		AmountMicroUSD: 10_000,
	})
	if err != nil {
		t.Fatalf("reserve hold 1: %v", err)
	}
	// Partial unique index rejects second concurrent active hunter_prompt hold.
	if _, err2 := billing.ReserveCredits(client.Context(), billing.ReserveInput{
		UserID:         userID,
		ReferenceType:  "hunter_prompt",
		ReferenceID:    "ref-2",
		AmountMicroUSD: 10_000,
	}); err2 == nil || !db.IsUniqueViolation(err2) {
		t.Fatalf("expected unique violation on second active hunter hold, got %v", err2)
	}

	expanded, err := billing.ExpandHold(client.Context(), hold.ID, 15_000)
	if err != nil || expanded.HeldMicroUSD != 25_000 {
		t.Fatalf("expected expanded hold 25000, got %+v (err=%v)", expanded, err)
	}
	wallet, _ := model.Query[models.CreditWallet]().WhereEq("user_id", userID).First(client.Context())
	if wallet.ReservedMicroUSD != 25_000 {
		t.Fatalf("expected wallet reserved 25000, got %d", wallet.ReservedMicroUSD)
	}
	_, _ = billing.RefundHold(client.Context(), hold.ID, models.HoldStatusRefunded)

	// Disconnect after Turn 1 already consumed tokens settles spent tokens instead of refunding free.
	aiServer := httpclienttest.New(client).Respond(
		"localhost:20128/v1/chat/completions",
		httpclienttest.JSON(map[string]any{
			"model": "test-model",
			"choices": []map[string]any{{
				"message": map[string]any{
					"role":    "assistant",
					"content": "Here is your answer",
				},
			}},
			"usage": map[string]any{
				"prompt_tokens":     1000,
				"completion_tokens": 500,
			},
		}),
	)
	_ = aiServer

	user, err := model.Find[models.User](client.Context(), userID)
	if err != nil {
		t.Fatalf("load user: %v", err)
	}
	prep, err := actions.PrepareHunterExecution(client.Context(), &user, 0, "hello", "disconnect-key-1", nil)
	if err != nil {
		t.Fatalf("prepare hunter execution: %v", err)
	}
	_, runErr := actions.RunHunterExecution(client.Context(), prep, actions.HunterStreamCallbacks{
		OnDelta: func(string) error {
			return fmt.Errorf("client disconnected mid-stream")
		},
	})
	if runErr == nil {
		t.Fatalf("expected disconnect error")
	}

	settledHold, err := model.Find[models.CreditHold](client.Context(), prep.Hold.ID)
	if err != nil || settledHold.Status != models.HoldStatusSettled || settledHold.SettledMicroUSD <= 0 {
		t.Fatalf("expected hold settled with positive cost on disconnect after token spend, got %+v (err=%v)", settledHold, err)
	}
	afterWallet, _ := model.Query[models.CreditWallet]().WhereEq("user_id", userID).First(client.Context())
	if afterWallet.ReservedMicroUSD != 0 || afterWallet.TopupBalanceMicroUSD >= 200_000 {
		t.Fatalf("expected reserved released and balance deducted, got %+v", afterWallet)
	}
}

func TestExpireStaleVacanciesUsesPostedAtTimestamp(t *testing.T) {
	client := tests.New(t)
	now := time.Now().UTC()
	relPosted := "14 hours ago"
	oldISO := now.AddDate(0, 0, -40).Format("2006-01-02")
	oldTS := now.AddDate(0, 0, -40)
	freshTS := now.Add(-14 * time.Hour)

	fresh := client.Create(factories.Vacancy, func(v *models.Vacancy) {
		v.SourceProvider = "greenhouse"
		ext := "fresh-rel-1"
		v.ExternalID = &ext
		v.PostedAt = &relPosted
		v.PostedAtTS = &freshTS
		v.LastSeenAt = &now
		v.IsActive = true
	})
	stale := client.Create(factories.Vacancy, func(v *models.Vacancy) {
		v.SourceProvider = "greenhouse"
		ext := "stale-iso-1"
		v.ExternalID = &ext
		v.PostedAt = &oldISO
		v.PostedAtTS = &oldTS
		v.LastSeenAt = &now
		v.IsActive = true
	})

	expired, err := actions.ExpireStaleVacancies(client.Context(), 30)
	if err != nil {
		t.Fatalf("expire stale vacancies: %v", err)
	}
	if expired != 1 {
		t.Fatalf("expected exactly 1 stale vacancy expired, got %d", expired)
	}

	reloadedFresh, _ := model.Find[models.Vacancy](client.Context(), fresh.ID)
	reloadedStale, _ := model.Find[models.Vacancy](client.Context(), stale.ID)
	if !reloadedFresh.IsActive {
		t.Fatalf("expected relative '14 hours ago' vacancy to stay active")
	}
	if reloadedStale.IsActive {
		t.Fatalf("expected 40-day old vacancy to be deactivated")
	}
}

func registerUserForTest(client *laraveltest.Client, email string) (string, int64) {
	res := client.PostJSON("/api/v1/auth/register", map[string]any{
		"email":    email,
		"password": "valid-password-1",
	}).AssertCreated()

	type env struct {
		Data struct {
			Token string `json:"token"`
			User  struct {
				ID int64 `json:"id"`
			} `json:"user"`
		} `json:"data"`
	}
	parsed := res.JSON[env]().Data
	return parsed.Token, parsed.User.ID
}

func promoteUserToPro(t *testing.T, client *laraveltest.Client, userID int64, periodEnd time.Time) {
	t.Helper()
	proPlan, err := model.Query[models.Plan]().WhereEq("slug", models.PlanSlugPro).First(client.Context())
	if err != nil {
		t.Fatalf("load pro plan: %v", err)
	}
	if _, err := db.Table("user_subscriptions").WhereEq("user_id", userID).Update(client.Context(), db.Values{
		"plan_id":              proPlan.ID,
		"status":               models.SubscriptionStatusActive,
		"current_period_start": time.Now().UTC().Add(-time.Hour),
		"current_period_end":   periodEnd,
	}); err != nil {
		t.Fatalf("promote user to pro: %v", err)
	}
}
