package vacancies

import (
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"

	"go.laravel.com/date"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/actions"
	"app/app/scraper"
	"app/models"
	"app/services"
)

type HydrationUpdatesInput struct {
	Updates  []actions.HydrationUpdate  `json:"updates"`
	Failures []actions.HydrationFailure `json:"failures"`
}

type ScraperWebhookInput struct {
	Vacancies []scraper.NormalizedVacancy `json:"vacancies"`
}

type ScraperWebhookResponse struct {
	Data struct {
		Upserted int `json:"upserted"`
	} `json:"data"`
}

type ScraperTargetsResponse struct {
	Data []models.ScrapeTarget `json:"data"`
}

type ScrapeTargetAckInput struct {
	Error    string `json:"error"`
	Upserted int    `json:"upserted"`
}

type ScraperUnhydratedResponse struct {
	Data []actions.HydrationCandidate `json:"data"`
}

type ScraperHydrateResponse struct {
	Data actions.HydrationResult `json:"data"`
}

type ScrapeTargetAckResponse struct {
	Data models.ScrapeTarget `json:"data"`
}

// ListScrapeTargets exposes due demand-driven targets to authorized external scraper workers using HMAC-SHA256 verification.
//
//	@Summary	List due scrape targets for external scraper worker
//	@Tags		Jobs
//	@Produce	json
//	@Param		X-JobHub-Timestamp	header		string	true	"Unix epoch seconds timestamp"
//	@Param		X-JobHub-Signature	header		string	true	"HMAC-SHA256 digest over request URI (sha256=...)"
//	@Param		limit				query		int		false	"Max targets (1-100)"
//	@Success	200					{object}	ScraperTargetsResponse
//	@Failure	401					{object}	system.ErrorResponse
//	@Router		/v1/internal/scraper/targets [get]
func ListScrapeTargets(r *web.Request) *web.Response {
	cfg := services.From(r).Scraper
	ts := r.Header.Get("X-JobHub-Timestamp")
	sig := r.Header.Get("X-JobHub-Signature")

	if !scraper.VerifyWebhook(cfg.WebhookSecret, ts, sig, []byte(r.URL.RequestURI()), date.Now(r).UTC()) {
		return web.JSON(map[string]any{"message": "Invalid or expired scraper signature."}).
			WithStatus(http.StatusUnauthorized)
	}

	limit := 20
	if rawLimit := r.URL.Query().Get("limit"); rawLimit != "" {
		if parsedLimit, err := strconv.Atoi(rawLimit); err == nil && parsedLimit > 0 {
			limit = min(parsedLimit, 100)
		}
	}

	targets, err := actions.ListDueScrapeTargets(r, limit)
	if err != nil {
		return web.Fail(err)
	}
	return web.JSON(map[string]any{"data": targets})
}

// AckScrapeTarget records completion or failure from an external scraper worker and advances target cooldown.
//
//	@Summary	Acknowledge scrape target execution
//	@Tags		Jobs
//	@Accept		json
//	@Produce	json
//	@Param		target				path		int						true	"Scrape target ID"
//	@Param		X-JobHub-Timestamp	header		string					true	"Unix epoch seconds timestamp"
//	@Param		X-JobHub-Signature	header		string					true	"HMAC-SHA256 digest over raw body (sha256=...)"
//	@Param		payload				body		ScrapeTargetAckInput	false	"Execution outcome"
//	@Success	200					{object}	ScrapeTargetAckResponse
//	@Failure	401					{object}	system.ErrorResponse
//	@Failure	404					{object}	system.ErrorResponse
//	@Failure	422					{object}	system.ValidationErrorResponse
//	@Router		/v1/internal/scraper/targets/{target}/ack [post]
func AckScrapeTarget(r *web.Request) *web.Response {
	rawBody, err := io.ReadAll(io.LimitReader(r.Body, 64<<10))
	if err != nil {
		return web.Fail(err)
	}

	cfg := services.From(r).Scraper
	ts := r.Header.Get("X-JobHub-Timestamp")
	sig := r.Header.Get("X-JobHub-Signature")

	if !scraper.VerifyWebhook(cfg.WebhookSecret, ts, sig, rawBody, date.Now(r).UTC()) {
		return web.JSON(map[string]any{"message": "Invalid or expired scraper signature."}).
			WithStatus(http.StatusUnauthorized)
	}

	target, err := model.FromRoute[models.ScrapeTarget](r, "target")
	if err != nil {
		return web.Fail(err)
	}

	var parsed ScrapeTargetAckInput
	if len(rawBody) > 0 {
		if err := json.Unmarshal(rawBody, &parsed); err != nil {
			return web.Invalid("payload", "Malformed JSON ack payload.")
		}
	}

	updated, err := actions.AckScrapeTarget(r, target.ID, parsed.Error)
	if err != nil {
		return web.Fail(err)
	}
	return web.JSON(map[string]any{"data": updated})
}

