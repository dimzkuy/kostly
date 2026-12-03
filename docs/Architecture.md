# Kostly — System Architecture

**Version:** 2.2  
**Status:** Approved Baseline — Firebase Authentication Migration Alignment  
**Last updated:** 3 December 2026  

---

## 1. Architecture Overview

Kostly is organized as a monorepo containing a universal cross-platform frontend, a Go modular monolith backend, and centralized technical documentation.

```
┌────────────────────────────────────────────────────────────────────────┐
│                        Universal Client Tier                           │
│       React Native + Expo (Web, Android, iOS) Single Codebase          │
└───────────┬─────────────────────────────┬──────────────────────────────┘
            │                             │
  Auth & Firebase ID Tokens     API Requests (Bearer Firebase ID Token)
            │                             │
            ▼                             ▼
┌───────────────────────────┐   ┌────────────────────────────────────────┐
│  Firebase Authentication  │   │               Go Backend               │
│  - Email/Password Auth    │   │  - Gin HTTP Router                     │
│  - Email Verification     │   │  - Firebase ID Token Verification      │
│  - Password Recovery      │   │  - Profile Provisioning & Authz        │
└───────────────────────────┘   │  - Modular Monolith & Business Logic   │
                                │  - Outbox Notification Dispatcher      │
┌───────────────────────────┐   └───────────────────┬────────────────────┘
│       Supabase BaaS       │                       │
│  - Supabase PostgreSQL    │◄──────────────────────┘
│  - Supabase Storage       │   Privileged Connection (pgxpool) & Storage API
└───────────────────────────┘
```

- **Frontend:** React Native + Expo + TypeScript + Expo Router (universal responsive UI for Web, Android, iOS).
- **Backend:** Go modular monolith using the Gin web framework.
- **Authentication:** Firebase Authentication for identity, credential management, email verification, password recovery, and ID token issuance.
- **Database:** PostgreSQL hosted on Supabase, managed via Go backend with `pgx/v5` connection pooling and `golang-migrate` for schema migrations.
- **Storage:** Supabase Storage with dedicated public buckets (listings) and private buckets (report proof attachments, avatars), mediated by the Go backend.
- **API Style:** RESTful JSON API versioned under `/api/v1`.

---

## 2. Repository Layout

```text
kostly/
├── frontend/                      # Universal Expo application
│   ├── app/                       # Expo Router file-based routes
│   │   ├── _layout.tsx            # Global layout & auth provider
│   │   ├── (auth)/                # Separate Owner & Tenant registration / login
│   │   ├── (owner)/               # Owner dashboard, properties, bookings, reports
│   │   └── (tenant)/              # Tenant explore, bookings, change requests, reports
│   ├── src/
│   │   ├── components/            # UI components (cards, forms, dialogs)
│   │   ├── features/              # Domain features & screens
│   │   ├── hooks/                 # Custom React hooks
│   │   ├── services/              # API clients calling Go backend
│   │   ├── types/                 # Shared TypeScript models
│   │   └── utils/                 # Formatting & responsive helpers
│   ├── app.json
│   ├── package.json
│   └── tsconfig.json
├── backend/                       # Go modular monolith API
│   ├── cmd/
│   │   └── api/
│   │       └── main.go            # Application lifecycle & graceful shutdown
│   ├── internal/
│   │   ├── config/                # Environment configuration loading & validation
│   │   ├── database/              # PostgreSQL pool initialization (pgxpool)
│   │   ├── middleware/            # CORS, Auth JWT verification, Error recovery
│   │   ├── router/                # Gin engine & route group registry
│   │   ├── modules/               # Domain modules (Handler -> Service -> Repository)
│   │   │   ├── auth/              # Profile, credential & deactivation management
│   │   │   ├── property/          # Properties, facilities & property images
│   │   │   ├── room/              # Rooms & room images
│   │   │   ├── booking/           # Bookings, change requests, expiration & locks
│   │   │   ├── notification/      # In-app alerts, email outbox & preferences
│   │   │   └── report/            # Property reports, evidence photos & owner responses
│   │   └── shared/
│   │       ├── response/          # Standard JSON envelopes ({data}, {error})
│   │       └── validator/         # Custom request validation rules
│   ├── db/
│   │   └── migrations/            # Sequential SQL migrations (golang-migrate)
│   ├── docs/                      # Backend-specific guides (e.g. migrations.md)
│   ├── .env.example
│   ├── go.mod
│   └── go.sum
├── docs/                          # Source of truth specifications
│   ├── PRD.md
│   ├── Architecture.md
│   ├── ERD.md
│   ├── API-Specification.md
│   └── Design.md
├── .gitignore
└── README.md
```

