# Evuedit System Architecture

## 1. Purpose and status

This document describes the current repository architecture and a target architecture for Evuedit as a marketing AI agent orchestrator. The target extends the current local CLI and single-server product while preserving its modular tool contracts and client-facing API service layer.

This is a design document, not an implementation plan. Features marked **planned** are product goals and are not represented as currently implemented. In particular, LinkedIn Ads, end-to-end PDF extraction, per-user platform authorization in the server, ad campaign writes, and scheduled social publishing require additional design and implementation.

## 2. Architecture goals

- Keep user entry points (CLI, service API, npm/Python clients) separate from tool implementations.
- Let the agent select from registered tools, but require deterministic validation and authorization before execution.
- Keep image/video/inference/platform-specific logic behind module or adapter boundaries.
- Reuse the existing server job API and client service layer for new capabilities rather than creating parallel integration APIs.
- Support current local CLI and single self-hosted server operation.
- Keep secrets, user identity, and external account authorization separated from model prompts and tool arguments.
- Make plans, execution, external mutations, results, and cleanup observable and understandable.

## 3. Current system overview

The current Go repository has one executable that dispatches either to `evuedit` modules, the `evuai` planner, or the `serve` HTTP server. Tool implementations live in the Go application and internal adapter packages. Strict JSON schemas under `tools/` describe functions exposed to the planner and server capability endpoint. The server accepts authenticated jobs, places them in a bounded in-process queue, runs modules, streams job events over WebSockets, and returns a one-time JSON result plus file URLs. Node.js and Python packages call this API.

Current integrations include Hugging Face inference, Google Ads API v26, read-only Meta Ads queries, and optional Bunny image storage. The server uses an operator-configured Google Ads OAuth refresh token and Meta token; this is not yet a per-Evuedit-user OAuth credential architecture. Server job state is in memory, token records are local to one instance, and job files are retained in the configured data directory for a limited period.

```mermaid
flowchart LR
    CLI[evuedit CLI] --> MOD[Registered Go tools/modules]
    AI[evuai CLI planner] --> ROUTER[Planner and tool schemas]
    ROUTER --> MOD
    NODE[Node.js client] --> API[Authenticated HTTP/WebSocket API]
    PY[Python client] --> API
    API --> JOBS[In-process job service and bounded queue]
    JOBS --> MOD
    MOD --> HF[Hugging Face providers]
    MOD --> GOOGLE[Google Ads API]
    MOD --> META[Meta Marketing API]
    JOBS --> FILES[Local job workspaces and outputs]
    FILES --> BUNNY[Optional Bunny Storage/CDN]
```

The standalone `evuai` CLI may execute selected local module functions. The server `/v1/agent` endpoint returns suggestions; clients submit a separate job or workflow to execute them. This distinction is a core contract and should remain explicit.

## 4. Target logical architecture

```mermaid
flowchart TB
    subgraph Interfaces[User and integration interfaces]
      CLI[Local CLI and evuai]
      SDK[Node.js and Python SDKs]
      SITE[qrtechno.com profile and token provisioning]
    end

    subgraph Service[Evuedit service boundary]
      AUTH[Evuedit token authentication and authorization]
      API[Versioned job, planner, capability, and admin API]
      PLANNER[Agent planner and policy gate]
      REG[Capability and tool registry]
      QUEUE[Job queue and workflow coordinator]
      EXEC[Validated tool dispatcher]
      RESULTS[Job result and artifact service]
      CRED[QRTechno identity and Google access broker]
    end

    subgraph Tools[Specialized tools and adapters]
      MEDIA[Image and video modules]
      INFER[Inference adapter]
      DOC[PDF extraction adapter]
      DAMAGE[Damage detection module]
      ADS[Advertising adapters: Google, Meta, LinkedIn]
      SOCIAL[Social publishing and scheduling adapters: later phase]
    end

    subgraph State[Single-server persistence boundary]
      TOKENS[Evuedit token metadata and quota]
      JOBDATA[Job metadata, events, sessions]
      ARTIFACTS[Private uploaded/generated artifacts]
      AUDIT[Security and external-action audit records]
    end

    subgraph External[External providers]
      HF[Hugging Face Inference Providers]
      G[Google Ads API]
      M[Meta Marketing API]
      L[LinkedIn APIs]
      CDN[Bunny Storage/CDN, optional]
      QR[qrtechno.com account/token system]
    end

    CLI --> PLANNER
    CLI --> EXEC
    SDK --> API
    SITE --> QR
    QR --> AUTH
    API --> AUTH
    AUTH --> PLANNER
    AUTH --> QUEUE
    AUTH --> CRED
    PLANNER --> REG
    PLANNER --> QUEUE
    QUEUE --> EXEC
    REG --> EXEC
    EXEC --> MEDIA
    EXEC --> INFER
    EXEC --> DOC
    EXEC --> DAMAGE
    EXEC --> ADS
    EXEC -. later .-> SOCIAL
    INFER --> HF
    ADS --> G
    ADS --> M
    ADS --> L
    RESULTS --> CDN
    QUEUE --> JOBDATA
    AUTH --> TOKENS
    CRED --> JOBDATA
    RESULTS --> ARTIFACTS
    EXEC --> AUDIT
```

