# jobhub-api Docker Setup

Dokumentasi lengkap untuk menjalankan jobhub-api dengan Docker Compose.

## Prasyarat

- Docker Desktop / Docker Engine 20.10+
- Docker Compose 2.0+
- Git

## Quick Start

### 1. Clone Repository & Setup

```bash
cd jobhub-api
cp .env.example .env
```

### 2. Jalankan Seluruh Stack

```bash
docker-compose up -d
```

Ini akan:
- Pull images (pgvector, redis, golang:1.27-alpine)
- Build aplikasi Go
- Start PostgreSQL dengan pgvector extension
- Start Redis
- Start aplikasi di port 8000

### 3. Verifikasi Services

```bash
# Cek status semua services
docker-compose ps

# Output (expected):
# NAME              STATUS       PORTS
# jobhub-postgres   Up (healthy) 5432/tcp
# jobhub-redis      Up (healthy) 6379/tcp
# jobhub-api        Up           0.0.0.0:8000->8000/tcp
```

### 4. Jalankan Migrations

```bash
# Masuk ke container
docker-compose exec app go run . migrate

# Output (first time):
# Migrating: 0001_01_01_000001_create_cache_table
# Migrating: 2026_12_05_065728_enable_postgres_extensions
# Migrating: 2026_12_05_065745_create_users_table
# ...
# [26/26] Completed Successfully ✓
```

### 5. Verifikasi Database

```bash
# Connect ke PostgreSQL
docker-compose exec postgres psql -U postgres -d jobhub

# Di psql shell:
\dt                    # List tables
\d users               # Describe users table
\dx                    # List extensions
\q                     # Quit
```

### 6. Akses Aplikasi

```bash
# Health check
curl http://localhost:8000/up

# Output: "OK"
```

---

## Development Workflow

### View Logs

```bash
# Semua services
docker-compose logs -f

# Hanya aplikasi
docker-compose logs -f app

# Hanya PostgreSQL
docker-compose logs -f postgres

# Tail 100 lines
docker-compose logs -f --tail=100 app
```

### Hot Reload (Development)

Aplikasi menggunakan `go run` yang mendukung rebuild otomatis dengan `air` jika dikonfigurasi. Volume `/app` di-mount sehingga perubahan file langsung terdeteksi.

```bash
# Aplikasi akan restart otomatis jika ada perubahan Go files
# Edit file, simpan, dan lihat logs untuk verifikasi restart
docker-compose logs -f app
```

### Jalankan Commands

```bash
# Migrate commands
docker-compose exec app go run . migrate
docker-compose exec app go run . migrate:fresh
docker-compose exec app go run . migrate:status

# Seed database
docker-compose exec app go run . db:seed

# List available commands
docker-compose exec app go run . list

# Access bash
docker-compose exec app sh
```

### Database Management

```bash
# Backup database
docker-compose exec postgres pg_dump -U postgres jobhub > backup.sql

# Restore from backup
docker-compose exec -T postgres psql -U postgres jobhub < backup.sql

# Connect ke database
docker-compose exec postgres psql -U postgres -d jobhub

# Drop dan recreate database
docker-compose exec postgres psql -U postgres -c "DROP DATABASE IF EXISTS jobhub;"
docker-compose exec postgres psql -U postgres -c "CREATE DATABASE jobhub;"
docker-compose exec app go run . migrate
```

### Redis Management

```bash
# Connect ke Redis
docker-compose exec redis redis-cli

# Common commands:
# > PING                 # Test connection
# > KEYS *               # List all keys
# > FLUSHDB              # Clear current DB
# > DBSIZE               # Number of keys
# > EXIT                 # Quit
```

---

## Environment Variables

Environment variables tersimpan di `.env` dan disediakan ke container via docker-compose.yml.

### Penting untuk Development:

```bash
# Database
DATABASE_URL=postgres://postgres@postgres:5432/jobhub

# Redis
REDIS_URL=redis://redis:6379

# APP
APP_ENV=local
APP_DEBUG=true
APP_URL=http://localhost:8000
```

### Custom Configuration

Edit `.env` kemudian restart container:

```bash
docker-compose restart app
```

---

## Troubleshooting

### Services tidak starting

```bash
# Check logs
docker-compose logs

# Rebuild images
docker-compose build --no-cache

# Restart
docker-compose down
docker-compose up -d
```

### Database connection error

```bash
# Verifikasi postgres sehat
docker-compose exec postgres pg_isready

# Check environment variable
docker-compose exec app sh -c 'echo $DATABASE_URL'

# Reconnect ke database (akan auto-create dari migrations)
docker-compose exec app go run . migrate:fresh
```

### Port already in use

Jika port 8000, 5432, atau 6379 sudah dipakai:

```bash
# Edit docker-compose.yml:
services:
  postgres:
    ports:
      - "5433:5432"      # Ubah 5432 ke 5433
  
  redis:
    ports:
      - "6380:6379"      # Ubah 6379 ke 6380
  
  app:
    ports:
      - "8001:8000"      # Ubah 8000 ke 8001

# Update DATABASE_URL dan REDIS_URL di .env
DATABASE_URL=postgres://postgres@postgres:5433/jobhub
REDIS_URL=redis://redis:6380
```

### Volume permission issues (Linux)

```bash
# Fix data directory ownership
sudo chown -R $USER:$USER postgres_data redis_data
```

---

## Cleanup

### Stop Services (keep data)

```bash
docker-compose stop
```

### Stop & Remove Containers (keep volumes)

```bash
docker-compose down
```

### Full Cleanup (remove everything)

```bash
# Remove containers, volumes, networks
docker-compose down -v

# Remove unused images
docker image prune -a
```

---

## Production Deployment

Untuk production, gunakan `Dockerfile.prod` (bukan Dockerfile.dev):

```dockerfile
# Buat Dockerfile.prod dengan multi-stage build
FROM golang:1.27-alpine AS builder
# ... build stage ...

FROM alpine:3.20
# ... runtime stage ...
COPY --from=builder /app/jobhub-api .
# Jangan copy source files
# No hot reload, optimized for production
```

Dan use `docker-compose.prod.yml` dengan:
- No volume mounts
- Resource limits
- Production environment
- Proper logging
- Health checks

---

## Useful Commands Reference

```bash
# Build & start
docker-compose up -d --build

# Stop all
docker-compose stop

# View running services
docker-compose ps

# Execute command
docker-compose exec <service> <command>

# View logs
docker-compose logs -f [service]

# Rebuild specific service
docker-compose build --no-cache app

# Remove everything
docker-compose down -v

# Scale service (not applicable untuk app, tapi contoh)
docker-compose up -d --scale worker=3
```

---

## Additional Resources

- [Docker Documentation](https://docs.docker.com/)
- [Docker Compose Documentation](https://docs.docker.com/compose/)
- [PostgreSQL with pgvector](https://github.com/pgvector/pgvector)
- [Redis Documentation](https://redis.io/documentation)
- [Laravel for Go](https://go.laravel.com/)