---

## 3. Frontend Architecture

### Core Stack
- **Framework:** Expo (React Native) with React Native Web support.
- **Navigation:** Expo Router with platform-agnostic file-based routing.
- **Server State & Caching:** TanStack Query (`@tanstack/react-query`) for API fetching, caching, and optimistic updates.
- **Client State:** Zustand for lightweight client-only states (e.g., active filters, responsive navigation states).
- **Forms & Validation:** React Hook Form with Zod schemas.
- **Auth Client:** Firebase JavaScript SDK (`firebase/auth`) solely for authentication, session persistence, email verification, password recovery, and ID token retrieval (`getReactNativePersistence(AsyncStorage)` on native, `browserLocalPersistence` in web browsers, and `inMemoryPersistence` during SSR).
- **Sensitive Storage:** AsyncStorage / Expo SecureStore for mobile platforms; browser persistence for web (with SSR-safe guards).

### Responsive UI Strategy
- Breakpoints: Mobile (< 768px), Tablet (768px–1023px), Desktop (≥ 1024px).
- Navigation adapts dynamically: bottom tab bar on mobile, persistent collapsible sidebar on desktop.
- Single codebase renders natively on iOS/Android and in modern web browsers without dual code paths for business logic.

---

## 4. Backend Architecture: Modular Monolith

The backend uses a strict **Layered Modular Monolith** pattern:

```
HTTP Request ──► [Gin Middleware: Auth/CORS/Recovery]
                       │
                       ▼
             [Module HTTP Handler]
                       │ (Validates input, extracts User Claims)
                       ▼
             [Module Service Layer]
                       │ (Enforces role rules, ownership, business invariants, transactions)
                       ▼
            [Module Repository Layer]
                       │ (Executes SQL queries via pgx)
                       ▼
              [Supabase PostgreSQL]
```

### Architectural Invariants:
1. **Dependency Injection:** Handlers, Services, and Repositories are wired via explicit constructor parameters.
2. **Layer Isolation:** Handlers never touch SQL or database pools; Services never inspect HTTP contexts (`gin.Context`); Repositories never make business decisions.
3. **Internal Package Protection:** Modules reside inside `internal/modules/` and cannot be imported by external Go applications.
4. **Cross-Module Communication:** Modules interact via exposed Service interfaces or shared domain events, never by reaching into another module's repository or database tables directly.

---

## 5. Authentication, Authorization & Identity Lifecycle

### 5.1. Registration & Profile Provisioning Flow
```mermaid
sequenceDiagram
    autonumber
    actor User as User (Owner or Tenant)
    participant Client as Frontend (Expo)
    participant FBAuth as Firebase Auth
    participant GoAPI as Go Backend
    participant DB as Supabase PostgreSQL

    User->>Client: Submit Registration Form (Email, Password, Role, Full Name)
    Client->>FBAuth: createUserWithEmailAndPassword(email, password)
    FBAuth-->>Client: Firebase User (uid) + ID Token
    Client->>FBAuth: sendEmailVerification()
    FBAuth-->>User: Verification Email Dispatched
    User->>FBAuth: Click Verification Link in Email (email_verified = true)
    User->>Client: Sign In / Refresh ID Token
    Client->>FBAuth: getIdToken(true)
    FBAuth-->>Client: Firebase ID Token (uid, email_verified: true)
    Client->>GoAPI: Provision / Fetch Profile (Authorization: Bearer <Firebase ID Token>)
    GoAPI->>GoAPI: Verify Firebase ID Token & email_verified == true
    GoAPI->>DB: Upsert / Lookup public.profiles WHERE firebase_uid = uid
    Note over GoAPI,DB: Validate role IN ('OWNER', 'TENANT'); assign internal profiles.id (UUID)
    GoAPI-->>Client: Return profile {id, role, full_name, email_verified: true}
```