### 4.1 Entry points

- **Local CLI:** runs local tools directly. `evuai` uses the planner and then executes supported local tools according to its documented mode. Local configuration and credentials remain on the user's machine.
- **Evuedit server API:** accepts authenticated jobs, planning requests, capability discovery, and trusted admin operations. It is the shared execution service for clients.
- **Node.js and Python SDKs:** remain API clients, not alternate execution engines. New server features should be exposed through the existing service API and matching SDK methods where appropriate.
- **qrtechno.com profile:** is the user-facing source for obtaining an Evuedit token. Token issue/renew/revoke integration is an external product boundary; this repository currently has its own admin token issuance functions and does not document a direct qrtechno.com integration.

### 4.2 Authentication and authorization

Two credential classes must remain distinct:

1. **Evuedit access token:** authenticates a user/client to Evuedit and gates access to enabled service capabilities.
2. **Platform credentials:** user-authorized Google, Facebook/Meta, or LinkedIn credentials used only for that user's connected accounts and allowed scopes.

**Ownership decision (EVU-001):** qrtechno.com owns Google OAuth consent, callback, refresh-token storage, reconnect, and revoke. qrtechno.com also issues the Evuedit user token. Evuedit does not collect Google passwords, OAuth authorization codes, or Google refresh tokens.

For each authenticated server request, Evuedit validates the Evuedit token with the agreed qrtechno trust mechanism and resolves it to a stable qrtechno user subject. When an Ads operation is dispatched, Evuedit uses a trusted server-to-server QRTechno credential-broker contract to obtain a short-lived Google Ads access token for that subject. The Google refresh token remains at qrtechno.com. Delegated access is limited to the Google Ads `https://www.googleapis.com/auth/adwords` scope. The short-lived access token is held only in process memory until expiry and is never returned to an SDK, sent to a model, included in tool arguments, or logged. If QRTechno instead proxies Google Ads requests, the adapter boundary may use that proxy without changing the client contract; the broker/proxy choice and endpoint schema are EVU-023 integration details.

Node.js and Python SDKs send only the Evuedit bearer token for normal jobs. They must not accept or transmit Google OAuth secrets. The authenticated Evuedit identity, not a user ID supplied in request JSON, determines which QRTechno identity and Google authorization are used. Service-to-service authentication, token audience/scope, replay protection, timeout/error mapping, and caching rules must be defined in the QRTechno handoff contract.

**Current-state limitation:** the repository validates locally issued Evuedit tokens and reads one operator-wide Google refresh token from environment variables. It does not yet validate QRTechno-issued tokens, resolve stable QRTechno user IDs, or call a QRTechno Google credential broker. The existing local CLI environment flow may remain as an explicit developer/self-hosted mode, but it must not silently serve authenticated multi-user server requests.

### 4.3 Planner, registry, and tool dispatcher

- The **capability registry** describes enabled agents, modules, function schemas, inputs, outputs, limitations, and provider configuration visibility. Provider secrets and private endpoint details remain server-side.
- The **planner** maps a request to one or more registered tools and structured arguments. It may ask an LLM for a proposal but must not be the enforcement layer.
- The **policy gate** evaluates caller identity, enabled capability, schema, request size, tool-specific limits, and whether the action has external side effects.
- The **dispatcher** validates arguments against the selected schema and calls the module or adapter. It returns a typed result/event stream to the job service.
- Read-only queries and deterministic media processing may proceed under ordinary authorized job execution. External writes must be identifiable and auditable. The current Google asset-upload path requires explicit upload intent and validate-first behavior. A product-level confirmation policy for future campaign and social writes remains to be finalized.
- A planner suggestion is not an execution authorization. For server clients, planning and job submission remain separate operations unless a future API contract deliberately introduces a guarded execute operation.

