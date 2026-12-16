# Evuedit API Specification

## 1. Status and scope

This specification records the current server API and defines the contract direction for the complete Evuedit product. Current routes are based on `docs/server.md`, `server.go`, `server_tokens.go`, and the Node/Python clients. Planned contracts are clearly marked and are not implemented API guarantees.

The server API is the shared service layer for the CLI host, Node.js and Python SDKs, and trusted application backends. New tools should normally be exposed through capability discovery and the existing job API rather than a separate endpoint per module. OAuth account linking, LinkedIn Ads, end-to-end PDF extraction, campaign mutation, and scheduled social publishing need future API design.

## 2. Conventions

- **Base URL:** deployment-specific, for example `https://evuedit.example/v1`.
- **Encoding:** JSON for ordinary request/response bodies; `multipart/form-data` for job submission with files.
- **Authentication:** `Authorization: Bearer <token>` on all `/v1` routes and WebSocket handshakes. `/healthz` is unauthenticated.
- **Admin credential:** the server admin token is privileged and must remain in a trusted backend. It is not a user token.
- **Client credential:** expiring Evuedit client bearer token. Each job and planner session is scoped to its token identity.
- **Timestamps:** RFC3339 UTC timestamps.
- **Errors:** JSON object with stable machine-readable `code` and human-readable `message`.
- **Versioning:** current API path is `/v1`; breaking contract changes require a versioning decision. No deprecation/compatibility window is currently defined.

Standard error body:

```json
{
  "error": {
    "code": "invalid_options",
    "message": "options must be a JSON object"
  }
}
```

Clients should branch on HTTP status and `error.code`, not parse the message. The SDK surfaces server errors as `EvueditAPIError` with status/code/body when available.

## 3. Current endpoint inventory

| Method | Path | Auth | Purpose |
| --- | --- | --- | --- |
| GET | `/healthz` | None | Low-cost liveness/readiness probe |
| GET | `/v1/health` | Client or admin | Dependency availability |
| GET | `/v1/capabilities` | Client or admin | Enabled module tool schemas |
| POST | `/v1/jobs` | Client or admin | Submit a single module job or supported workflow |
| GET | `/v1/jobs/{jobId}` | Owner or admin | Read job state |
| DELETE | `/v1/jobs/{jobId}` | Owner or admin | Request cancellation |
| GET | `/v1/jobs/{jobId}/events?after={eventId}` | Owner or admin | WebSocket job event stream with replay |
| GET | `/v1/jobs/{jobId}/response` | Owner or admin | Consume one-time result JSON |
| GET | `/v1/jobs/{jobId}/result` | Owner or admin | Alias for one-time result JSON |
| GET | `/v1/jobs/{jobId}/files/{filename}` | Owner or admin | Retrieve generated file, or redirect to configured CDN URL |
| GET | `/v1/agent` | Client or admin | WebSocket planner and caller-defined tool suggestion endpoint |
| GET | `/v1/stats` | Admin only | In-memory usage stats for admin principal |
| POST | `/v1/admin/tokens` | Admin only | Create expiring client token |
| GET | `/v1/admin/tokens` | Admin only | List client token metadata |
| PATCH | `/v1/admin/tokens/{id}` | Admin only | Change inference daily limit |
| DELETE | `/v1/admin/tokens/{id}` | Admin only | Revoke client token |
| GET | `/v1/admin/tokens/{id}/stats` | Admin only | Usage stats for issued token |

A valid route with no/invalid bearer token returns `401 unauthorized`. Admin-only routes return `403 admin_required` when called with a regular client token. A client cannot access another client's jobs; inaccessible jobs return `404 job_not_found` to avoid disclosing their existence.

## 4. Health and capability discovery

### `GET /healthz`

Unauthenticated probe. Current success response:

```json
{"status":"ok"}
```

### `GET /v1/health`

Returns service and local dependency status. The `dependencies` fields can evolve with installed modules; clients should not assume a fixed set.

```json
{
  "status": "ok",
  "dependencies": {
    "ffmpeg": true,
    "ffprobe": true
  }
}
```

