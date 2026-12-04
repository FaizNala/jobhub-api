# jobhub-api

API-only backend for `jobhub-fe`, built with [Laravel for Go](https://laravel.com/go/docs) (`go.laravel.com`) and PostgreSQL.

This repository is trimmed down from the default Laravel for Go full-stack starter to expose **stateless JSON API routes only**—all Inertia, React, Vite, Node.js, web routes, and broadcast channel boilerplate have been removed.

## Requirements

- **Go** `1.27+`
- **PostgreSQL**
- **Laravel CLI** *(optional)* — you can use `laravel <command>` or `go run . <command>` interchangeably

## Getting Started

1. **Configure environment variables**

   Copy `.env.example` to `.env` and update your database connection and app settings:

   ```ini
   DATABASE_URL=postgres://postgres:<password>@127.0.0.1:5432/jobhub
   ```

   Generate an application key if needed:

   ```sh
   go run . key:generate
   ```

2. **Run database migrations**

   ```sh
   go run . migrate
   ```

   Check migration status:

   ```sh
   go run . migrate:status
   ```

## Development

### Run the API server

With hot-reload (via `air` registered as a Go tool in `go.mod` and configured in `.air.toml`):

```sh
go tool air
```

Without hot-reload:

```sh
laravel serve
# or
go run .
```

The server listens on `http://127.0.0.1:8000` by default (`SERVER_HOST` / `SERVER_PORT` in `.env`).

> [!NOTE]
> `laravel dev` is not used in this repository because `package.json` and the Vite frontend were removed. Use `go tool air` for live reload or `laravel serve` / `go run .` directly.

### Queue worker & console commands

Run the queue worker in a separate terminal when processing background jobs:

```sh
go run . queue:work
```

List all available console commands or registered routes:

```sh
go run . list
go run . route:list
```

## Default Routes

| Method | URI | Description |
| --- | --- | --- |
| `GET\|HEAD` | `/up` | Health check |
| `GET\|HEAD` | `/api/version` | Returns framework version as JSON |
| `ANY` | `/api/{fallback...}` | Default JSON `404` fallback |

## Project Structure

- `bootstrap/app.go` — Application wiring (`Options()`): API routes, health route, database driver, migrations, seeders, commands, schedule, listeners, jobs, and services.
- `routes/api.go` — API route definitions (automatically prefixed with `/api` and wrapped with JSON error/response handling).
- `handlers/` — Resource-oriented API handler packages.
- `models/` — Database models and `CurrentUser`.
- `services/` — Application dependencies built in `services.New` and accessed via `services.From(ctx)`.
- `commands/` — Console commands and scheduled tasks (`schedule.go`).
- `jobs/` — Queued jobs.
- `events/` & `listeners/` — Domain events and listeners.
- `database/` — Migrations, schema dumps, seeders, and factories.
- `tests/` — Feature tests (`tests.New(t)` with `laraveltest.RefreshDatabase`).

## Testing & Checks

```sh
go test ./...
go vet ./...
gofmt -w .
```

> [!NOTE]
> Feature tests use `laraveltest.RefreshDatabase`, which creates and migrates a numbered test database beside `DATABASE_URL` (for example `jobhub_test_1`), so the configured PostgreSQL user must have permission to create databases.

## License

Open-sourced software licensed under the [MIT license](LICENSE.md).
