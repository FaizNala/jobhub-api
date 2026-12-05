# Swagger & OpenAPI Documentation - Job Hunter AI Phase 1 API

## 📚 Available Documentation

### 1. **Swagger 2.0 (YAML)** 
📄 **File**: `docs/swagger.yaml`  
- 28 endpoints fully documented
- Request/response schemas
- Error responses
- Authentication (Bearer JWT)

### 2. **OpenAPI 3.1 (YAML)**
📄 **File**: `docs/openapi.yaml`  
- Modern OpenAPI 3.1 specification
- Complete endpoint definitions
- Advanced features (components, examples)

### 3. **Swagger 2.0 (JSON)**
📄 **File**: `docs/swagger.json`  
- Swagger 2.0 format (Swagger UI compatible)
- Same as swagger.yaml but in JSON format

---

## 🎯 Viewing API Documentation

### Option 1: Swagger UI (Browser-Based) 🌐

#### Setup Swagger UI Server

```bash
# Install swaggo (if not already installed)
go install github.com/swaggo/swag/cmd/swag@latest

# Generate Swagger docs from code comments (future phase)
# swag init

# Or use online Swagger UI with local file:
# Download Swagger UI HTML from: https://github.com/swagger-api/swagger-ui/releases
# Place swagger.yaml in docs/ folder
# Open: https://petstore.swagger.io/?url=http://localhost:8000/docs/swagger.yaml
```

#### Run with Docker Compose

```bash
# Add Swagger service to docker-compose.yml (TODO)
docker-compose up -d swagger-ui

# Access: http://localhost:8080
```

#### Manual Setup

1. **Copy swagger.yaml to web server:**
   ```bash
   # Serve docs folder with simple HTTP server
   cd docs/
   python3 -m http.server 3000
   
   # Or with Node.js http-server
   npx http-server -p 3000
   ```

2. **Use online Swagger UI:**
   - Go to: https://petstore.swagger.io/
   - Paste URL: `http://localhost:3000/swagger.yaml`
   - Click "Explore"

3. **Or use Redoc (alternative UI):**
   - Go to: https://redoc.ly/?url=http://localhost:3000/swagger.yaml
   - Displays in read-only format

---

### Option 2: Postman Collection 📮

#### Import to Postman

1. Download `swagger.yaml` or `swagger.json`
2. Open Postman → **Import**
3. Select the YAML/JSON file
4. Collection auto-generated with all endpoints

**Benefits:**
- Full testing environment
- Save requests
- Run test suites
- Environment variables support

---

### Option 3: Command Line (curl) 🖥️

```bash
# View all endpoints
cat docs/swagger.yaml | grep -E "^\s+/v1"

# Request OTP
curl -X POST http://localhost:8000/v1/auth/email/request \
  -H "Content-Type: application/json" \
  -d '{"email":"test@example.com"}'

# Verify OTP
curl -X POST http://localhost:8000/v1/auth/email/verify \
  -H "Content-Type: application/json" \
  -d '{
    "email":"test@example.com",
    "code":"123456",
    "device":"iPhone13"
  }'
```

---

### Option 4: IDE Plugins 🔌

#### VS Code
1. Install "OpenAPI (Swagger) Editor" extension
2. Open `docs/swagger.yaml`
3. Right-click → "Preview Swagger"

#### IntelliJ / WebStorm
1. Built-in Swagger support
2. Open `docs/swagger.yaml`
3. Right-click → "Show OpenAPI Specification View"

---

## 📋 Documentation Structure

### swagger.yaml (Swagger 2.0)
```yaml
swagger: '2.0'
info:
  title: Job Hunter AI - Phase 1 API
  version: 1.0.0-alpha

host: localhost:8000
basePath: /v1

paths:
  /auth/email/request:
    post: {...}
  /auth/email/verify:
    post: {...}
  /deck:
    get: {...}
  ...

definitions:
  User: {...}
  AuthResponse: {...}
  DeckCard: {...}
  ...

responses:
  BadRequest: {...}
  Unauthorized: {...}
  ...
```

### Key Features Documented

#### 1️⃣ Authentication (4 endpoints)
- POST `/auth/email/request` - Request OTP
- POST `/auth/email/verify` - Verify OTP & login/create
- POST `/auth/refresh` - Refresh token (rotation)
- POST `/auth/logout` - Logout

#### 2️⃣ Profile (5 endpoints)
- GET `/me` - Get user profile
- PATCH `/me` - Update profile
- DELETE `/me` - Soft delete account
- GET/PUT `/me/preferences` - Preferences management
- GET/DELETE `/me/sessions/{id}` - Session management

#### 3️⃣ Deck (4 endpoints)
- GET `/deck` - Pending cards with quota info
- POST `/deck/{matchId}/pass` - Swipe left (atomic)
- POST `/deck/{matchId}/track` - Swipe right (atomic)
- POST `/deck/undo` - Undo last swipe