### 4.4 Job and workflow execution

The current single server process owns the queue and runs one job at a time. The target architecture retains this model for the initial self-hosted deployment:

1. Authenticate request and identify user/client.
2. Validate module, options, file fields, upload size, and quota.
3. Create a private job workspace and persist/record job state.
4. Queue the job and emit progress/state events.
5. Dispatch to a registered tool; stream logs/events with secrets redacted.
6. Store outputs and structured response; optionally publish eligible images to Bunny.
7. Return authenticated file links or CDN URLs and apply configured cleanup/retention.

Current workflows are sequential two-to-five-step image/video transformations. The coordinator validates step/module compatibility, passes the previous output to the next step, stops on failure, and removes intermediate artifacts after handoff. Inference, PDF extraction, platform operations, and multi-output campaign actions should not be added to workflows until their input/output, retry, approval, and partial-failure contracts are defined.

The initial queue is single-instance and bounded. Horizontal scaling is out of scope until shared job state, artifact storage, session state, credential storage, and distributed queue semantics are designed.

### 4.5 Tools and provider adapters

- **Media tools:** local image/video operations using existing Go module interfaces and optional system dependencies (FFmpeg/ffprobe, ImageMagick, Python model runtimes).
- **Inference adapter:** routes named capabilities such as image generation, image editing, and text generation to server-configured Hugging Face providers/models. It receives only the inputs needed for its task.
- **PDF extraction adapter (planned gap):** accepts a PDF upload, extracts text/OCR with page-level provenance where required, and returns bounded text/structured results. Extracted text can then be sent to inference for summarization or field extraction. The current text model does not read raw PDF bytes or local paths.
- **Damage module:** accepts supported vehicle images and returns the report and annotated image with a human-review signal.
- **Advertising adapters:** platform-specific account discovery, reporting, asset upload, and later mutation operations. Each adapter owns API versioning, OAuth refresh, request validation, response normalization, retry rules, and provider-specific error translation.
- **Social publishing adapters (later phase):** schedule and publish authorized posts for Facebook, Instagram, and LinkedIn. This requires a durable scheduler, post lifecycle/status model, media requirements, timezone semantics, retry/idempotency, and platform review; it is not part of the current job queue contract.

New platform support should be added as an adapter and registered set of tools, not embedded in planner logic. Agent descriptions and schemas should expose only operations the adapter actually supports.

### 4.6 Data and artifacts

The current server stores job workspaces and generated outputs below its data directory, persists token hashes and inference usage locally, and keeps some active job/session state in memory. The target single-server design uses the configured data directory for private artifacts and local metadata where persistence is required. See `DATABASE.md` for the detailed state inventory and persistence requirements.

At minimum, data categories are:

- Evuedit token metadata and quota/usage records.
- Job state, timestamps, errors, event cursor, result metadata, and client ownership.
- Uploaded inputs, intermediate files, generated outputs, and output expiry.
- Planner session and pending local asset-batch state.
- QRTechno user-subject/connection metadata needed by Evuedit; Google refresh credentials remain in QRTechno. Evuedit may cache short-lived Google access tokens in memory only (planned).
- Audit records for sensitive reads and external write attempts/results (target requirement for platform mutations).

Retention must be defined per category. Deleting a local generated asset, deleting an Evuedit job artifact, revoking a platform credential, and deleting an asset already uploaded to an external platform are different operations and must not be conflated. Bunny copies have their own retention/deletion behavior.

## 5. Key request flows

### 5.1 Natural-language media request through server

1. SDK sends an authenticated `/v1/agent` planner request with query and optional session/agent constraints.
2. Server scopes the request to the authenticated client and includes only enabled schemas/capabilities.
3. Planner returns a suggestion and structured arguments. It does not run the tool.
4. Client presents/reviews the plan and submits a separate `/v1/jobs` request with required upload(s) and validated options (or submits a supported workflow).
5. Server runs the job and emits events; client retrieves the response and output files.

