#!/bin/sh
set -eu

export SERVER_HOST="${SERVER_HOST:-0.0.0.0}"
export SERVER_PORT="${SERVER_PORT:-${PORT:-8000}}"

if [ "$#" -eq 0 ]; then
  set -- serve
fi

is_truthy() {
  case "$(printf '%s' "${1:-}" | tr '[:upper:]' '[:lower:]')" in
    1|true|yes|on) return 0 ;;
    *) return 1 ;;
  esac
}

if [ "$1" = "serve" ]; then
  if is_truthy "${AUTO_MIGRATE:-true}"; then
    /app/jobhub-api migrate --force
  fi

  if is_truthy "${AUTO_ACTIVATE_DEFAULT_SOURCES:-false}"; then
    /app/jobhub-api vacancies:sync --activate-only
  fi

  if is_truthy "${ENABLE_EMBEDDED_WORKERS:-false}"; then
    /app/jobhub-api schedule:work &
    SCHEDULER_PID=$!

    /app/jobhub-api queue:work &
    QUEUE_PID=$!

    /app/jobhub-api "$@" &
    SERVER_PID=$!

    cleanup() {
      kill -TERM "$SERVER_PID" "$SCHEDULER_PID" "$QUEUE_PID" 2>/dev/null || true
      wait "$SERVER_PID" "$SCHEDULER_PID" "$QUEUE_PID" 2>/dev/null || true
    }

    trap 'cleanup; exit 0' TERM INT

    SERVER_STATUS=0
    wait "$SERVER_PID" || SERVER_STATUS=$?

    kill -TERM "$SCHEDULER_PID" "$QUEUE_PID" 2>/dev/null || true
    wait "$SCHEDULER_PID" "$QUEUE_PID" 2>/dev/null || true

    exit "$SERVER_STATUS"
  fi

  exec /app/jobhub-api "$@"
fi

exec /app/jobhub-api "$@"
