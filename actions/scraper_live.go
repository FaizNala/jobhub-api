package actions

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/model"

	"app/app/ai"
	"app/app/scraper"
	"app/models"
	"app/services"
)

const (
	liveScoutHTTPTimeout   = 8 * time.Second
	liveHydrateHTTPTimeout = 4500 * time.Millisecond
	liveWakeHTTPTimeout    = 3 * time.Second
	maxLiveScoutBodyBytes  = 2 << 20
	remotiveCacheTTL       = 10 * time.Minute
	remotiveCacheMaxKeys   = 64
)

var (
	wakeSlots     = make(chan struct{}, 4)
	remotiveSlots = make(chan struct{}, 2)

	remotiveCacheMu sync.Mutex
	remotiveCache   = make(map[string]remotiveCacheEntry)

	scoutNoiseTokens = map[string]struct{}{
		"lowongan": {}, "loker": {}, "kerja": {}, "cari": {}, "carikan": {},
		"job": {}, "jobs": {}, "vacancy": {}, "vacancies": {}, "role": {}, "roles": {},
		"remote": {}, "wfh": {}, "hybrid": {}, "onsite": {}, "on-site": {},
		"fulltime": {}, "full-time": {}, "part-time": {}, "parttime": {},
		"senior": {}, "junior": {}, "mid": {}, "mid-level": {}, "entry": {},
		"intern": {}, "internship": {}, "magang": {}, "fresh": {}, "graduate": {},
		"lead": {}, "di": {}, "in": {}, "at": {}, "untuk": {}, "for": {}, "dan": {}, "and": {},
	}
)

type remotiveCacheEntry struct {
	expiresAt time.Time
	items     []scraper.NormalizedVacancy
}

type LiveScoutOutcome struct {
	Status      string
	UpsertedIDs []int64
	FreshCount  int
}

func shapeLiveScoutQuery(intent ai.HunterIntent) string {
	locTokens := make(map[string]struct{})
	for _, tok := range strings.Fields(strings.ToLower(strings.ReplaceAll(intent.Location, ",", " "))) {
		if len(tok) >= 2 {
			locTokens[tok] = struct{}{}
		}
	}

	rawTokens := make([]string, 0, 8)
	meaningful := make([]string, 0, 3)
	seen := make(map[string]struct{}, 8)

	for _, kw := range intent.Keywords {
		normalized := strings.ToLower(strings.TrimSpace(kw))
		normalized = strings.ReplaceAll(normalized, "ui/ux", "ui ux")
		normalized = strings.ReplaceAll(normalized, "full-stack", "fullstack")
		normalized = strings.ReplaceAll(normalized, "front-end", "frontend")
		normalized = strings.ReplaceAll(normalized, "back-end", "backend")
		normalized = strings.ReplaceAll(normalized, "/", " ")

		for _, tok := range strings.Fields(normalized) {
			clean := strings.Trim(tok, ",;|()[]\"'.:!?")
			if len(clean) < 2 {
				continue
			}
			if _, dup := seen[clean]; dup {
				continue
			}
			seen[clean] = struct{}{}
			rawTokens = append(rawTokens, clean)
			if _, isNoise := scoutNoiseTokens[clean]; isNoise {
				continue
			}
			if _, isLoc := locTokens[clean]; isLoc {
				continue
			}
			meaningful = append(meaningful, clean)
			if len(meaningful) >= 3 {
				return strings.Join(meaningful, " ")
			}
		}
	}

	if len(meaningful) > 0 {
		return strings.Join(meaningful, " ")
	}
	if len(rawTokens) > 0 {
		return strings.Join(rawTokens[:min(len(rawTokens), 2)], " ")
	}
	return strings.TrimSpace(intent.Category)
}