> [!NOTE]
> The exact backend profile provisioning endpoint path and request payload contract (e.g., whether provisioning happens via a dedicated registration/provisioning endpoint or on first verified API call) is an open implementation decision requiring final confirmation in `API-Specification.md`.

### 5.2. Backend-Controlled Provisioning & Legacy Trigger Deprecation
- **Target Architecture (Firebase Auth):** Profile provisioning is controlled by the Go backend rather than a database trigger on `auth.users`:
  1. The Go backend verifies the caller's Firebase ID Token and confirms `email_verified == true` (unless an explicit pre-verification provisioning flow is approved).
  2. The backend validates that the requested role is strictly `OWNER` or `TENANT`.
  3. The backend inserts or links the `public.profiles` row using `firebase_uid` (storing the Firebase UID) and generates/preserves `public.profiles.id` (`uuid`) for all domain foreign keys.
- **Legacy / Transitional Supabase Trigger (Deprecated):** The existing `public.handle_new_user()` function and `on_auth_user_created` trigger on `auth.users` (in `000001_init_schema.up.sql`) belong to the legacy Supabase Auth flow. They are **deprecated** for new Firebase-authenticated users and remain only as transitional database objects until Supabase Auth is fully retired.

### 5.3. Email Verification Enforcement
1. **Frontend Gate:** If the Firebase user's `emailVerified` state is `false`, Expo Router redirects immediately to `/(auth)/verify-pending` (or the verification gate screen).
2. **Backend Gate:** `middleware.RequireVerifiedUser()` verifies the Firebase ID Token and checks the `email_verified` claim. If `email_verified` is not `true`, the request is aborted with `403 FORBIDDEN` (`code: "EMAIL_VERIFICATION_REQUIRED"`).

### 5.4. Account Deactivation & Email Reuse Architecture
- **Permanent Deactivation:** When an account with booking history requests deletion, the `public.profiles` row is flagged `is_active = false` and `deactivated_at = now()`.
- **Preserving Foreign Key Integrity:** `public.profiles.id` is never physically deleted so that historical bookings, change requests, and reports retain relational integrity.
- **Firebase Email Reuse Handling:** Firebase Authentication enforces email uniqueness per user account. To allow a user to re-register with the same email after deactivating their old account:
  - The Go backend administrative service uses the **Firebase Admin SDK** to disable/update (e.g., tombstone/alias email) or delete the deactivated Firebase user account, freeing the email address for new signups.
  - When the user registers anew, Firebase creates a new `firebase_uid`, and the Go backend provisions a brand new `public.profiles` record (`id` UUID), keeping historical records permanently tied to the old `profiles.id`.
  - *(Legacy note: The previous Supabase Admin API `auth.users` tombstone mechanism is deprecated.)*

---

## 6. Database Connectivity & Security Strategy

### 6.1. Connection Architecture
- The Go backend connects via `pgxpool` using the database administrative connection string (`DATABASE_URL`).
- Connection limits and lifecycles are tuned for cloud resilience:
  - `MaxConns: 10`, `MinConns: 2`
  - `MaxConnLifetime: 30 minutes`, `MaxConnIdleTime: 5 minutes`
  - Health check period: `1 minute`.