#### 4️⃣ Applications (7 endpoints)
- GET `/applications` - List with filters & counts
- POST `/applications` - Create manual
- GET `/applications/{id}` - Details
- PATCH `/applications/{id}` - Update stage
- DELETE `/applications/{id}` - Delete
- GET `/applications/{id}/events` - Event history

#### 5️⃣ Jobs (1 endpoint)
- GET `/jobs/{id}` - Job details with user context

#### 6️⃣ Resumes (7 endpoints)
- GET/POST `/resumes` - List & create
- GET/PUT/DELETE `/resumes/{id}` - CRUD
- GET `/resumes/{id}/ats-preview` - ATS format
- POST `/resumes/{id}/make-master` - Promote to master

#### 7️⃣ Credits (1 endpoint)
- GET `/credits` - Balance & recent ledger

#### 8️⃣ Home (1 endpoint)
- GET `/home` - Dashboard data

#### 9️⃣ System (1 endpoint)
- GET `/healthz` - Liveness probe

---

## 🔐 Security & Headers

### Authentication
All endpoints (except `/auth/email/*` dan `/healthz`) require:
```
Authorization: Bearer {access_token}
```

### Idempotency
Write endpoints support:
```
Idempotency-Key: {unique-uuid}
```

For safe request retry without duplicate effects.

### Response Headers
```
X-Request-Id: {request-id}  # For tracking
Content-Type: application/json
```

---

## 📊 Response Formats

### Success Response
```json
{
  "data": { ... },
  "pagination": {
    "limit": 20,
    "next_cursor": "...",
    "has_more": true
  }
}
```

### Error Response
```json
{
  "error": {
    "code": "invalid_otp",
    "message": "Invalid OTP code",
    "details": {
      "attempts_remaining": 4
    }
  }
}
```

### Status Codes
| Code | Meaning |
|------|---------|
| 200 | OK |
| 201 | Created |
| 202 | Accepted |
| 204 | No Content |
| 400 | Bad Request |
| 401 | Unauthorized |
| 403 | Forbidden |
| 404 | Not Found |
| 409 | Conflict |
| 422 | Validation Failed |
| 429 | Too Many Requests |
| 500 | Internal Server Error |

---

## 🚀 Example Workflow

### Complete OTP → Deck → Track Flow

```yaml
# 1. Request OTP
POST /v1/auth/email/request
Content-Type: application/json

{
  "email": "user@example.com"
}

# Response: 202 Accepted
# Log output: "[DEV] OTP Code for user@example.com: 123456"

---

# 2. Verify & Login
POST /v1/auth/email/verify
Content-Type: application/json

{
  "email": "user@example.com",
  "code": "123456",
  "device": "iPhone13"
}

# Response: 200 OK
# Headers: X-Request-Id: uuid-123

{
  "data": {
    "access_token": "eyJ0eXAiOiJKV1QiLCJhbGc...",
    "refresh_token": "a1b2c3d4e5f6...",
    "user": {
      "id": "user-uuid-123",
      "email": "user@example.com",
      "name": "user@example.com",
      "locale": "id",
      "timezone": "UTC"
    },
    "is_new_user": true
  }
}

---

# 3. Get Home Dashboard
GET /v1/home
Authorization: Bearer eyJ0eXAiOiJKV1QiLCJhbGc...
X-Request-Id: uuid-456

# Response: 200 OK

{
  "data": {
    "today_pick": null,
    "deck_badge": {
      "total_pending": 0,
      "quota_remaining": 20
    },
    "schedule": [],
    "pipeline": {
      "all": 0,
      "scouted": 0,
      "shortlist": 0,
      ...
    },
    "cv_readiness": null
  }
}

---

# 4. Get Deck Cards
GET /v1/deck?limit=20
Authorization: Bearer eyJ0eXAiOiJKV1QiLCJhbGc...

# Response: 200 OK

{
  "data": [
    {
      "match_id": "match-123",
      "score": 8.5,
      "reasons": {
        "skills_match": 0.9,
        "location": 0.8
      },
      "job": {
        "id": "job-456",
        "title": "Senior Backend Engineer",
        "company": {
          "id": "co-789",
          "name": "Tech Corp",
          "logo_url": "https://..."
        },
        "location": "Jakarta",
        "work_model": "hybrid",
        "salary_min": 150000000,
        "salary_max": 250000000,
        "currency": "IDR",
        "tags": ["golang", "postgresql"],
        "seniority": "senior"
      }
    }
  ],
  "pagination": {
    "limit": 20,
    "next_cursor": null,
    "has_more": false
  },
  "quota": {
    "used": 0,
    "limit": 20,
    "remaining": 20,
    "resets_at": "2026-12-05T23:59:59Z"
  }
}

---

# 5. Track Job (Save to Kanban)
POST /v1/deck/match-123/track
Authorization: Bearer eyJ0eXAiOiJKV1QiLCJhbGc...
Idempotency-Key: uuid-unique-123
Content-Type: application/json

{}

# Response: 200 OK

{
  "data": {
    "match": {
      "id": "match-123",
      "status": "tracked",
      "acted_at": "2026-12-05T09:02:33Z"
    },
    "application": {
      "id": "app-123",
      "stage": "shortlist",
      "created_at": "2026-12-05T09:02:33Z"
    },
    "quota": {
      "used": 1,
      "limit": 20,
      "remaining": 19,
      "resets_at": "2026-12-05T23:59:59Z"
    }
  }
}

---

# 6. List Applications
GET /v1/applications?stage=shortlist&limit=20
Authorization: Bearer eyJ0eXAiOiJKV1QiLCJhbGc...

# Response: 200 OK

{
  "data": [
    {
      "id": "app-123",
      "stage": "shortlist",
      "job": {
        "id": "job-456",
        "title": "Senior Backend Engineer",
        ...
      },
      "match_score": 8.5,
      "notes": null,
      "next_event_at": null,
      "created_at": "2026-12-05T09:02:33Z"
    }
  ],
  "pagination": {
    "limit": 20,
    "next_cursor": null,
    "has_more": false
  },
  "counts": {
    "all": 1,
    "scouted": 0,
    "shortlist": 1,
    "applied": 0,
    "interview": 0,
    "offer": 0,
    "rejected": 0
  }
}

---

# 7. Update Application Stage
PATCH /v1/applications/app-123
Authorization: Bearer eyJ0eXAiOiJKV1QiLCJhbGc...
Content-Type: application/json

{
  "stage": "applied",
  "applied_at": "2026-12-05T09:02:33Z",
  "notes": "Applied via LinkedIn"
}

# Response: 200 OK

{
  "data": {
    "application": {
      "id": "app-123",
      "stage": "applied",
      "notes": "Applied via LinkedIn",
      "applied_at": "2026-12-05T09:02:33Z",
      "updated_at": "2026-12-05T09:02:33Z"
    },
    "event": {
      "id": "evt-123",
      "type": "stage_changed",
      "from_stage": "shortlist",
      "to_stage": "applied",
      "created_at": "2026-12-05T09:02:33Z"
    }
  }
}
```