func signedScraperPost(
	ctx context.Context,
	baseURL string,
	secret string,
	path string,
	payload any,
	timeout time.Duration,
) (int, []byte, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return 0, nil, err
	}
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, baseURL+path, bytes.NewReader(body))
	if err != nil {
		return 0, nil, err
	}
	ts := strconv.FormatInt(time.Now().UTC().Unix(), 10)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-JobHub-Timestamp", ts)
	req.Header.Set("X-JobHub-Signature", scraper.SignWebhook(secret, ts, body))

	httpClient := &http.Client{Timeout: timeout}
	res, err := httpClient.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer res.Body.Close()

	respBody, err := io.ReadAll(io.LimitReader(res.Body, maxLiveScoutBodyBytes))
	if err != nil {
		return res.StatusCode, nil, err
	}
	return res.StatusCode, respBody, nil
}

func fetchRemotiveCached(ctx context.Context, query string) ([]scraper.NormalizedVacancy, string, error) {
	key := strings.ToLower(strings.TrimSpace(query))
	now := time.Now().UTC()

	remotiveCacheMu.Lock()
	if entry, ok := remotiveCache[key]; ok && now.Before(entry.expiresAt) {
		items := entry.items
		remotiveCacheMu.Unlock()
		return items, "ok", nil
	}
	remotiveCacheMu.Unlock()

	select {
	case remotiveSlots <- struct{}{}:
		defer func() { <-remotiveSlots }()
	default:
		return nil, "busy", nil
	}

	remCtx, cancel := context.WithTimeout(ctx, liveScoutHTTPTimeout)
	defer cancel()
	items, err := scraper.FetchRemotiveSearch(remCtx, 6*time.Second, query)
	if err != nil {
		return nil, "unavailable", err
	}

	remotiveCacheMu.Lock()
	if len(remotiveCache) >= remotiveCacheMaxKeys {
		for k, v := range remotiveCache {
			if now.After(v.expiresAt) {
				delete(remotiveCache, k)
			}
		}
		if len(remotiveCache) >= remotiveCacheMaxKeys {
			for k := range remotiveCache {
				delete(remotiveCache, k)
				break
			}
		}
	}
	remotiveCache[key] = remotiveCacheEntry{
		expiresAt: now.Add(remotiveCacheTTL),
		items:     items,
	}
	remotiveCacheMu.Unlock()

	return items, "ok", nil
}