### `GET /v1/capabilities`

Returns the tools available to the running server. Optional modules may be omitted if credentials, runtime, model weights, or capability configuration are unavailable.

```json
{
  "apiVersion": "v1",
  "modules": [
    {
      "name": "evuthumb",
      "description": "Create platform thumbnails from templates",
      "tools": [
        {
          "type": "function",
          "name": "create_thumbnail",
          "description": "...",
          "parameters": {"type": "object", "properties": {}},
          "strict": true
        }
      ]
    }
  ]
}
```

The schema object and module descriptions are the source of accepted tool arguments. Capabilities are server configuration, not a promise that every Evuedit deployment has every integration enabled.

## 5. Job submission and lifecycle

### `POST /v1/jobs`

Submit as `multipart/form-data`:

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `module` | text | Yes | Registered module name, or `workflow` for a supported multi-step workflow |
| `options` | text containing JSON object | No | Module arguments; defaults to `{}` |
| Module upload fields | file | Conditional | File inputs such as `file`, `logo`, `foreground`, `content_file`; allowed fields are module-specific |

Rules include: maximum request body is deployment-configured (default 1 GiB); at most 16 parts; text fields are limited to 1 MiB; file paths in options are rejected; generated output paths are server-managed. Folder/batch submissions are not supported by this endpoint. A module may require the primary input under `file`.

Example:

```sh
curl -X POST "$EVUEDIT_SERVER_URL/v1/jobs" \
  -H "Authorization: Bearer $EVUEDIT_CLIENT_TOKEN" \
  -F 'module=evuthumb' \
  -F 'options={"template":"street-food","platform":"youtube","headline":"FRESH FROM THE GRILL"}' \
  -F 'file=@./dish.jpg'
```

Success returns `202 Accepted` and a job snapshot:

```json
{
  "id": "job-id",
  "module": "evuthumb",
  "state": "queued",
  "createdAt": "2026-12-16T12:00:00Z"
}
```

Possible submission errors include `400` for invalid multipart, module, file field, or options; `401` unauthorized; `413 upload_too_large`; `415 invalid_content_type`; `429 inference_daily_limit`; `503 queue_full`; and `500` storage/configuration errors.

### Job snapshot

`GET /v1/jobs/{jobId}` returns the latest snapshot. Fields include `id`, `module`, `state`, `createdAt`, optional `startedAt`, `finishedAt`, `cancelRequested`, `error`, `resultFiles`, and `resultUrls`. States are `queued`, `running`, `succeeded`, `failed`, and `canceled`.

### Cancellation

`DELETE /v1/jobs/{jobId}` requests cancellation and returns `202 Accepted` with the current snapshot. Cancellation is best-effort; it cannot undo a completed external action. A terminal job returns `409 job_finished`.

### Job events

Connect to `GET /v1/jobs/{jobId}/events?after={eventId}` with WebSocket upgrade and bearer auth. `after` is an optional non-negative event ID; reconnect with the last received ID to replay later retained events. Events are JSON text messages:

```json
{
  "id": 12,
  "jobId": "job-id",
  "type": "progress",
  "at": "2026-12-16T12:00:03Z",
  "state": "running",
  "message": "Rendering image"
}
```

Workflow events can additionally include `stepIndex`, `stepId`, `agent`, and `module`. The server sends WebSocket pings during idle periods. Clients should reconnect and resume from their last event ID.

### Result response

After a job reaches `succeeded`, call either `/response` or `/result`. The JSON response is available once, for one minute after completion; the first successful retrieval consumes it.

```json
{
  "jobId": "job-id",
  "answer": "Created 1 output file.",
  "rawData": {"files": []},
  "files": [
    {
      "name": "result.png",
      "mediaType": "image/png",
      "size": 245100,
      "url": "https://server.example/v1/jobs/job-id/files/result.png"
    }
  ],
  "expiresAt": "2026-12-16T12:01:00Z"
}
```

