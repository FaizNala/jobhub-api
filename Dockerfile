FROM golang:1.27-alpine AS builder

WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/jobhub-api .

FROM alpine:3.22 AS runtime

RUN apk add --no-cache ca-certificates tzdata wget \
  && addgroup -g 10001 -S app \
  && adduser -u 10001 -S -G app -h /app app

WORKDIR /app

COPY --from=builder /out/jobhub-api /app/jobhub-api
COPY docker-entrypoint.sh /usr/local/bin/docker-entrypoint.sh

RUN sed -i 's/\r$//' /usr/local/bin/docker-entrypoint.sh \
  && chmod +x /usr/local/bin/docker-entrypoint.sh \
  && mkdir -p /app/storage/app /app/storage/framework /app/storage/logs \
  && chown -R app:app /app

ENV APP_ENV=production \
    APP_DEBUG=false \
    SERVER_HOST=0.0.0.0 \
    SERVER_PORT=8000 \
    LOG_CHANNEL=stderr \
    AUTO_MIGRATE=true \
    ENABLE_EMBEDDED_WORKERS=false

EXPOSE 8000

USER app

HEALTHCHECK --interval=30s --timeout=5s --start-period=15s --retries=3 \
  CMD sh -c 'wget -qO- "http://127.0.0.1:${SERVER_PORT:-8000}/up" >/dev/null 2>&1 || exit 1'

ENTRYPOINT ["/usr/local/bin/docker-entrypoint.sh"]
CMD ["serve"]