// ScoutLiveVacancies performs a fail-open synchronous fast search focused on Indonesia jobs and Global Remote roles.
func ScoutLiveVacancies(ctx context.Context, intent ai.HunterIntent) LiveScoutOutcome {
	query := shapeLiveScoutQuery(intent)
	if query == "" {
		return LiveScoutOutcome{Status: "not_needed"}
	}

	cfg := services.From(ctx).Scraper
	countryCode := scraper.InferCountryCode(intent.Location)
	isRemoteOrGlobal := strings.EqualFold(intent.WorkplaceType, models.WorkplaceRemote) ||
		isGlobalRemoteLocation(intent.Location)

	type scoutResp struct {
		vacancies []scraper.NormalizedVacancy
		status    string
		err       error
	}

	scraperCh := make(chan scoutResp, 1)
	remotiveCh := make(chan scoutResp, 1)
	waitScraper := cfg.InternalURL != "" && strings.TrimSpace(cfg.WebhookSecret) != ""
	waitRemotive := isRemoteOrGlobal && !cfg.IsTesting

	if !waitScraper && !waitRemotive {
		return LiveScoutOutcome{Status: "not_needed"}
	}

	if waitScraper {
		go func() {
			ccVal := ""
			if countryCode != nil {
				ccVal = *countryCode
			}
			statusCode, respBody, err := signedScraperPost(
				ctx,
				cfg.InternalURL,
				cfg.WebhookSecret,
				"/internal/scout",
				map[string]any{
					"query":          query,
					"location":       intent.Location,
					"country_code":   ccVal,
					"workplace_type": intent.WorkplaceType,
					"category":       intent.Category,
					"limit":          30,
				},
				liveScoutHTTPTimeout,
			)
			if err != nil {
				scraperCh <- scoutResp{status: "unavailable", err: err}
				return
			}
			if statusCode == http.StatusTooManyRequests || statusCode == http.StatusServiceUnavailable {
				scraperCh <- scoutResp{status: "busy"}
				return
			}
			if statusCode >= 400 {
				scraperCh <- scoutResp{status: "unavailable"}
				return
			}
			var decoded struct {
				Data struct {
					Status    string                       `json:"status"`
					Vacancies []scraper.NormalizedVacancy `json:"vacancies"`
				} `json:"data"`
			}
			if uErr := json.Unmarshal(respBody, &decoded); uErr != nil {
				scraperCh <- scoutResp{status: "unavailable", err: uErr}
				return
			}
			scraperCh <- scoutResp{
				vacancies: decoded.Data.Vacancies,
				status:    decoded.Data.Status,
			}
		}()
	}

	if waitRemotive {
		go func() {
			items, status, err := fetchRemotiveCached(ctx, query)
			remotiveCh <- scoutResp{vacancies: items, status: status, err: err}
		}()
	}

	var scraperRes, remotiveRes scoutResp
	if waitScraper {
		select {
		case scraperRes = <-scraperCh:
		case <-ctx.Done():
			return LiveScoutOutcome{Status: "unavailable"}
		}
	}
	if waitRemotive {
		select {
		case remotiveRes = <-remotiveCh:
		case <-ctx.Done():
			return LiveScoutOutcome{Status: "unavailable"}
		}
	}

	sawBusy := scraperRes.status == "busy" || remotiveRes.status == "busy"
	sawPartial := scraperRes.status == "partial_timeout"
	sawOK := scraperRes.status == "ok" || remotiveRes.status == "ok"

	merged := make([]scraper.NormalizedVacancy, 0, 50)
	appendCapped := func(items []scraper.NormalizedVacancy, capLimit int) {
		added := 0
		for _, v := range items {
			if len(merged) >= 50 || added >= capLimit {
				return
			}
			merged = append(merged, v)
			added++
		}
	}

	if waitRemotive && waitScraper {
		// Split quota fairly between global remote (Remotive) and scraper results.
		if countryCode == nil {
			appendCapped(remotiveRes.vacancies, 25)
			appendCapped(scraperRes.vacancies, 50-len(merged))
		} else {
			appendCapped(scraperRes.vacancies, 25)
			appendCapped(remotiveRes.vacancies, 50-len(merged))
		}
	} else if waitRemotive {
		appendCapped(remotiveRes.vacancies, 50)
	} else {
		appendCapped(scraperRes.vacancies, 50)
	}

	if len(merged) > 0 {
		count, ids, upErr := UpsertNormalizedVacanciesWithIDs(ctx, merged)
		if upErr != nil {
			slog.Warn("live scout upsert failed", "query", query, "error", upErr)
			return LiveScoutOutcome{Status: "unavailable"}
		}
		finalStatus := "ok"
		if sawPartial {
			finalStatus = "partial_timeout"
		}
		return LiveScoutOutcome{
			Status:      finalStatus,
			UpsertedIDs: ids,
			FreshCount:  count,
		}
	}

	if sawPartial {
		return LiveScoutOutcome{Status: "partial_timeout"}
	}
	if sawBusy {
		return LiveScoutOutcome{Status: "busy"}
	}
	if sawOK {
		return LiveScoutOutcome{Status: "empty"}
	}
	return LiveScoutOutcome{Status: "unavailable"}
}