Text-producing jobs may include generated text in `rawData` and `answer`; JSON text may be parsed into structured `rawData`. `files` contains generated artifact metadata and links. A not-yet-successful job returns `409 result_not_ready`; consumed/expired response returns `410 response_expired`. Generated files remain available for the normal job retention period, currently 24 hours on the server.

### Result files

`GET /v1/jobs/{jobId}/files/{filename}` returns the generated file after successful completion. For an output published to Bunny, the server may redirect to the CDN URL; otherwise it returns the file with an appropriate content type. File access is authenticated unless redirected to a public CDN URL.

## 6. Planner WebSocket contract

`GET /v1/agent` must be used as a WebSocket connection. Authenticate the handshake with the same bearer token. Send one JSON message after connecting. `requestId` is caller-provided and echoed in the response.

### Built-in planner request

```json
{
  "type": "plan",
  "requestId": "req-123",
  "query": "Create a thumbnail from my uploaded image",
  "session": "optional-session-name",
  "agent": "image"
}
```

Optional fields include `session`, `modules`, `agent`, and `agents`. Set either `agent` or `agents`, not both. `userToken` delegation is accepted only when the WebSocket handshake is authenticated with the admin token; it is for trusted backend attribution and must not be exposed to end users. Planner requests return suggestions; they do not submit or execute a job.

Success:

```json
{
  "type": "plan.result",
  "requestId": "req-123",
  "output": "Suggested module and arguments...",
  "agents": ["image"]
}
```

A multi-step proposal may include `steps`, each with agent/module/input reference/arguments for supported image-video workflows. Clients must still submit the workflow separately.

Failure messages use `type: "plan.error"`, `requestId` when available, and `error` text. Prompt/schema limits, invalid agent constraints, or unavailable planner configuration can cause failure.

### Caller-defined tools (`suggest`)

The `suggest` message returns proposed function calls only; Evuedit does not execute caller-supplied tools. The message accepts only the documented fields:

```json
{
  "type": "suggest",
  "requestId": "req-124",
  "query": "Prepare a square launch image",
  "agentDescription": "Prepares launch creatives",
  "tools": [
    {
      "type": "function",
      "name": "prepare_image",
      "description": "Prepare one image",
      "parameters": {
        "type": "object",
        "properties": {"prompt": {"type": "string"}},
        "required": ["prompt"],
        "additionalProperties": false
      },
      "strict": true
    }
  ]
}
```

Response is `suggest.result` with `suggestions` (name and arguments) and readable `output`; errors use `suggest.error`. Tool schemas are limited to 32 strict function tools and a total schema size limit enforced by the server. The caller is responsible for validating and executing suggestions.

## 7. Workflow contract

Submit a workflow as `module=workflow`, a JSON `options` object containing `steps`, and one `file` upload:

```json
{
  "steps": [
    {
      "agent": "image",
      "module": "evubgrm",
      "inputFrom": "input",
      "arguments": {"model": "birefnet-general", "decontaminate": true}
    },
    {
      "agent": "video",
      "module": "evumotion",
      "inputFrom": "previous",
      "arguments": {"template": "food-promo", "platform": "instagram", "headline": "NEW ARRIVAL"}
    }
  ]
}
```

Current constraints: two to five steps, supported image/video module allowlist, first step uses `inputFrom: "input"`, subsequent steps use `"previous"`, compatible media types, strict module arguments, and one uploaded input file. No inference, Ads, damage, Meta, branching, parallel, or auxiliary upload steps. `submitWorkflow()` in SDKs constructs this request. A failed step terminates the workflow and identifies the failed step through job events/state.

## 8. Usage statistics

### `GET /v1/stats` (admin only)

Returns usage since server start for the admin principal. Values are in memory and reset on restart. The response contains a scope, principal identifier, start timestamp, and provider/agent counters. Client tokens receive `403 admin_required`.

### `GET /v1/admin/tokens/{id}/stats` (admin only)

Returns the corresponding counters attributed to the issued token ID. This is also in-memory and resets on server restart.

Exact provider counter fields may grow as providers are added; SDKs should preserve unknown fields.

