# Evuedit Data and Persistence Model

## 1. Scope and status

This document defines logical data ownership and persistence requirements for the initial single-server Evuedit deployment. It does not authorize database/schema migrations. Current code stores token records and some usage/job state locally; the entities below describe the target product model and must be reconciled with existing formats before implementation.

## 2. Ownership decisions

- qrtechno.com is the system of record for user identity, Google OAuth consent, Google refresh tokens, reconnection, and revocation.
- Evuedit must not store Google refresh tokens or OAuth authorization codes. It may keep a short-lived Google access token in process memory only, if the approved QRTechno broker returns one; alternatively, QRTechno may proxy Google Ads requests.
- Evuedit-issued/accepted access identity must resolve to a stable QRTechno subject (`userId`/`sub`). Never use a user ID supplied in an ordinary job/tool payload as the owner identity.
- Evuedit may persist an opaque platform connection reference and non-secret connection metadata needed for status/authorization checks. The QRTechno credential broker remains authoritative for whether the connection is active.
- Raw Evuedit bearer tokens are not persisted; current local client token records store a hash.

## 3. Logical entities

### User identity mapping (target)

| Field | Purpose | Notes |
| --- | --- | --- |
| `principalId` | Internal stable owner key for Evuedit job/session authorization | Resolved from trusted QRTechno token validation; never caller-supplied |
| `qrtechnoSubject` | Stable QRTechno user subject | Unique; do not derive from email or display name |
| `createdAt` | First-seen timestamp | UTC |
| `status` | Active/disabled identity status | Must follow QRTechno token/revocation result |

Identity mapping must not duplicate personal profile data that Evuedit does not need. Whether the signed token itself carries a subject or requires introspection is part of the QRTechno integration contract.

### Platform connection metadata (target)

| Field | Purpose | Notes |
| --- | --- | --- |
| `connectionId` | Opaque reference to a QRTechno-owned Google connection | No OAuth secret |
| `principalId` | Evuedit owner | Indexed; references stable identity mapping |
| `provider` | Platform identifier, initially `google` | Future providers add their own policy |
| `status` | Connected, reauth-required, revoked, or unavailable | Must not override QRTechno's authoritative state |
| `grantedScopes` | Non-secret scope metadata | Store only required/approved scopes |
| `createdAt`, `updatedAt` | Connection lifecycle timestamps | UTC |
| `lastValidatedAt` | Last successful broker status/access check | Optional; short cache policy |

If QRTechno owns all connection status and exposes it directly, Evuedit may avoid persisting this entity and use a bounded metadata cache. This is a design choice for EVU-023, not a credential store.

### Delegated Google access token cache (ephemeral only)

If the QRTechno broker returns a Google access token instead of proxying calls, cache it only in process memory, keyed by principal and connection reference, and only until its conservative expiry. Never write it to disk, job metadata, planner sessions, logs, stats, or API responses. Clear it when the user disconnects, QRTechno reports revocation, or the server shuts down. Do not persist refresh tokens.

### Existing Evuedit client token records

Current fields include token record ID, name, token hash, inference daily limit, creation/expiry timestamps, and optional revocation timestamp. They are stored in `.evuedit/tokens.json` with restricted permissions. Migration to QRTechno-issued tokens must preserve job/session isolation and inference accounting. Do not alter the existing on-disk schema without an approved migration and backwards-compatibility tests.

## 4. Relationships and indexes

- One QRTechno subject may have multiple Evuedit client tokens, depending on QRTechno token issuance policy.
- One Evuedit principal may link multiple Google Ads customer accounts under one Google connection; account accessibility is queried from Google, not treated as durable ownership data in Evuedit.
- If connection metadata is stored, enforce uniqueness on `(principalId, provider, connectionId)` and index `(principalId, provider, status)` for resolution/status checks.
- Avoid persisting Google customer lists as authoritative; Google permissions can change. Revalidate account access before every action.
- Current token hash lookup may require iteration over the local token collection. If a stable principal index is introduced, preserve revocation/expiry checks and do not store raw bearer values.

## 5. Retention and security

- QRTechno defines Google refresh-token retention/revocation and is responsible for deleting/revoking provider credentials under its policy.
- Evuedit connection metadata is retained only while required for authorization/status and deleted or invalidated on disconnect according to the agreed contract.
- Ephemeral Google access tokens expire quickly and are not persisted.
- Job inputs/results and planner sessions use their separate retention rules in `ARCHITECTURE.md` and `API_SPEC.md`; they must not contain OAuth data.
- Audit events may record principal, connection reference, customer ID, action, result category, and timestamp, but never access/refresh tokens.
- Encrypt sensitive stored data if any future design requires Evuedit to retain provider secrets; this is not the selected Google credential-custody model.

## 6. Open persistence decisions

1. Does QRTechno's broker return short-lived Google access tokens or proxy Google Ads requests?
2. Does Evuedit need a local connection metadata cache, or should every status/authorization lookup go to QRTechno?
3. What are the cache TTL, revocation propagation target, audit retention, and local token migration policy?
4. What storage engine, if any, replaces or supplements the current local JSON/in-memory state for the single-server deployment?