### 5.2 Google Ads report or asset upload

- **Report:** authenticated user asks for an account/metrics query; authorization resolves the user's Google connection; the adapter validates the customer ID and read-only GAQL; the response is normalized with cost micros clearly identified/converted.
- **Asset upload:** source image is rendered by `evuads`; the Google adapter builds asset operations, runs validate-only, and only applies after the approved explicit upload action. It records caller, target account, validation and result status. It creates standalone account assets and does not create or publish a campaign.
- **Account selection:** discover accounts using the authenticated user's current Google connection; resolve an exact customer ID or a unique exact account name; when one account is available, it may be selected for the current operation but the response must name it. With multiple possible matches, pause and ask the user to choose. A user-selected account may be remembered only in the same named planner session, scoped by Evuedit principal and Google connection. Revalidate account accessibility immediately before every Ads operation. A saved choice is context only, never authorization. See `API_SPEC.md` for the clarification response contract and behavioral scenarios.
- Current repository behavior uses environment-provided credentials and a CLI/session flow; it does not store selected Ads accounts. User-scoped credential resolution and persistent audit records are target work.

### 5.3 Google Ads account selection

1. The planner obtains accessible customer candidates through the current user's Google connection; manager context is kept separate from the target customer ID.
2. The ten-digit customer ID (hyphens accepted in user input) is the canonical selection key. Display names are labels only and are usable only when returned by account discovery. Duplicate names, fuzzy names, or descriptions such as “my main account” do not identify an account unless the user has explicitly chosen one in the current session.
3. Zero accessible customer accounts means no account-dependent operation is run; return a connect/access message. If exactly one account is accessible, it may be used for the current request, and the response must identify the customer ID and, when available, display name.
4. If multiple accounts are possible and no exact unique ID/name is given, return a clarification with the options and wait for the user. Do not guess from account order, name similarity, spend, or model inference.
5. An explicit user choice may be remembered only in the same named planner session, scoped to the authenticated Evuedit principal and Google connection. A fresh/stateless request must supply an account or go through discovery again. A user can replace or clear the remembered choice.
6. Before every report, query, validation, or upload, revalidate that the selected customer is still accessible via the current Google connection. If authorization/account access has changed, clear the stale selection and ask the user to reconnect or choose an accessible account.
7. A manager account ID used as `login-customer-id` is request context, not the target ad account. For manager hierarchies, only select a customer ID the connection can actually access; do not substitute the manager ID for a child account.

### 5.4 PDF extraction and text transformation (planned first-release gap)

1. User uploads a PDF to an authenticated job endpoint.
2. Extraction component validates file type, size, page count, and supported document conditions.
3. Extractor returns text with page references and warnings for scanned/low-confidence content; OCR behavior is determined by product requirements.
4. Optional inference step transforms extracted text or returns structured fields with evidence/page references.
5. Result includes readable answer, raw structured data, and optionally an extraction text artifact; temporary source/extraction artifacts follow retention policy.

### 5.5 Future scheduled social post

A future social post request should create a durable scheduled-publication record, not merely a long-running media job. A scheduler dispatches at the requested instant/time zone, an adapter verifies the user's connection and platform permissions, and status/audit records preserve attempt, success, retryable failure, or terminal failure. Cancellation and edits need explicit semantics. This flow is future scope and is not implemented by this architecture's current queue.

## 6. Trust boundaries and security controls

| Boundary | Required controls |
| --- | --- |
| CLI/client to server | TLS for remote use, bearer-token authentication, expiry/revocation, request limits, per-client ownership checks |
| Planner/model provider | Send only necessary query/schema context; exclude credentials and private platform tokens; enforce schema after model response; treat output as untrusted |
| Tool dispatcher to modules | Strict schemas, allowlisted module/function names, bounded files and arguments, context cancellation, no arbitrary server filesystem paths |
| Server to external platform APIs | Per-user credential resolution, least-privilege scopes, refresh/revoke handling, request timeouts, safe retry/idempotency rules, redacted provider errors |
| Server filesystem/object store | Private job directories, generated names, path traversal prevention, restrictive permissions, cleanup and size caps |
| Admin functions | Admin credential server-side only, separate from client token; least privilege and audit logging |
| External writes | Explicit capability and intent checks, approval policy, validation where supported, idempotency strategy, immutable audit outcome |