// HydrateVacancyOnDemand attempts a quick single-URL hydration before paid AI operations or detail views.
func HydrateVacancyOnDemand(ctx context.Context, vacancy *models.Vacancy) (*models.Vacancy, bool) {
	if vacancy == nil || !vacancy.IsActive || !isVacancyUnhydratedOrTeaser(*vacancy) {
		return vacancy, false
	}
	if vacancy.HydrationAttempts >= maxHydrationAttempts {
		return vacancy, false
	}
	if vacancy.HydrationNextAt != nil && vacancy.HydrationNextAt.After(date.Now(ctx).UTC()) {
		return vacancy, false
	}
	if vacancy.RawURL == nil || strings.TrimSpace(*vacancy.RawURL) == "" {
		return vacancy, false
	}
	if strings.EqualFold(vacancy.SourceProvider, "manual") {
		return vacancy, false
	}

	cfg := services.From(ctx).Scraper
	if cfg.InternalURL == "" || strings.TrimSpace(cfg.WebhookSecret) == "" {
		return vacancy, false
	}

	extID := ""
	if vacancy.ExternalID != nil {
		extID = *vacancy.ExternalID
	}
	statusCode, respBody, err := signedScraperPost(
		ctx,
		cfg.InternalURL,
		cfg.WebhookSecret,
		"/internal/hydrate-one",
		map[string]any{
			"source_provider": vacancy.SourceProvider,
			"raw_url":         *vacancy.RawURL,
			"external_id":     extID,
		},
		liveHydrateHTTPTimeout,
	)
	if statusCode == http.StatusServiceUnavailable {
		// Leave backoff untouched when the scraper hydrate pool is temporarily saturated.
		return vacancy, false
	}
	if err != nil || statusCode >= 400 {
		_, _ = ApplyVacancyHydrations(ctx, nil, []HydrationFailure{{ID: vacancy.ID, Permanent: false}})
		vacancy.HydrationAttempts++
		return vacancy, false
	}

	var decoded struct {
		Data struct {
			Description  *string  `json:"description"`
			Requirements []string `json:"requirements"`
			Permanent    bool     `json:"permanent"`
		} `json:"data"`
	}
	if uErr := json.Unmarshal(respBody, &decoded); uErr != nil {
		_, _ = ApplyVacancyHydrations(ctx, nil, []HydrationFailure{{ID: vacancy.ID, Permanent: false}})
		vacancy.HydrationAttempts++
		return vacancy, false
	}

	if decoded.Data.Description != nil && strings.TrimSpace(*decoded.Data.Description) != "" {
		res, applyErr := ApplyVacancyHydrations(ctx, []HydrationUpdate{{
			ID:           vacancy.ID,
			Description:  *decoded.Data.Description,
			Requirements: decoded.Data.Requirements,
		}}, nil)
		if applyErr == nil && res.Hydrated > 0 {
			if reloaded, findErr := model.Find[models.Vacancy](ctx, vacancy.ID); findErr == nil {
				return &reloaded, true
			}
		}
		return vacancy, false
	}

	if decoded.Data.Permanent {
		_, _ = ApplyVacancyHydrations(ctx, nil, []HydrationFailure{{ID: vacancy.ID, Permanent: true}})
		vacancy.HydrationAttempts = maxHydrationAttempts
		vacancy.HydrationNextAt = nil
		return vacancy, false
	}

	_, _ = ApplyVacancyHydrations(ctx, nil, []HydrationFailure{{ID: vacancy.ID, Permanent: false}})
	vacancy.HydrationAttempts++
	return vacancy, false
}

// TriggerScraperWakeAsync sends a detached, bounded fire-and-forget wake signal to jobhub-scraper.
func TriggerScraperWakeAsync(ctx context.Context, reason string, vacancyIDs []int64) {
	cfg := services.From(ctx).Scraper
	if cfg.IsTesting || cfg.InternalURL == "" || strings.TrimSpace(cfg.WebhookSecret) == "" {
		return
	}
	idsCopy := make([]int64, 0, min(len(vacancyIDs), 50))
	for _, id := range vacancyIDs {
		if id > 0 {
			idsCopy = append(idsCopy, id)
			if len(idsCopy) >= 50 {
				break
			}
		}
	}

	select {
	case wakeSlots <- struct{}{}:
		internalURL := cfg.InternalURL
		secret := cfg.WebhookSecret
		go func() {
			defer func() { <-wakeSlots }()
			payload := map[string]any{"reason": reason}
			if len(idsCopy) > 0 {
				payload["vacancy_ids"] = idsCopy
			}
			bgCtx, cancel := context.WithTimeout(context.Background(), liveWakeHTTPTimeout)
			defer cancel()
			if _, _, err := signedScraperPost(bgCtx, internalURL, secret, "/internal/wake", payload, liveWakeHTTPTimeout); err != nil {
				slog.Debug("scraper wake skipped", "reason", reason, "error", err)
			}
		}()
	default:
		// Bounded pool full; daemon fallback polling will still pick up the work.
	}
}