## 9. Admin token management

All routes below require the server admin bearer token. Client tokens are returned once at creation; list and update operations return metadata only.

### Create token — `POST /v1/admin/tokens`

Request:

```json
{
  "name": "customer-123",
  "expiresAt": "2027-12-16T00:00:00Z",
  "inferenceDailyLimit": 250
}
```

Provide exactly one of `expiresAt` or `expiresIn` (seconds). `expiresIn` must be 60 seconds to 10 years; name is 1–120 characters. `inferenceDailyLimit` defaults to the server value and must be between 100 and 1,000,000.

Response `201 Created` includes token metadata and the raw `token`. Store/show the raw token once; never log it.

### List tokens — `GET /v1/admin/tokens`

Returns `{ "tokens": [...] }` with ID, name, limit, created/expiry and optional revoked timestamp. Raw token and token hash are never returned.

### Update inference limit — `PATCH /v1/admin/tokens/{id}`

```json
{"inferenceDailyLimit": 500}
```

Valid range is 100–1,000,000.

### Revoke token — `DELETE /v1/admin/tokens/{id}`

Revokes the token immediately. Existing jobs remain owned by that token, but subsequent requests using the revoked token are rejected.

## 10. Current client library surface

The Node.js and Python packages wrap the API with methods for health, capabilities, planning/suggestions, job submission, workflow submission, polling, cancellation, WebSocket event watching, result retrieval, downloads, and trusted admin token/stats methods as supported by their versions. Keep request/response behavior consistent across the two SDKs and document intentional differences.

The SDK must not contain the server admin credential in browser or end-user applications. Server file paths are never sent as option values; file content is uploaded in multipart fields.

## 11. Planned API extensions (not current contracts)

These resources are architectural needs for the product roadmap. Exact paths, payloads, auth, and lifecycle need a separate contract review before implementation.

### User platform connections

A future account-linking API or qrtechno.com identity handoff must support connect, callback, list connection status, refresh/reconnect, and revoke for Google, Meta, and LinkedIn. It must bind each external credential to an authenticated Evuedit user, store credentials securely, and never return access/refresh tokens in API responses. Whether OAuth lives in qrtechno.com or Evuedit remains unresolved.

### PDF extraction

A future job capability will accept a PDF upload and return extracted page text and extraction warnings/provenance, optionally followed by a structured inference result. Limits for file size, page count, languages, OCR, and output size remain to be set. Do not send a local file path or raw PDF bytes to the text-generation endpoint.

### Advertising writes

Future campaign/ad creation or mutation must define a proposal/validation resource and an explicit confirmation/apply lifecycle, with caller identity, account, budget/spend constraints if relevant, idempotency key, and audit status. Google campaign publishing is not in the first release scope. Current Google asset upload remains a module job with validation-before-apply behavior.

### Scheduled social posts

After first release, a scheduling resource will be needed for Facebook, Instagram, and LinkedIn. It should define create/update/cancel, scheduled time and timezone, connected account, media references, status, retry outcome, idempotency, and audit fields. Exact REST paths and payload are intentionally not fixed here.

## 12. API decisions still required

1. Whether qrtechno.com owns OAuth linking and issues signed identity assertions, or Evuedit owns platform OAuth callbacks.
2. Whether `/v1` should have a published OpenAPI document generated from the same request/response schemas and whether both SDKs should be generated or maintained manually.
3. Compatibility/deprecation policy and stable error code guarantees.
4. Pagination/filtering conventions for future account lists, reports, and scheduled posts.
5. Idempotency-key policy for all external writes and retryable job submission.
6. Client-visible asset deletion endpoints and cross-system deletion semantics, including Bunny copies.
7. Exact first-release Facebook and LinkedIn API operations and required permissions.

## 13. Related documents

- `PROJECT.md` — product requirements and priorities.
- `ARCHITECTURE.md` — system boundaries, request flows, security, and deployment model.
- `DATABASE.md` — persisted entities and retention behavior.
- `TECHNICAL_GUIDELINES.md` — implementation and API coding practices.