### 6.2. Role-Based Access Control vs. Supabase RLS
- The Go backend connects as the privileged PostgreSQL user (`postgres`). By PostgreSQL design, superuser/privileged connections bypass Row Level Security (RLS) policies by default.
- **Firebase Auth & RLS Boundary:** Firebase ID Tokens do **not** integrate automatically with Supabase PostgreSQL `auth.uid()` RLS policies or Supabase PostgREST. All application database reads and writes must go exclusively through the Go backend.
- **Authoritative Authorization in Go Service Layer:** The backend maps the verified `firebase_uid` to the internal `public.profiles.id` (`uuid`) and strictly validates:
  - `owner_id == authenticated_profile_id` for all property/room/decision operations.
  - `tenant_id == authenticated_profile_id` for all booking submissions, cancellations, and change requests.
  - Strips confidential fields (e.g. `reporter_id`) before serializing JSON responses.
- **RLS as Defense-in-Depth:** RLS remains enabled on all tables in Supabase with zero public access rules, blocking direct PostgREST access. Whether existing `auth.uid()`-based RLS policies should be removed/redesigned once Supabase Auth is retired is an open architectural decision.

---

## 7. Storage Architecture

Supabase Storage continues to be utilized for all binary image assets. Because Firebase ID Tokens do not grant native Supabase Storage RLS sessions, all private bucket operations and signed URL issuance are mediated by the Go backend.

```
Supabase Storage Buckets
├── properties (Public CDN)
│   └── {property_id}/{image_uuid}.jpg
├── rooms (Public CDN)
│   └── {room_id}/{image_uuid}.jpg
├── avatars (Private Bucket - Signed URLs)
│   └── {profile_id}/avatar.jpg
└── reports (Private Bucket - Signed URLs)
    └── {report_id}/{image_uuid}.jpg
```

1. **Listing Photos (`properties`, `rooms`):** Stored in public buckets to allow fast, cached CDN delivery to browsing tenants.
2. **Sensitive Photos (`reports`, `avatars`):**
   - Stored in strictly **private** buckets.
   - The Go backend validates that the requesting caller is permitted to view the evidence (e.g., filing Tenant, owning Owner, or platform operator).
   - The backend issues short-lived Supabase Storage Signed URLs (e.g., 15-minute expiry).
3. **Lifecycle & Cleanup:** When a property image, room image, or report photo is deleted or replaced, the corresponding object is removed from Supabase Storage via backend storage service hooks.

---

## 8. Booking Concurrency & Consistency Architecture

Booking approval is the most critical transactional operation in Kostly.

```mermaid
sequenceDiagram
    autonumber
    actor Owner as Owner
    participant GoAPI as Go Backend (Service Layer)
    participant DB as PostgreSQL (pgx Transaction)

    Owner->>GoAPI: POST /owner/bookings/{id}/approve
    GoAPI->>DB: BEGIN TRANSACTION (Read Committed)
    GoAPI->>DB: SELECT * FROM bookings WHERE id = $1 FOR UPDATE
    GoAPI->>DB: Validate: status == 'PENDING'
    GoAPI->>DB: SELECT id FROM rooms WHERE id = booking.room_id FOR UPDATE
    Note over DB: Serializes concurrent approvals for this room
    GoAPI->>DB: Check overlap against existing APPROVED bookings:<br/>start_date < requested_end AND requested_start < end_date
    alt Overlap Detected
        GoAPI->>DB: ROLLBACK
        GoAPI-->>Owner: 409 BOOKING_CONFLICT
    else Room is Free
        GoAPI->>DB: UPDATE bookings SET status = 'APPROVED', decided_at = now()
        GoAPI->>DB: INSERT into email_outbox (event: BOOKING_APPROVED)
        GoAPI->>DB: INSERT into notifications (user_id: tenant_id)
        GoAPI->>DB: COMMIT
        Note over DB: GiST Exclusion Constraint serves as final physical safety guard
        GoAPI-->>Owner: 200 OK (Booking Approved)
    end
```