---

## 🔄 Pagination

All list endpoints support cursor-based pagination:

```bash
# First page
GET /v1/applications?limit=20

# Next page
GET /v1/applications?limit=20&cursor={next_cursor_from_response}

# Response includes:
{
  "pagination": {
    "limit": 20,
    "next_cursor": "cursor-abc123",  # Use for next request
    "has_more": true                 # true = more pages available
  }
}
```

---

## ✅ Quick Reference

### All 28 Endpoints at a Glance

```
AUTH (4)
├─ POST   /auth/email/request         Request OTP
├─ POST   /auth/email/verify          Verify OTP & login
├─ POST   /auth/refresh               Refresh token
└─ POST   /auth/logout                Logout

PROFILE (6)
├─ GET    /me                         Get profile
├─ PATCH  /me                         Update profile
├─ DELETE /me                         Delete account
├─ GET    /me/preferences             Get preferences
├─ PUT    /me/preferences             Update preferences
└─ GET/DELETE /me/sessions/{id}       Manage sessions

DECK (4)
├─ GET    /deck                       Get cards
├─ POST   /deck/{id}/pass             Pass job
├─ POST   /deck/{id}/track            Track job
└─ POST   /deck/undo                  Undo last

APPLICATIONS (7)
├─ GET    /applications               List apps
├─ POST   /applications               Create app
├─ GET    /applications/{id}          Get app
├─ PATCH  /applications/{id}          Update app
├─ DELETE /applications/{id}          Delete app
├─ GET    /applications/{id}/events   Get events
└─ POST   /applications/{id}/apply    Apply (AI)

JOBS (1)
└─ GET    /jobs/{id}                  Get job details

RESUMES (7)
├─ GET    /resumes                    List resumes
├─ POST   /resumes                    Create resume
├─ GET    /resumes/{id}               Get resume
├─ PUT    /resumes/{id}               Update resume
├─ DELETE /resumes/{id}               Delete resume
├─ GET    /resumes/{id}/ats-preview   ATS preview
└─ POST   /resumes/{id}/make-master   Make master

CREDITS (1)
└─ GET    /credits                    Get balance

HOME (1)
└─ GET    /home                       Dashboard

SYSTEM (1)
└─ GET    /healthz                    Health check
```

---

## 📞 Support

- **Swagger File**: `docs/swagger.yaml` (Swagger 2.0)
- **OpenAPI File**: `docs/openapi.yaml` (OpenAPI 3.1)
- **Online Viewers**: Swagger UI, Redoc, Postman
- **Status**: Phase 1 complete - 28 endpoints documented

---

**Last Updated**: 2026-12-05 09:02 UTC  
**Format**: Swagger 2.0 (yaml, json) + OpenAPI 3.1 (yaml)  
**Coverage**: 100% of Phase 1 endpoints