const maxScraperBodyBytes int64 = 2 << 20

func readBoundedBody(r *web.Request, maxBytes int64) ([]byte, bool, error) {
	body, err := io.ReadAll(io.LimitReader(r.Body, maxBytes+1))
	if err != nil {
		return nil, false, err
	}
	if int64(len(body)) > maxBytes {
		return nil, true, nil
	}
	return body, false, nil
}

// IngestWebhook verifies HMAC signature and replay timestamp before batch-upserting scraped vacancies.
//
//	@Summary	Ingest vacancies from external scraper worker
//	@Tags		Jobs
//	@Accept		json
//	@Produce	json
//	@Param		X-JobHub-Timestamp	header		string				true	"Unix epoch seconds timestamp"
//	@Param		X-JobHub-Signature	header		string				true	"HMAC-SHA256 digest (sha256=...)"
//	@Param		payload				body		ScraperWebhookInput	true	"Normalized vacancy batch"
//	@Success	200					{object}	ScraperWebhookResponse
//	@Failure	401					{object}	system.ErrorResponse
//	@Failure	413					{object}	system.ErrorResponse
//	@Failure	422					{object}	system.ValidationErrorResponse
//	@Router		/v1/internal/scraper/webhook [post]
func IngestWebhook(r *web.Request) *web.Response {
	rawBody, tooLarge, err := readBoundedBody(r, maxScraperBodyBytes)
	if err != nil {
		return web.Fail(err)
	}
	if tooLarge {
		return web.JSON(map[string]any{"message": "Scraper payload exceeds 2 MiB limit."}).
			WithStatus(http.StatusRequestEntityTooLarge)
	}

	cfg := services.From(r).Scraper
	ts := r.Header.Get("X-JobHub-Timestamp")
	sig := r.Header.Get("X-JobHub-Signature")

	if !scraper.VerifyWebhook(cfg.WebhookSecret, ts, sig, rawBody, date.Now(r).UTC()) {
		return web.JSON(map[string]any{"message": "Invalid or expired webhook signature."}).
			WithStatus(http.StatusUnauthorized)
	}

	var parsed ScraperWebhookInput
	if err := json.Unmarshal(rawBody, &parsed); err != nil {
		return web.Invalid("payload", "Malformed JSON webhook payload.")
	}
	if len(parsed.Vacancies) == 0 {
		return web.Invalid("vacancies", "At least one vacancy is required.")
	}
	maxBatch := cfg.MaxBatchSize
	if maxBatch <= 0 {
		maxBatch = 100
	}
	if len(parsed.Vacancies) > maxBatch {
		return web.Invalid("vacancies", "Batch size exceeds maximum allowed limit.")
	}

	count, err := actions.UpsertNormalizedVacancies(r, parsed.Vacancies)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{
		"data": map[string]any{
			"upserted": count,
		},
	})
}

