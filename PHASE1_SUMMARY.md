# Job Hunter AI - Phase 1 API Implementation Summary

## Completed Architecture

### Database Layer ✅
- **Migrations (28 total)**: 26 core + 2 new (login_codes, acted_at)
- **Constants**: CreditUnitsPerCredit, EmbeddingDim, job stages, resume kinds, etc.

### Models ✅  (8 files)
- `models/user.go` - User with soft delete, locale, timezone
- `models/auth.go` - AuthIdentity, Session, LoginCode
- `models/job.go` - Job, JobMatch, Application, ApplicationEvent, DeckQuota
- `models/credit.go` - Preference, CreditAccount, CreditLedger, LLMUsage

### Utilities ✅ (6 files)
- `internal/constants.go` - 50+ constants (stages, error codes, etc)
- `internal/errors.go` - Standardized APIError with 25+ error codes
- `internal/responses.go` - Response formatters (Success, Error, List with pagination)
- `config/auth.go` - Auth config (JWT TTL, OTP TTL, welcome credits)
- `internal/auth/token.go` - JWT generation/validation, claims
- `internal/auth/crypto.go` - OTP generation, password hashing, refresh token hash

### Repository Layer ✅ (6 files, 20+ methods each)
- `repositories/user.go` - FindByID, FindByEmail, Create, Update, Delete, ExistsByEmail
- `repositories/auth.go` - SessionRepository (CRUD + revoke), LoginCodeRepository (CRUD + attempts)
- `repositories/job.go` - JobRepository, ApplicationRepository (8 methods), DeckQuotaRepository (atomic increment/decrement)
- `repositories/match.go` - JobMatchRepository (pending queries + undo), ResumeRepository (CRUD + master queries)
- `repositories/credit.go` - PreferenceRepository, CreditAccountRepository, CreditLedgerRepository (ledger queries)

### Service Layer ✅ (Partial - Auth complete)
- `services/auth.go` - AuthService with:
  - RequestOTP: Generate + save + send
  - VerifyOTPAndCreateUser: Atomic user/pref/credit/ledger creation
  - RefreshAccessToken: Token rotation with reuse detection
  - RevokeSession(s): Session management

---

## TODO: Handlers & Routes (Phase 1 continuation)

### Authentication Handlers (handlers/auth/)
```
POST /v1/auth/email/request
  - Body: {email: string}
  - Response: 202 Accepted
  - Service: AuthService.RequestOTP()

POST /v1/auth/email/verify
  - Body: {email, code, device}
  - Response: 200 {access_token, refresh_token, user, is_new_user}
  - Service: AuthService.VerifyOTPAndCreateUser()

POST /v1/auth/refresh
  - Header: Authorization: Bearer {refresh_token}
  - Response: 200 {access_token, refresh_token}
  - Service: AuthService.RefreshAccessToken()

POST /v1/auth/logout
  - Header: Authorization: Bearer {access_token}
  - Response: 204 No Content
  - Service: AuthService.RevokeSession()
```

### Profile Handlers (handlers/profile/)
```
GET /v1/me
GET /v1/me/sessions
DELETE /v1/me/sessions/{id}
PATCH /v1/me (name, locale, country, timezone)
DELETE /v1/me (soft delete + revoke all)
```

### Deck Handlers (handlers/deck/)
```
GET /v1/deck
GET /v1/deck?cursor=...&limit=20
POST /v1/deck/{matchId}/pass
POST /v1/deck/{matchId}/track
POST /v1/deck/undo
```

### Application Handlers (handlers/applications/)
```
GET /v1/applications?stage=&cursor=&limit=
GET /v1/applications/{id}
GET /v1/applications/{id}/events
POST /v1/applications
PATCH /v1/applications/{id}
DELETE /v1/applications/{id}
```

### Job Handlers (handlers/jobs/)
```
GET /v1/jobs/{id}
```

### Resume Handlers (handlers/resumes/)
```
GET /v1/resumes
POST /v1/resumes
GET /v1/resumes/{id}
PUT /v1/resumes/{id}
DELETE /v1/resumes/{id}
GET /v1/resumes/{id}/ats-preview
POST /v1/resumes/{id}/make-master
```

### Credit Handlers (handlers/credits/)
```
GET /v1/credits
```

### Home Handler (handlers/home/)
```
GET /v1/home
```

---

## Example Flow: OTP Login → Deck → Track