### Multi-Layer Consistency Enforcement:
1. **Application Row-Locking:** Serializes competing requests on the room row (`SELECT ... FOR UPDATE`).
2. **Database Engine Backstop (GiST Exclusion Constraint):**
   ```sql
   ALTER TABLE bookings
   ADD CONSTRAINT bookings_no_overlapping_approved
   EXCLUDE USING gist (
       room_id WITH =,
       daterange(start_date, end_date, '[)') WITH &&
   ) WHERE (status = 'APPROVED');
   ```
   Even under network partitions or distributed race conditions, PostgreSQL guarantees that two approved bookings for the same room can never overlap.
3. **Duplicate Request Prevention:**
   A partial index or constraint prevents a Tenant from creating overlapping pending or approved requests for the exact same room:
   ```sql
   CREATE UNIQUE INDEX idx_bookings_tenant_no_duplicate_active
   ON bookings (tenant_id, room_id, daterange(start_date, end_date, '[)'))
   WHERE (status IN ('PENDING', 'APPROVED'));
   ```

### 72-Hour Expiration Worker
- Pending bookings expire automatically after 72 hours.
- A periodic Go background job (or PostgreSQL `pg_cron` schedule) runs:
  ```sql
  UPDATE bookings
  SET status = 'EXPIRED', updated_at = now()
  WHERE status = 'PENDING' AND created_at < now() - INTERVAL '72 hours';
  ```
- Generates `BOOKING_EXPIRED` notifications for affected tenants.

### 8.4. Property & Room Deletion Reconciliation Architecture
To reconcile the requirements of room hard-deletion with strict property retention:

1. **Room Hard-Deletion with Cascade:**
   - When an owner deletes a room via `DELETE /owner/rooms/{id}`, PostgreSQL executes an `ON DELETE CASCADE` across:
     - `bookings` (and transitively `booking_change_requests`).
     - `room_images`.
   - The Go backend issues a background task to clean up the orphaned image files in Supabase Storage.
   - Deleting a room with historical bookings is explicitly permitted.
2. **Property Deletion Guard via Persistent Marker (`has_booking_history`):**
   - The `properties` table includes a dedicated persistent column: `has_booking_history BOOLEAN NOT NULL DEFAULT FALSE`.
   - A PostgreSQL trigger on `bookings AFTER INSERT` (or the Go booking service transaction) sets this flag upon the creation of the very first booking on any room of that property:
     ```sql
     UPDATE public.properties
     SET has_booking_history = true
     WHERE id = (SELECT property_id FROM public.rooms WHERE id = NEW.room_id)
       AND has_booking_history = false;
     ```
   - **Non-Reversible Rule:** Once flipped to `TRUE`, `has_booking_history` **never reverts to `FALSE`**, even if all rooms or cascaded booking rows are later deleted.
   - **Deletion Guard:** Before executing `DELETE FROM properties WHERE id = $1`, the Go service layer checks `has_booking_history`. If `TRUE`, the operation is aborted with `409 Conflict` (`code: "PROPERTY_HAS_BOOKING_HISTORY"`). This prevents owners from bypassing property retention by deleting rooms first.

---

## 9. Notification & Email Outbox Architecture

To ensure high availability and non-blocking API calls, email sending employs the **Transactional Outbox Pattern**:

```
[Business Operation] ──► BEGIN TX ──► [Update Booking Status]
                                  ──► [Insert into notifications]
                                  ──► [Insert into email_outbox]
                                  ──► COMMIT TX

[Outbox Worker] ──(Polls pending outbox jobs)──► [Check User Email Preferences]
                                            ──► [Send via SMTP / Resend API]
                                            ──► [Mark job PROCESSED / FAILED]
```

1. **Failure Isolation:** If the email provider fails or experiences latency, the booking approval or status change is already safely committed to the database.
2. **Preferences Enforcement:** Before sending an email, the worker checks `notification_preferences`. If the user has disabled emails for that category, the outbox record is marked `SKIPPED`.
3. **Firebase Auth Isolation:** System emails (email verification, forgot password, password recovery) are handled by Firebase Authentication's native mailer, completely independent of the application outbox worker.