// ListUnhydratedVacancies returns active vacancies missing descriptions so worker scripts can hydrate details.
//
//	@Summary	List unhydrated vacancies for external scraper worker
//	@Tags		Jobs
//	@Produce	json
//	@Param		X-JobHub-Timestamp	header		string	true	"Unix epoch seconds timestamp"
//	@Param		X-JobHub-Signature	header		string	true	"HMAC-SHA256 digest over request URI (sha256=...)"
//	@Param		limit				query		int		false	"Max candidates (1-200)"
//	@Success	200					{object}	ScraperUnhydratedResponse
//	@Failure	401					{object}	system.ErrorResponse
//	@Router		/v1/internal/scraper/unhydrated [get]
func ListUnhydratedVacancies(r *web.Request) *web.Response {
	cfg := services.From(r).Scraper
	ts := r.Header.Get("X-JobHub-Timestamp")
	sig := r.Header.Get("X-JobHub-Signature")

	if !scraper.VerifyWebhook(cfg.WebhookSecret, ts, sig, []byte(r.URL.RequestURI()), date.Now(r).UTC()) {
		return web.JSON(map[string]any{"message": "Invalid or expired scraper signature."}).
			WithStatus(http.StatusUnauthorized)
	}

	maxBatch := cfg.MaxBatchSize
	if maxBatch <= 0 {
		maxBatch = 100
	}
	limit := min(60, maxBatch)
	if rawLimit := r.URL.Query().Get("limit"); rawLimit != "" {
		if parsedLimit, err := strconv.Atoi(rawLimit); err == nil && parsedLimit > 0 {
			limit = min(parsedLimit, maxBatch)
		}
	}

	if rawIDs := strings.TrimSpace(r.URL.Query().Get("ids")); rawIDs != "" {
		parts := strings.Split(rawIDs, ",")
		ids := make([]int64, 0, min(len(parts), maxBatch))
		for _, part := range parts {
			if parsedID, err := strconv.ParseInt(strings.TrimSpace(part), 10, 64); err == nil && parsedID > 0 {
				ids = append(ids, parsedID)
				if len(ids) >= maxBatch {
					break
				}
			}
		}
		if len(ids) > 0 {
			items, err := actions.ListUnhydratedVacanciesByIDs(r, ids, limit)
			if err != nil {
				return web.Fail(err)
			}
			return web.JSON(map[string]any{"data": items})
		}
	}

	items, err := actions.ListUnhydratedVacancies(r, limit)
	if err != nil {
		return web.Fail(err)
	}
	return web.JSON(map[string]any{"data": items})
}

// HydrateVacancies verifies HMAC signature and persists detail descriptions and requirements.
//
//	@Summary	Persist hydrated descriptions or failures from scraper worker
//	@Tags		Jobs
//	@Accept		json
//	@Produce	json
//	@Param		X-JobHub-Timestamp	header		string					true	"Unix epoch seconds timestamp"
//	@Param		X-JobHub-Signature	header		string					true	"HMAC-SHA256 digest (sha256=...)"
//	@Param		payload				body		HydrationUpdatesInput	true	"Hydration updates and failure classifications"
//	@Success	200					{object}	ScraperHydrateResponse
//	@Failure	401					{object}	system.ErrorResponse
//	@Failure	413					{object}	system.ErrorResponse
//	@Failure	422					{object}	system.ValidationErrorResponse
//	@Router		/v1/internal/scraper/hydrate [post]
func HydrateVacancies(r *web.Request) *web.Response {
	rawBody, tooLarge, err := readBoundedBody(r, maxScraperBodyBytes)
	if err != nil {
		return web.Fail(err)
	}
	if tooLarge {
		return web.JSON(map[string]any{"message": "Hydration payload exceeds 2 MiB limit."}).
			WithStatus(http.StatusRequestEntityTooLarge)
	}

	cfg := services.From(r).Scraper
	ts := r.Header.Get("X-JobHub-Timestamp")
	sig := r.Header.Get("X-JobHub-Signature")

	if !scraper.VerifyWebhook(cfg.WebhookSecret, ts, sig, rawBody, date.Now(r).UTC()) {
		return web.JSON(map[string]any{"message": "Invalid or expired webhook signature."}).
			WithStatus(http.StatusUnauthorized)
	}

	var parsed HydrationUpdatesInput
	if err := json.Unmarshal(rawBody, &parsed); err != nil {
		return web.Invalid("payload", "Malformed JSON hydration payload.")
	}
	totalItems := len(parsed.Updates) + len(parsed.Failures)
	if totalItems == 0 {
		return web.Invalid("updates", "At least one hydration update or failure is required.")
	}
	maxBatch := cfg.MaxBatchSize
	if maxBatch <= 0 {
		maxBatch = 100
	}
	if totalItems > maxBatch {
		return web.Invalid("updates", "Batch size exceeds maximum allowed limit.")
	}

	result, err := actions.ApplyVacancyHydrations(r, parsed.Updates, parsed.Failures)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{
		"data": map[string]any{
			"hydrated":        result.Hydrated,
			"failed_recorded": result.FailedRecorded,
		},
	})
}
