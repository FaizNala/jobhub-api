# jobhub-api (Laravel for Go)

This is the API-only backend (`jobhub-api`) for JobHub, built with Laravel for Go following official `go.laravel.com` conventions plus isolated root domain packages.

## Project Layout

- `bootstrap/app.go`: Application options (`bootstrap.Options()`), API routes, middleware, database drivers, migrations, seeders, commands, schedule, listeners, jobs, and services.
- `routes/`: API route definitions (`api.go`), split into per-domain route files inside `package routes` as endpoints grow.
- `handlers/`: Cohesive domain HTTP handler packages (`handlers/auth/`, `handlers/billing/`, `handlers/cv/`, `handlers/hunter/`, `handlers/pipeline/`, `handlers/system/`, `handlers/vacancies/`), split into focused files within each domain package.
- `models/`: Database models (`CurrentUser`), relationships, and resource authorization policies (`auth.Ability`).
- `actions/`: Plain coordinator functions for multi-step transactions and cross-domain use cases (`actions/<domain>.go`). Keep complex engines out of `actions/`.
- Root domain packages (`app/<domain>/`, e.g. `app/billing/`, `app/ai/`, `app/scraper/`, `app/ats/`): Heavy domain engines, external API integrations, and feature-owned HTTP middleware (such as `billing.HasCredits`, keeping middleware out of a user `middleware/` package to avoid colliding with Laravel's `middleware`). Place domain packages at the repository root, never under `internal/`. Domain-owned jobs, listeners, or commands may live in their domain package and be registered in `jobs.All`, `listeners.All`, or `commands.All`.
- `support/`: Shared value objects, enums, custom errors, or custom drivers reused across domains.
- `services/`: Typed env parsing and dependency wiring in `services.New`, accessed via `services.From(ctx)`. Never place business logic here.
- `commands/`, `jobs/`, `events/`, `listeners/`: Explicit registries (`All`, `Schedule`) and lightweight handlers or events.
- `database/`: Forward-only migrations, seeders, and factories.
- `tests/feature/`: End-to-end feature tests using `tests.New(t)`.

## Commands

- Run dev server: `laravel serve` (or `go tool air` for hot-reload)
- Run tests: `go test ./...` (filter by name, e.g. `go test ./tests/feature -run Auth`)
- Run app commands: `laravel <command>` (e.g. `laravel route:list`, `laravel list`, `laravel migrate`), or `go run . <command>` if the `laravel` CLI is not installed
- Vet Go: `go vet ./...`
- Format Go: `gofmt -w .`

## Architecture & Modularity Rules

- **Unidirectional dependencies:** Follow `routes` -> `handlers/*` -> `actions` / `models` / `app/<domain>`. Neither `actions` nor `app/<domain>` may import `handlers` or `bootstrap`. Domain engines (`app/ai`, `app/scraper`, `app/ats`, `app/billing`) must stay independent of each other; orchestrate across them in `actions/` or `jobs/`.
- **Prevent fat files early:** Keep each handler focused on validate -> authorize -> delegate -> respond. Split growing packages into cohesive files inside the same package (`handlers/vacancies/index.go`, `handlers/vacancies/write.go`, `app/billing/ledger.go`, `app/billing/plans.go`) rather than creating God files or speculative repository interfaces.
- **Promote growing domains:** Keep `actions/` concise for workflow coordination; move multi-file domain engines and third-party adapters into `app/<domain>/`.
- **Atomic wallet & billing invariants:** Wallet balance changes (`microUSD` integers, never floats) and ledger records must execute atomically inside `db.Transaction` with row locking to prevent double-spend or drift.
- **Mock at external boundaries:** Build external HTTP clients with `go.laravel.com/httpclient` so feature tests in `tests/feature/*_test.go` exercise real PostgreSQL, routing, validation, and transactions while faking external APIs via `httpclienttest.New`, `queuetest.New`, and `mailtest.New`.

## Conventions

- Check the installed framework docs first. Never guess Laravel for Go APIs from Laravel PHP or other Go frameworks; use `writing-laravel-go-apps` to locate and read the exact Markdown docs for the installed `go.laravel.com` version.
- Check sibling files before adding new code and match the application's existing patterns. Keep a model's authorization policy alongside the model, and group small sets of events or listeners together rather than splitting every type into its own file.
- Keep handlers lean and cohesive inside one package per domain (`auth`, `billing`, `cv`, `hunter`, `pipeline`, `system`, `vacancies`), returning `web.JSON(...)`, `web.Fail(err)`, or `web.Abort(status)`. Use standard CRUD names (`Index`, `Store`, `Show`, `Update`, `Destroy`) for primary resources, and split sub-features into separate files with clear domain names (`plans.go`, `checkout.go`, `webhook.go`, `stages.go`, `notes.go`) instead of multiplying micro-packages.
- Write expressive, direct, idiomatic Go. Favor clear domain names, short cohesive functions, and shallow structure over layers of indirection (no speculative repositories or abstract wrappers).
- Apply `antislop` and `antislop-code` **during** authoring and run an **after** pass before completing any change: write comments sparingly (only 1-line non-obvious *why*, never decorative banners, obvious restatements, workflow narration, empty labels, emoji comments, or vague TODOs), keep user-facing copy free of em dashes (`—`), and verify with `gofmt -w .`, `go vet ./...`, and `go test ./...`.
- Keep tests straightforward and focused on app behavior. Verify changes with real feature tests rather than throwaway scripts, and do not test framework behavior itself.

## Skills

Load the relevant skill under `.agents/skills/` when working on these areas:

- `writing-laravel-go-apps`: Locating version-matched framework docs, application structure, resource handlers, action functions, and Go style.
- `database-and-models`: Models, queries, relationships, forward-only migrations, schema builder, and factories.
- `validation-and-input`: Typed request bodies (`r.Validate`), query structs (`r.Query`), `validation.For` rules, and custom rules.
- `auth-and-authorization`: Session/request authentication, `models.CurrentUser`, `auth.Ability` policies, and permission checks.
- `queues-and-workflows`: Queued jobs, durable workflows, events, listeners, and scheduled tasks.
- `testing-laravel-go-apps`: Writing feature tests, database/factory/seeder setup, faking subsystems, and testing jobs and scheduled code directly.
- `antislop` & `antislop-code`: Anti-slop discipline during and after changes, craftsmanship checks, and clean comment hygiene.