Never print access tokens, refresh tokens, client bearer tokens, Bunny passwords, or API secrets. Model prompts and tool logs should be scrubbed of secrets and unnecessary personal data.

## 7. Deployment topology

### Initial deployment

- Local CLI on macOS or Linux for creator workflows.
- One self-hosted Evuedit server process with a local persistent data volume and bounded in-process queue.
- Optional reverse proxy/TLS when accessed remotely; do not expose the privileged server/admin token to browser code or untrusted clients.
- Hugging Face APIs accessed outbound using server configuration. For Google Ads, Evuedit obtains delegated short-lived access from qrtechno.com over a trusted server-to-server contract; QRTechno owns the Google OAuth refresh credential.
- Optional Bunny Storage for generated image delivery.
- qrtechno.com remains responsible for user profile, Evuedit token issuance, Google OAuth lifecycle, and refresh-token custody. The self-hosted Evuedit server requires the trusted identity/delegated-access integration described in EVU-023.

### Later scale-out boundary

Multi-instance operation requires replacing or sharing local/in-memory state: durable queue/job state, distributed event delivery, shared artifact storage, session state, token/quota data, QRTechno broker integration configuration/cache invalidation, and scheduler ownership. Google refresh-token storage remains with QRTechno. Do not increase replica count before those contracts are addressed.

## 8. Architecture decisions and constraints

| Decision | Current / target position |
| --- | --- |
| Implementation language | Existing server, CLI, modules, planner, and adapters are Go; keep this for current service components. |
| Module boundary | Each CLI capability implements a registered tool/module with owned options; API tool schemas are kept alongside modules under `tools/`. |
| API/SDK boundary | Reuse the current authenticated `/v1` service contract and Node/Python clients; evolve them compatibly for new capabilities. |
| Planner authority | Planner proposes tool calls; deterministic validation, authorization, approval, and execution remain in service code. |
| Initial deployment | Local CLI plus single self-hosted server; no distributed architecture required for first release. |
| Job execution | Bounded in-process queue and sequential execution as current baseline; durable scheduler is a separate future need for scheduled publishing. |
| Google OAuth ownership | qrtechno.com owns Google OAuth and refresh-token custody; it issues Evuedit user tokens and provides trusted identity/delegated-access resolution to the server. Exact broker contract remains EVU-023. |
| Platform auth | Target Google Ads requests are user-scoped through the QRTechno broker and gated by an Evuedit token; current server environment credentials remain local/development-only until migration. |
| Platform writes | Google standalone asset upload is current; campaign publication is deferred. Social scheduling/publishing is post-first-release. |
| Persistence | Local data directory for current self-hosted deployment; exact records, schema, retention, and credential encryption are specified in `DATABASE.md`. |

## 9. Open architecture decisions

These choices need product/security input before implementation details are finalized:

1. What exact QRTechno server-to-server contract validates Evuedit tokens, resolves the stable user subject, and delegates Google Ads access: broker-issued short-lived token or proxied Google Ads request? What service authentication, audience/scope, timeout, and error semantics apply?
2. What is the exact approval UX for advertising writes: confirmation in qrtechno.com, explicit CLI intent, or both? What actions require approval?
3. Which PDF extractor/OCR runtime and supported page/language limits are required?
4. What retention/deletion semantics apply to local job artifacts, Bunny copies, planner sessions, and externally uploaded platform assets?
5. Where should encrypted platform credentials be stored for the initial self-hosted deployment, and how are encryption keys provisioned/rotated?
6. What audit event content and retention are required for Germany and India deployments?
7. What job/service-level targets and recovery expectations should constrain later queue/storage choices?
8. Which exact first-release Facebook and LinkedIn Ads functions are required beyond the current Google and read-only Meta capabilities?

## 10. Related documents

- `PROJECT.md` — business/product requirements, scope, assumptions, and open requirements.
- `DATABASE.md` — data entities, persistence, indexes, relationships, and retention requirements.
- `API_SPEC.md` — HTTP/WebSocket contracts and client behavior.
- `TECHNICAL_GUIDELINES.md` — implementation and security practices.
- `IMPLEMENTATION_PLAN.md` — sequenced implementation work after the requirements and architecture are approved.