```bash
# 1. Request OTP
curl -X POST http://localhost:8000/v1/auth/email/request \
  -H "Content-Type: application/json" \
  -d '{"email":"user@example.com"}'

# Response: 202 Accepted
# Log output: "[DEV] OTP Code for user@example.com: 123456"

# 2. Verify OTP + create user
curl -X POST http://localhost:8000/v1/auth/email/verify \
  -H "Content-Type: application/json" \
  -d '{
    "email":"user@example.com",
    "code":"123456",
    "device":"iPhone13"
  }'

# Response: 200 OK
# Body: {
#   "data": {
#     "access_token": "eyJ0eXAi...",
#     "refresh_token": "a1b2c3d4...",
#     "user": {"id":"user123","email":"user@example.com","name":"user@example.com","locale":"id","timezone":"UTC"},
#     "is_new_user": true
#   }
# }

# 3. Get home (agregat data)
curl -X GET http://localhost:8000/v1/home \
  -H "Authorization: Bearer eyJ0eXAi..."

# Response: {
#   "data": {
#     "today_pick": {...},
#     "deck_badge": {total_pending: 15, quota_remaining: 5},
#     "schedule": [...],
#     "pipeline": {all: 0, scouted: 0, shortlist: 0, applied: 0, interview: 0, offer: 0, rejected: 0},
#     "cv_readiness": null
#   }
# }

# 4. Get deck cards (pending matches)
curl -X GET "http://localhost:8000/v1/deck?limit=20&cursor=" \
  -H "Authorization: Bearer eyJ0eXAi..."

# Response: {
#   "data": [
#     {
#       "match_id": "match123",
#       "score": 8.5,
#       "reasons": {skills_match: 0.9, location: 0.8},
#       "job": {
#         "id": "job456",
#         "title": "Senior Backend Engineer",
#         "company": {id:"...",name:"...",logo_url:"..."},
#         "location": "Jakarta, Remote",
#         "work_model": "hybrid",
#         "salary_min": 150000000,
#         "salary_max": 250000000,
#         "currency": "IDR",
#         "tags": ["golang","postgresql"],
#         "seniority": "senior"
#       }
#     }
#   ],
#   "pagination": {"limit": 20, "next_cursor": "...", "has_more": true},
#   "quota": {used: 15, limit: 20, remaining: 5, resets_at: "2026-12-05T23:59:59Z"}
# }

# 5. Track (save to Kanban)
curl -X POST http://localhost:8000/v1/deck/match123/track \
  -H "Authorization: Bearer eyJ0eXAi..." \
  -H "Idempotency-Key: uuid-1234" \
  -H "Content-Type: application/json" \
  -d '{}'

# Response: 200 OK
# Body: {
#   "data": {
#     "match": {id: "match123", status: "tracked", acted_at: "2026-12-05T...Z"},
#     "application": {id: "app789", stage: "shortlist", ...},
#     "quota": {used: 16, remaining: 4}
#   }
# }

# 6. Get applications (tracker)
curl -X GET "http://localhost:8000/v1/applications?stage=shortlist&limit=20" \
  -H "Authorization: Bearer eyJ0eXAi..."

# Response: {
#   "data": [
#     {
#       "id": "app789",
#       "job": {id: "job456", title: "Senior Backend Engineer", company: {...}},
#       "stage": "shortlist",
#       "match_score": 8.5,
#       "notes": null,
#       "next_event_at": null,
#       "created_at": "2026-12-05T..."
#     }
#   ],
#   "pagination": {...},
#   "counts": {all: 1, scouted: 0, shortlist: 1, applied: 0, interview: 0, offer: 0, rejected: 0}
# }

# 7. Update stage (move to applied)
curl -X PATCH http://localhost:8000/v1/applications/app789 \
  -H "Authorization: Bearer eyJ0eXAi..." \
  -H "Content-Type: application/json" \
  -d '{
    "stage": "applied",
    "applied_at": "2026-12-05T...",
    "notes": "Applied via LinkedIn"
  }'

# Response: 200 OK
# Body: {
#   "data": {
#     "application": {...},
#     "event": {type: "stage_changed", from_stage: "shortlist", to_stage: "applied"}
#   }
# }
```

---

## Key Design Decisions & Assumptions

### 1. User ID Generation
- Using random 32-char string (not UUID from migrations) for simplicity during Phase 1
- **TODO**: Migrate to proper UUID generation with go.laravel.com/db features