---

## 10. Property Reporting Architecture

1. **Confidentiality Pipeline:**
   - Anonymous report: `reporter_id` column is stored as `NULL`.
   - Identified report: `reporter_id` contains the tenant UUID.
   - When the Owner queries `/owner/reports`, the Handler/Service layer omits `reporter_id` entirely from the serialized response payload.
2. **Owner Responses Isolation:**
   - Owner responses are stored in `property_report_owner_responses`.
   - These records are private between the Owner and Kostly platform operators. The Tenant API endpoints never load or return this table.
3. **State Machine Locks:**
   - Report content (description, category, proof images) is editable by Tenant only while status is `SUBMITTED`.
   - Transitions to `UNDER_REVIEW`, `RESOLVED`, or `DISMISSED` lock the report fields and evidence permanently.
   - Owner responses can be edited/deleted only while `SUBMITTED` or `UNDER_REVIEW`. Locked upon `RESOLVED` or `DISMISSED`.

---

## 11. Deployment & Environment Strategy

1. **Frontend Hosting:**
   - Web: Exported via Expo Web and hosted on a static edge CDN (Cloudflare Pages or Vercel).
   - Mobile: Compiled into native `.apk` / `.aab` / `.ipa` packages via EAS Build.
2. **Backend Service:**
   - Containerized Go binary deployed to a container runner (e.g. Fly.io, Railway, Google Cloud Run).
   - Configured via environment variables (`APP_ENV`, `APP_PORT`, `DATABASE_URL`, `FIREBASE_PROJECT_ID`, Firebase Admin credentials, `SUPABASE_URL` for Storage if applicable, `CORS_ALLOWED_ORIGINS`).
   - *Deprecated / Transitional:* `SUPABASE_JWKS_URL` is retained only during migration/transition and will be removed once Supabase JWT verification is retired.
3. **Database, Storage & Auth:**
   - **Database & Storage:** Hosted on Supabase (ap-northeast-1 / Jakarta / Singapore regional cluster).
   - **Identity & Auth:** Managed by Firebase Authentication (Firebase project with Email/Password provider enabled).

---

## 12. Open Architectural Decisions

The following migration details remain open and require confirmation before implementation:
1. **Existing User Migration:** Strategy for migrating or linking existing Supabase `auth.users` accounts to Firebase `firebase_uid` values.
2. **Constraint Tightening:** Timing and rollout criteria for making `public.profiles.firebase_uid` `NOT NULL`.
3. **Profile Provisioning Contract:** Exact Go backend endpoint path, payload schema, and idempotency rules for creating `public.profiles` after Firebase signup.
4. **Token Revocation Checking:** Whether backend middleware should use standard Firebase ID Token verification or `VerifyIDTokenAndCheckRevoked` on sensitive routes.
5. **Supabase Storage Authorization:** Exact Go backend mediation pattern (signed upload/download URLs vs. backend proxy) once Supabase Auth sessions are removed.
6. **RLS Policy Cleanup:** Whether to keep minimal deny-all RLS policies on Supabase tables or redesign/remove legacy `auth.uid()` policies.
7. **Legacy Object Retirement:** Cutover plan for dropping `auth.users` FK constraints, `public.handle_new_user()`, `on_auth_user_created`, and Supabase Custom Access Token Hook configurations.

---

## Revision History

| Version | Date | Author | Summary |
|---|---|---|---|
| 2.1 | 20 November 2026 | Architecture Team | Approved baseline system architecture with Supabase Auth, Go backend, Supabase PostgreSQL, and Supabase Storage. |
| 2.2 | 3 December 2026 | Architecture & Documentation Team | Aligned architecture to Firebase Authentication migration while retaining Supabase PostgreSQL, Supabase Storage, and Go backend; updated §1, §3, §5, §6.2, §7, §9, §11, and added §12 Open Architectural Decisions. |