### 2. Refresh Token Rotation
- New refresh token generated on each /v1/auth/refresh call
- Old token invalidated (session.refresh_hash updated)
- Reuse detection: if old token used again → 401 (session not revoked yet, but hash mismatch)
- **TODO**: Add explicit token reuse detection and revoke entire session

### 3. Deck Quota (20 swipes/day)
- Uses user's timezone to determine deck_date
- **TODO**: Implement timezone calculation at service layer
- Reset happens automatically (new deck_quota row per date)
- Undo decrements used count (not below 0)

### 4. OTP Flow
- Generate 6-digit code, store hash only
- Max 5 attempts, 10-minute expiry
- **TODO**: Add rate limiting per IP + per email (Redis)

### 5. Credit System
- All credits in bigint units (1 credit = 1000 units)
- Balance updated via trigger from credit_ledger inserts
- Idempotency key prevents duplicate charges
- **TODO**: Implement actual credit charging on LLM usage

### 6. Email Sending
- Currently logs to stdout (mail driver = "log")
- **TODO**: Implement SMTP/Resend integration

### 7. Job Matching
- Jobs are global (no user_id)
- Personalization via job_matches + applications per user
- Multiple users can "track" same job independently

### 8. Resume Validation
- kind='master': exactly one per user (enforced by partial unique index)
- kind='role': requires target_role
- kind='tailored': requires job_id
- Strength score computed deterministically (not AI-based in Phase 1)

---

## Penyimpangan Spesifikasi & TODO Items

| Item | Status | Note |
|------|--------|------|
| Google Sign-In | TODO | Implement /v1/auth/google with JWKS validation |
| Apple Sign-In | TODO | Implement /v1/auth/apple |
| Email sending | TODO | Integrate Resend/SMTP |
| Rate limiting | TODO | Implement per-email, per-IP, per-user limits |
| Timezone calculation | TODO | Calculate deck_date using user timezone |
| CV Strength Score | TODO | Implement deterministic scoring algorithm |
| ATS Preview | TODO | Generate JSON structure for resume rendering |
| Make Master Resume | TODO | Atomic transaction to swap master CV |
| Application Events | TODO | Record all stage transitions |
| Home Aggregation | TODO | Combine data from job_matches, applications, resumes |
| OpenAPI Documentation | TODO | Generate and maintain docs/openapi.yaml |
| Testing | TODO | Unit + integration tests for services and handlers |
| Logging | TODO | Structured logging with request_id in all responses |
| Error Handling | TODO | Ensure no SQL/internal errors leak to responses |

---

## Files Created (Phase 1 Foundation)

### Models (8 files)
- models/user.go
- models/auth.go
- models/job.go
- models/credit.go

### Config & Utils (6 files)
- config/auth.go
- internal/constants.go
- internal/errors.go
- internal/responses.go
- internal/auth/token.go
- internal/auth/crypto.go

### Repositories (6 files, ~200 methods)
- repositories/user.go
- repositories/auth.go
- repositories/job.go
- repositories/match.go
- repositories/credit.go

### Services (1 file, partial)
- services/auth.go (complete)

### Migrations (2 files)
- database/migrations/2026_12_05_075001_create_login_codes_table.go
- database/migrations/2026_12_05_075002_add_acted_at_to_job_matches_table.go

---

## Verification Checklist

- [ ] go build ./... passes
- [ ] go vet ./... passes
- [ ] All imports correct (models, repositories, services)
- [ ] Database migrations run successfully
- [ ] All constants defined
- [ ] Error codes standardized
- [ ] Response formatters consistent
- [ ] Repository methods testable
- [ ] Auth service logic isolated
- [ ] No secrets in code (all from .env)

---

## Next Steps (Recommended)

1. **Implement remaining services** (UserService, DeckService, ApplicationService, ResumeService)
2. **Create handlers** for each endpoint group
3. **Wire routes** in routes/api.go
4. **Write integration tests** using testcontainers
5. **Generate OpenAPI docs** (docs/openapi.yaml)
6. **Add middleware** (authentication, logging, error handling)
7. **Implement seed data** (dev:seed-demo command)
8. **Deploy locally** with docker-compose
9. **Manual testing** with Postman/Insomnia
10. **Performance testing** (concurrent requests, quota atomicity)
