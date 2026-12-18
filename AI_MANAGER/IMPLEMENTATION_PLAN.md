# Evuedit Implementation Plan

## 1. Purpose

This plan sequences the engineering work needed to deliver the approved Evuedit product scope. It prioritizes the Google Ads gaps called out by the product owner, defines how user Google authorization and account selection should work, then expands the first-release capability gaps and later social publishing. It is a plan only; no implementation is started by this document.

The plan assumes local CLI and one self-hosted server first. Node.js and Python packages reuse the existing authenticated API service layer. Developers are a later audience than local creators and marketing teams.

## 2. Google Ads completion audit

| Capability | Current status | Assessment |
| --- | --- | --- |
| Discover accessible Google Ads accounts | Implemented in `internal/evumarketing.Client.ListAccessibleCustomers()` and `list_accessible_customers` tool | Returns directly accessible customer resource names. Current planner/client flow does not preserve a selected account for later requests. |
| Query campaign metrics/data | Implemented as generic read-only `query_ads_metrics` using GAQL `searchStream` | Can query campaign, ad group, keyword, search term, and metrics data. Client validates customer ID and non-empty query, but does not provide dedicated query builders/list/detail tools. |
| List campaigns | Partially available through `query_ads_metrics` with a GAQL campaign SELECT | No dedicated `list_campaigns` function or higher-level campaign pagination/filter/result contract. Add a focused tool so an agent does not need to invent GAQL for this common task. |
| Get campaign details/data | Partially available through `query_ads_metrics` with GAQL fields and campaign ID filter | No dedicated `get_campaign` function or constrained ID-based detail contract. Add a focused tool with an explicit data shape. |
| Generate Google Ads image assets | Implemented by `evuads` and `evumarketing generate_and_upload_assets` | Renders configured campaign image sizes and optional logo sizes. |
| Validate and upload standalone assets | Implemented with validate-only then apply; explicit upload tools/actions exist | Supports account-level Assets API mutations. Does not attach assets to a campaign or create/publish campaigns. Existing `evumarketing` package has no focused test files under `internal/evumarketing`; add direct unit/integration coverage. |
| Use each user's Google authorization from an SDK | Not implemented | Server reads operator environment variables. SDKs send an Evuedit bearer token and do not send Google OAuth credentials. Needs per-user connection and credential resolution on the server. |
| Select an account and continue a multi-step request | Partially implemented | Account listing exists, and later functions accept `customer_id`; there is no authenticated, durable account-selection state or disambiguation flow. User/account identity and permissions need to be checked for each action. |
| Create/publish campaigns | Out of first-release scope | Keep excluded from this plan's first-release Google work; design later with a proposal/approval flow and budget controls. |

### Required Google interaction flow

1. User signs in to Evuedit using an Evuedit token issued through their qrtechno.com profile.
2. User links Google Ads through qrtechno.com, which owns OAuth and refresh-token custody. The Node/Python SDK sends only the Evuedit bearer token; the Evuedit server resolves the QRTechno subject and obtains delegated short-lived access through the trusted backend broker/proxy contract.
3. On a request such as “show my campaigns” or “upload these assets,” planner selects the relevant Google Ads tool. The server resolves the caller identity and linked Google credential before dispatch.
4. If no Google account is linked, return a clear connect-Google action. If multiple customer accounts are accessible and the request does not identify one, return the available accounts and ask the user to choose; do not silently select one.
5. User selects/provides a customer ID. The server verifies that it is accessible to the linked Google identity and, when configured, supplies the manager account as `login-customer-id`.
6. Server executes a read-only campaign list/detail/metrics tool or prepares assets. For asset upload, render, validate with `validateOnly: true`, then apply only under the existing explicit upload intent/approval policy.
7. Return a readable response and structured raw data; include selected customer ID/name and action outcome. Never expose OAuth secrets in planner context, SDK arguments, logs, or result data.

The OAuth owner (qrtechno.com or Evuedit) is still an architecture decision. Treat this as a prerequisite decision, not as permission to invent an identity protocol.

## 3. Milestones and priority

Milestones are release gates; they are not a requirement to execute every task serially. Work is organized below into epics with independently reviewable child tasks. Tasks may run in parallel when their listed dependencies are complete.

| Milestone | Outcome | Priority / exit condition |
| --- | --- | --- |
| M0 — Contract decisions | Record the decided QRTechno OAuth ownership and resolve account-selection UX, deletion/approval rules, and first-release platform actions | EVU-001 ownership is decided; remaining M0 decisions block dependent implementation |
| M1 — Google Ads read/reporting completeness | Direct campaign list and campaign detail/data tools with tests and docs | Must provide account discovery, ambiguity handling, list, detail, and metrics reporting |
| M2 — User-scoped Google authorization | Connect/revoke Google account and resolve credentials by Evuedit identity | No per-user Ads action ships using one global server credential |
| M3 — Google multi-step agent flow | Link check → account discovery/selection → list/detail/metrics or asset generation/validation/upload | Explicit action, correct account isolation, response usable by CLI/API clients |
| M4 — First-release gaps | Deliver first-release PDF extraction and Facebook/LinkedIn Ads capabilities, plus existing creative/damage coverage | Scope limited to product-owner's named first-release areas; exact platform operations gated by M0 |
| M5 — Post-first-release social publishing | Scheduled Facebook, Instagram, and LinkedIn content | Separate scheduler lifecycle and approval after first release |
| M6 — Release readiness | Docs, packaging, deployment/security checks, cross-client verification | Acceptance measures report successful response generation, asset upload, and Ads stats |

### Epic register and parallel workstreams

| Epic | Outcome | Child tasks | Prerequisites | Parallelization |
| --- | --- | --- | --- | --- |
| EPIC-00 — Product and platform contracts | Approved OAuth, account selection, write approval, and platform scope decisions | EVU-001–004 | None | Can run alongside technical test foundation EPIC-01 and PDF contract discovery EPIC-04 |
| EPIC-01 — Google Ads read/reporting | Tested client plus campaign list, detail, metrics, and safe generic GAQL | EVU-010–014 | None for EVU-010; remaining tasks depend on EVU-010 | EVU-011, EVU-012, EVU-013, and EVU-014 can proceed in parallel after EVU-010 |
| EPIC-02 — User-scoped Google authorization | User identity, Google connection, per-user credential resolution, and SDK-safe connection API | EVU-020–023 | EVU-001 | Credential implementation tasks can overlap campaign-query work after identity/OAuth contracts are settled |
| EPIC-03 — Google account selection and agent flow | Explicit account choice and reliable report/upload journey | EVU-024, EVU-030–032 | EPIC-00 decisions; EPIC-01; relevant EPIC-02 tasks | Result-envelope and upload hardening can overlap after identity/account contracts; end-to-end scenarios follow both |
| EPIC-04 — PDF extraction | PDF/OCR contract, server extraction, then inference transformation | EVU-040–042 | Product decision on extraction requirements | EVU-040 can run alongside Google epics; EVU-041 then EVU-042 are sequential |
| EPIC-05 — Facebook Ads | Deliver approved Facebook/Meta Ads capabilities | EVU-043 | EVU-004 and user-scoped platform auth | Can run alongside EPIC-06 after shared auth boundary is ready |
| EPIC-06 — LinkedIn Ads | Deliver approved LinkedIn Ads capabilities | EVU-044 | EVU-004 and user-scoped platform auth | Can run alongside EPIC-05 after shared auth boundary is ready |
| EPIC-07 — Platform entitlement and success measurement | Consistent Evuedit entitlement and first-release acceptance reporting | EVU-045–046 | Platform auth and applicable Ads epics | EVU-045 follows platform adapters; EVU-046 can define measurements earlier but final verification follows them |
| EPIC-08 — Scheduled social publishing (later release) | Durable scheduling and publish/status lifecycle for Meta and LinkedIn | EVU-050–053 | Post-first-release; EPIC-00 policy and platform auth | Meta and LinkedIn adapter work can proceed in parallel after shared scheduler contract and scheduler are ready |
| EPIC-09 — Release readiness and lifecycle | SDK/API parity, data cleanup, regional security readiness, Markdown linting, release verification | EVU-060–064 | Relevant feature epics; product decisions for retention/privacy | Documentation/contract alignment and lint setup can proceed as APIs stabilize; final release verification is last |

**How to add an epic:** assign a stable `EPIC-NN` ID, state its outcome, scope, owner, dependencies, and parallel workstreams in this register, then add uniquely identified `EVU-NNN` child tasks with the task template below. Keep tasks small enough for an independent review and test cycle. Add only cross-epic blocking dependencies to the epic register; record detailed dependencies on each child task.

## 4. Task standards

Epics group related outcomes; EVU task IDs remain the independently implementable work items. The existing task IDs are retained so cross-references and dependencies remain stable.

Every task below is intended to be independently reviewable and testable. “Integration tests” should use mocked HTTP/OAuth/provider servers where real credentials would make tests nondeterministic. Live provider smoke tests are separate, opt-in checks and must not be required in CI.

Definition of done (DoD) for every implementation task:

- Acceptance criteria are met and relevant tests pass.
- Existing behavior is preserved unless the task explicitly changes it.
- Schemas, documentation, and Node/Python client behavior are updated where the public contract changes.
- Logs and errors contain no secrets; authorization and validation are tested.
- Change is reviewed for compatibility, security, and cleanup behavior.

## 5. Detailed tasks

### EPIC-00 — Product and platform contracts

Resolve the product and integration contracts that block secure implementation. These are decision tasks, not coding authorization.

#### EVU-001: Define Google OAuth ownership and identity handoff

- **Description:** Record the approved ownership decision: qrtechno.com owns Google OAuth consent/callback, refresh-token custody, reconnect, revoke, and Evuedit user-token issuance. Define the server identity/delegated-access handoff boundary and explicitly leave QRTechno endpoint/auth details to EVU-023.
- **Expected files/modules:** `AI_MANAGER/PROJECT.md`, `AI_MANAGER/ARCHITECTURE.md`, `AI_MANAGER/API_SPEC.md`, `AI_MANAGER/DATABASE.md`.
- **Dependencies:** None.
- **Acceptance criteria:** This decision is recorded in PROJECT, ARCHITECTURE, DATABASE, and API_SPEC: QRTechno owns OAuth and refresh-token custody; Evuedit validates the QRTechno-issued Evuedit token to a stable user subject; server-to-server broker/proxy obtains delegated Google Ads access; SDK calls send only the Evuedit token; Google OAuth secrets never enter prompts, tool arguments, SDK request bodies, or logs. EVU-023 owns the exact endpoint/protocol contract.
- **Unit tests:** Not applicable to decision record.
- **Integration tests:** Not applicable; document a future mocked OAuth acceptance flow.
- **Definition of done:** Product-owner direction is captured consistently in the linked docs; remaining endpoint-level contract is assigned to EVU-023. This decision task is complete.

#### EVU-002: Define Ads account selection and ambiguity behavior

- **Description:** Define deterministic Google Ads customer selection, zero/one/multiple-account behavior, account ID canonicalization, planner clarification, and optional session-scoped selection after discovery.
- **Expected files/modules:** `AI_MANAGER/PROJECT.md`, `AI_MANAGER/API_SPEC.md`, `AI_MANAGER/ARCHITECTURE.md`.
- **Dependencies:** EVU-001.
- **Acceptance criteria:** Contract defines zero, one, and multiple accessible-account behavior; only an exact accessible ID or unique exact name resolves an account; ambiguity never executes a tool; one-account default is transparent; explicit choices are scoped to the authenticated principal, named session, and Google connection; access is revalidated before every operation; manager context is distinct from target customer ID.
- **Unit tests:** Not applicable to this decision-only task. Required selection-policy unit cases are listed for EVU-024 in `API_SPEC.md`.
- **Integration tests:** Not applicable to this decision-only task. Required planner/account-resolution scenarios are listed for EVU-024 in `API_SPEC.md`.
- **Definition of done:** Decision and behavioral test matrix are documented for CLI and server flows; this contract task is complete.

#### EVU-003: Define external action confirmation and audit requirements

- **Description:** Confirm approval semantics for Google asset upload and set policy for later campaign writes/social posts. Define audit fields and whether account/budget constraints apply.
- **Expected files/modules:** `AI_MANAGER/PROJECT.md`, `AI_MANAGER/ARCHITECTURE.md`, `AI_MANAGER/API_SPEC.md`, `AI_MANAGER/DATABASE.md`.
- **Dependencies:** None; EVU-001 informs credential identity fields.
- **Acceptance criteria:** Policy distinguishes read-only query, standalone asset upload, campaign mutation, and social publication; identifies approval source and required audit data for each.
- **Unit tests:** Not applicable to decision record.
- **Integration tests:** Not applicable; create acceptance scenarios.
- **Definition of done:** Policy approved; later mutation tasks can implement without guessing approval behavior.

#### EVU-004: Lock first-release Facebook and LinkedIn Ads functions

- **Description:** Define the exact account discovery, campaign listing, metrics, creative/asset upload, and campaign actions expected for Facebook and LinkedIn first release. Confirm platform API access/app-review readiness.
- **Expected files/modules:** `AI_MANAGER/PROJECT.md`, `AI_MANAGER/API_SPEC.md`, `AI_MANAGER/ARCHITECTURE.md`.
- **Dependencies:** None.
- **Acceptance criteria:** Each platform has a concrete operation list, auth scopes, request/result examples, and known platform access prerequisites; unsupported operations are excluded.
- **Unit tests:** Not applicable to decision record.
- **Integration tests:** Not applicable; provider mock coverage is defined per implementation task.
- **Definition of done:** Product owner approves a testable scope for each platform.

### EPIC-01 — Google Ads read/reporting

Provide reliable, focused Google Ads account/campaign reporting tools with regression coverage.

#### EVU-010: Add direct tests for current Google Ads client and agent

- **Description:** Establish regression coverage for the existing client and tool behaviors before expanding the registry.
- **Expected files/modules:** `internal/evumarketing/client_test.go`, `internal/evumarketing/agent_test.go`, optionally `marketing_test.go`; targets `internal/evumarketing/client.go`, `agent.go`, and `marketing.go`.
- **Dependencies:** None.
- **Acceptance criteria:** Tests cover OAuth bearer refresh behavior via a fake token source/transport, `login-customer-id`, account discovery, read-only GAQL request, validation-only mutation, approved apply, rejected apply, invalid customer ID, API error, and malformed response.
- **Unit tests:** Add table tests for ID normalization, tool argument validation, empty query/operations, approval gate, and response marshaling.
- **Integration tests:** Use `httptest` Google Ads endpoints and fake OAuth token endpoint; assert HTTP method, path, headers, and JSON body. No live Google credentials.
- **Definition of done:** Focused package tests pass and demonstrate no mutation occurs on validation-only/rejected paths.

#### EVU-011: Add campaign list tool

- **Description:** Provide a purpose-built `list_campaigns` tool instead of requiring the LLM/user to author GAQL. Support customer ID, date/status filters, and bounded result paging as supported by Google Ads v26 searchStream.
- **Expected files/modules:** `internal/evumarketing/client.go`, `internal/evumarketing/agent.go`, `tools/evumarketing/tools.json`, `marketing.go`, `docs/modules/evumarketing.md`.
- **Dependencies:** EVU-010.
- **Acceptance criteria:** Tool accepts validated customer ID and optional supported filters; builds a read-only allowlisted GAQL query; returns campaign ID, name, status, and documented summary fields; user can request all/active/paused campaigns; output is bounded and reports truncation/page continuation when applicable.
- **Unit tests:** Query-builder tests for filters and escaping, invalid status/date, schema/argument tests, empty campaign result, paging token handling.
- **Integration tests:** Mock `searchStream` response chunks and verify only SELECT is issued, correct customer ID and login header are used, errors are normalized, and response fields map to stable JSON.
- **Definition of done:** Tool is discoverable in capabilities/planner, CLI path works, docs have examples and tests pass.

#### EVU-012: Add campaign detail tool

- **Description:** Add `get_campaign` for a specific campaign ID, returning stable campaign metadata and status. Do not expose arbitrary GAQL through this tool.
- **Expected files/modules:** `internal/evumarketing/client.go`, `internal/evumarketing/agent.go`, `tools/evumarketing/tools.json`, `marketing.go`, `docs/modules/evumarketing.md`.
- **Dependencies:** EVU-010.
- **Acceptance criteria:** Requires an accessible customer ID and campaign ID; performs a read-only campaign lookup; returns not-found/permission errors clearly; no mutation fields or operations are accepted.
- **Unit tests:** Validate IDs, required fields, response conversion, not-found/multiple-result behavior.
- **Integration tests:** Mock GAQL response and assert query includes exact campaign ID predicate and SELECT only.
- **Definition of done:** Tool discoverable and documented; unit and mocked API tests pass.

#### EVU-013: Add campaign performance summary tool

- **Description:** Provide a constrained `get_campaign_metrics` function for common analytics requests and safe date ranges, while preserving `query_ads_metrics` for advanced read-only GAQL.
- **Expected files/modules:** `internal/evumarketing/client.go`, `internal/evumarketing/agent.go`, `tools/evumarketing/tools.json`, `marketing.go`, `docs/modules/evumarketing.md`.
- **Dependencies:** EVU-010, EVU-012.
- **Acceptance criteria:** Supports campaign ID or documented account-level scope, date range/date presets, and known metric fields (impressions, clicks, cost micros, conversions); returns period, currency context where obtainable, and normalized display cost without losing raw micros.
- **Unit tests:** Date parsing/range constraints, cost micros conversion, zero/missing metrics, invalid campaign ID, supported metric selection.
- **Integration tests:** Mock GAQL request and rows; verify correct date predicate and response normalization.
- **Definition of done:** Common analytics request is answerable without model-authored GAQL; advanced query remains available and all tests pass.

#### EVU-014: Improve raw GAQL safety and result limits

- **Description:** Ensure generic `query_ads_metrics` remains read-only and bounded, with explicit input/output limits and clear errors for unsupported or non-SELECT statements.
- **Expected files/modules:** `internal/evumarketing/client.go`, `internal/evumarketing/agent.go`, `tools/evumarketing/tools.json`, `docs/modules/evumarketing.md`.
- **Dependencies:** EVU-010.
- **Acceptance criteria:** Only read-only SELECT is accepted; query length/result bytes/time are bounded; `cost_micros` is labeled; API errors do not leak OAuth secrets; cancellation/timeouts propagate.
- **Unit tests:** Reject mutation statements, malformed/oversized query, metric conversion and error redaction.
- **Integration tests:** Mock slow/oversized/error searchStream responses; verify deadline and bounded body handling.
- **Definition of done:** Generic query is safe for agent exposure and documented limits match implementation.

### EPIC-02 — User-scoped Google authorization

Move from operator-wide Google credentials to QRTechno-owned user authorization resolved for the authenticated Evuedit principal.

#### EVU-020: Define and add user identity context to server principals

- **Description:** Extend authenticated request context so QRTechno-issued Evuedit tokens resolve to a stable QRTechno user subject suitable for provider authorization. Keep the server admin principal separate and retain compatibility only for explicitly supported local/self-hosted tokens.
- **Expected files/modules:** `server.go`, `server_tokens.go`, token/user identity model in `AI_MANAGER/DATABASE.md`, middleware tests.
- **Dependencies:** EVU-001.
- **Acceptance criteria:** Every authenticated user request has an unambiguous principal ID; existing token hash/expiry/revocation checks remain; legacy tokens have a documented migration/backfill behavior; admin cannot be mistaken for an end-user identity.
- **Unit tests:** Token-to-principal, expired/revoked/unknown token, legacy mapping and admin isolation.
- **Integration tests:** Authenticated HTTP and WebSocket requests resolve the same identity and job ownership is preserved.
- **Definition of done:** Identity contract works for existing tokens without exposing token values or breaking job isolation.

#### EVU-021: Integrate the QRTechno Google authorization broker

- **Description:** Integrate the QRTechno-owned Google OAuth handoff. Evuedit must not implement Google's user consent/callback or store Google refresh tokens. Implement only the agreed server-to-server broker/proxy client, scoped identity binding, connection metadata/status, and safe failure handling.
- **Expected files/modules:** New `internal/platformauth/google` or equivalent; `server.go`/new auth handlers; `DATABASE.md`; `API_SPEC.md`; deployment secret/key configuration.
- **Dependencies:** EVU-001, EVU-020.
- **Acceptance criteria:** QRTechno remains authoritative for Google consent and refresh-token lifecycle; Evuedit authenticates service-to-service, binds delegated access to the validated Evuedit principal, receives only the agreed delegated short-lived access or proxy result, and never persists/returns the Google refresh token. Connection status and revocation state are available without exposing credentials.
- **Unit tests:** Broker request authentication, subject binding, delegated-token expiry/cache behavior, not-connected/revoked/timeout errors, and secret redaction.
- **Integration tests:** Mock QRTechno identity/broker endpoints and Google Ads API; verify two Evuedit users receive isolated delegated authorization and QRTechno retains refresh/revoke ownership.
- **Definition of done:** QRTechno handoff works in the self-hosted deployment and security review confirms Evuedit never owns user refresh tokens.

#### EVU-022: Replace global Google client with per-user credential resolver

- **Description:** Construct Google Ads clients from the authenticated principal's linked credential; retain environment credentials only for explicitly documented local CLI/development mode or remove them per migration decision.
- **Expected files/modules:** `internal/evumarketing/client.go`, `marketing.go`, server tool invocation/context, new credential repository interface and tests.
- **Dependencies:** EVU-020, EVU-021.
- **Acceptance criteria:** Server Ads calls resolve the caller's Google authorization through QRTechno; unlinked/revoked users get actionable errors; one user's authorization cannot be used for another principal; short-lived access is refreshed/delegated through QRTechno and secret material is redacted.
- **Unit tests:** Broker resolver success, not linked, revoked, delegated-token expiry, timeout, credential isolation, and MCC configuration.
- **Integration tests:** Two authenticated users map to different mocked QRTechno subjects/access grants; requests use the correct delegated authorization and customer-manager header.
- **Definition of done:** All server Ads tools use the caller-scoped client; no silent fallback to a shared operator token in user-facing mode.

#### EVU-023: Add platform connection APIs and SDK methods

- **Description:** Expose the agreed account connect/status/revoke handoff through API and add matching Node/Python client methods only for non-secret-safe operations. Avoid returning OAuth refresh/access tokens to SDK callers.
- **Expected files/modules:** `server.go` or auth handlers, `packages/node-client/src/index.js`, `packages/node-client/types/index.d.ts`, Python `client.py`, tests, `AI_MANAGER/API_SPEC.md`.
- **Dependencies:** EVU-001, EVU-020, EVU-021.
- **Acceptance criteria:** SDK-safe APIs return provider connection metadata/status only. Google connect/revoke UI and OAuth endpoints remain QRTechno-owned. Evuedit server uses the approved backend broker contract; secrets are omitted; account status is scoped to the authenticated principal; SDKs expose parity or document intentional differences.
- **Unit tests:** URL/state validation and client response mapping in both SDKs.
- **Integration tests:** Mock server verifies auth, ownership, expiry, no token leakage, and cross-SDK response shape.
- **Definition of done:** Contract and both SDKs agree; API docs and package examples are updated.

### EPIC-03 — Google account selection and agent flow

Connect account discovery and explicit account choice to campaign reporting and validated asset uploads.

#### EVU-024: Support explicit account selection and session context

- **Description:** Let agent/CLI flow list linked user's accessible accounts, ask for selection when multiple accounts exist, accept a user-selected customer ID, validate ownership, and optionally persist selection only if EVU-002 approves.
- **Expected files/modules:** `internal/evumarketing/agent.go`, `marketing.go`, planner session state in `evuai_session.go`, server planner/job dispatch, `tools/evumarketing/tools.json`.
- **Dependencies:** EVU-002, EVU-011, EVU-020, EVU-022.
- **Acceptance criteria:** Zero accounts returns a connect/access message; one account may be proposed transparently; multiple accounts require explicit selection; selected customer is revalidated on each call; any remembered selection is scoped by principal and session and can be cleared.
- **Unit tests:** 0/1/many account routing, invalid selection, stale/revoked access, session isolation, explicit clear.
- **Integration tests:** Planner-to-tool path with two users and multiple accounts never crosses account ownership; request still works when no session is provided.
- **Definition of done:** Account selection works consistently in CLI and server agent flows, and is covered by tests/docs.

#### EVU-030: Create an explicit Google account context/result envelope

- **Description:** Standardize outputs for list campaigns, campaign details, metrics, and upload to include selected customer ID/name, action, readable answer, raw result, and request/job reference where available.
- **Expected files/modules:** `internal/evumarketing/agent.go`, `marketing.go`, job result construction, Node/Python response tests, `docs/modules/evumarketing.md`.
- **Dependencies:** EVU-011, EVU-012, EVU-013, EVU-024.
- **Acceptance criteria:** Responses identify the target account and period/action; raw values are preserved; human-readable costs include account currency when available; errors distinguish user authorization, account access, validation, and provider failures.
- **Unit tests:** Envelope formatting, currency/micros display, empty results and error classification.
- **Integration tests:** Job and CLI outputs for query, detail, list, and errors share the documented schema.
- **Definition of done:** CLI, server jobs, and both SDKs can consume consistent Google Ads result objects.

#### EVU-031: Harden asset upload validation and idempotency

- **Description:** Verify rendered assets against the selected `ads_templates.json` catalog and Google requirements; make retries safe from accidental duplicate upload where API supports stable mutation identity; preserve validate-only preview and explicit apply.
- **Expected files/modules:** `marketing.go`, `ads.go`, `internal/evumarketing/client.go`, asset catalog, tool schemas, tests.
- **Dependencies:** EVU-010, EVU-003, EVU-022.
- **Acceptance criteria:** Complete batch is rendered and validated before apply; validation errors identify asset(s); approved apply targets chosen account only; timeout/uncertain outcome is reported without blind duplicate retry; generated local assets can be cleared independently of remote assets.
- **Unit tests:** Invalid dimensions/size/type, partial validation failures, duplicate/idempotency handling, pending batch cleanup, apply denied.
- **Integration tests:** Mock validateOnly and mutate requests including timeout-after-acceptance and partial provider error; assert no duplicate automatic retry.
- **Definition of done:** Upload recovery and cleanup behavior is documented, tested, and does not delete remote assets during local rejection.

#### EVU-032: Add end-to-end planner account-to-action scenarios

- **Description:** Validate natural language sequences such as “show accounts,” “show campaigns for account X,” “report conversions this month,” and “upload these assets to account X.” Ensure missing account choice triggers clarification.
- **Expected files/modules:** `evuai_test.go`, `server_websocket_test.go`, Google agent tests, `examples/` or test fixtures, docs.
- **Dependencies:** EVU-011, EVU-012, EVU-013, EVU-024, EVU-030, EVU-031.
- **Acceptance criteria:** Planner chooses the proper tool; account IDs come from user input/selection; read requests remain read-only; upload only runs on explicit submit intent and validates first; no campaign-create claim is made.
- **Unit tests:** Deterministic router fixtures for intents, missing account, ambiguous account, report dates, and upload consent.
- **Integration tests:** Mock planner plus fake Google API from account discovery through final output; include denied consent and API failure paths.
- **Definition of done:** Test scenarios are in regression suite and guide reflects actual agent behavior.

### EPIC-04 — PDF extraction

Deliver the first-release PDF extraction and optional extracted-text inference flow.

#### EVU-040: Select PDF extraction/OCR contract and engine

- **Description:** Decide extraction/OCR engine, language support, file/page limits, evidence format, and runtime/licensing constraints, then document the choice.
- **Expected files/modules:** `AI_MANAGER/PROJECT.md`, `ARCHITECTURE.md`, `API_SPEC.md`, `DATABASE.md`, `TECHNICAL_GUIDELINES.md`.
- **Dependencies:** Product answers in PROJECT open question 6.
- **Acceptance criteria:** Defines digital/scanned PDF behavior, page-number/evidence schema, timeout/size limits, and supported languages; accepted engine licensing and deployment requirements are recorded.
- **Unit tests:** Not applicable to decision record; specify fixtures and extraction correctness targets.
- **Integration tests:** Not applicable to decision record; specify OCR/container smoke requirements.
- **Definition of done:** Product and engineering sign off before engine implementation.

#### EVU-041: Implement server PDF extraction job

- **Description:** Accept PDF upload, extract text/OCR with page-level provenance and warnings, and return text artifact plus structured response within documented limits.
- **Expected files/modules:** New PDF module under `internal/` or existing Go module boundary, `server.go` upload schema, `tools/` schema, `packages/python-client/src/evuedit_client/document_extraction.py`, Node/Python clients if requested, docs and test fixtures.
- **Dependencies:** EVU-040.
- **Acceptance criteria:** Valid PDF produces text per page; scanned documents follow chosen OCR behavior; invalid/encrypted/oversized/page-limit files fail clearly; cancellation and retention work; no raw path exposed.
- **Unit tests:** MIME/signature validation, page ordering, extraction warning and malformed result handling.
- **Integration tests:** API upload with text PDF, scanned PDF, invalid PDF, oversized PDF, timeout/cancel; mocked/external engine as appropriate.
- **Definition of done:** CLI/server/SDK support matches approved scope and PDF test fixtures pass.

#### EVU-042: Chain extracted PDF text into inference safely

- **Description:** Add a workflow/job orchestration path that passes bounded extracted page text to `generate_text` for structured extraction/summarization, preserving page evidence in output.
- **Expected files/modules:** inference job dispatcher, PDF adapter, schema under `tools/`, Python document extraction helper, client tests, `docs/modules/evuinference.md`.
- **Dependencies:** EVU-041.
- **Acceptance criteria:** Only extracted text is sent to inference; prompt size is bounded/chunked by page; generated page references must be integer pages and validated; malformed/truncated model output produces actionable partial/failure status rather than invalid result.
- **Unit tests:** Chunk boundaries, evidence page validation, JSON truncation/repair policy and page mapping.
- **Integration tests:** Mock extractor and inference provider; cover multi-page success, provider timeout, invalid evidence, malformed output and cancellation.
- **Definition of done:** The flow completes without sending raw PDF bytes to a text model and maintains traceable page evidence.

### EPIC-05 — Facebook Ads

Deliver only product-approved Facebook/Meta Ads capabilities.

#### EVU-043: Specify and implement Facebook Ads first-release tools

- **Description:** Based on EVU-004, add the agreed Facebook/Meta account, campaign, reporting, and any approved write tools through a platform adapter. Keep current read-only behavior unless explicit write scope and approval is approved.
- **Expected files/modules:** `internal/evumeta/`, `evumeta.go`, `tools/evumeta/tools.json`, server credential resolver, docs and tests.
- **Dependencies:** EVU-004, EVU-020, platform credential design, Meta app/API access approval.
- **Acceptance criteria:** Only approved functions are exposed; connected-user authorization is enforced; paging/report filters validate; read vs write is obvious; errors/rate limits are normalized; credentials redacted.
- **Unit tests:** Schema validation, account/object ID validation, pagination, date/field filters, response normalization, authorization and retry behavior.
- **Integration tests:** Mock Meta API for account → campaign → stats; test token isolation, rate limits, revoked token, and write approval if writes are in scope.
- **Definition of done:** Product-approved Facebook Ads scenarios work through CLI/server and are documented with no unsupported operations advertised.

### EPIC-06 — LinkedIn Ads

Deliver only product-approved LinkedIn Ads capabilities.

#### EVU-044: Implement LinkedIn Ads adapter and first-release tools

- **Description:** Add LinkedIn Ads tools for the exact functions approved in EVU-004, using separate API adapter and capability schemas.
- **Expected files/modules:** new `internal/evulinkedin/` (or agreed package), `tools/evulinkedin/tools.json`, planner registration, server capability filtering, docs and tests.
- **Dependencies:** EVU-004, EVU-020, platform credential design, LinkedIn API/app access approval.
- **Acceptance criteria:** Only approved LinkedIn operations are available to a linked user; account and campaign IDs validated; reporting normalized; rate/permission errors readable; no credentials leak.
- **Unit tests:** Query construction/validation, response mapping, pagination, auth and error handling.
- **Integration tests:** Mock LinkedIn API account/reporting and per-user token isolation; test missing scopes and provider outage.
- **Definition of done:** LinkedIn first-release use cases pass via CLI/server and appear accurately in capability docs.

### EPIC-07 — Platform entitlement and success measurement

Apply Evuedit access consistently across platform tools and measure release outcomes.

#### EVU-045: Bind all external platform tools to Evuedit entitlement

- **Description:** Ensure platform capabilities require an active Evuedit principal plus linked platform account, and hide/deny unavailable operations at both capability and execution layers.
- **Expected files/modules:** server auth/capability handlers, Google/Meta/LinkedIn adapter dispatch, token model, tests.
- **Dependencies:** EVU-020, EVU-021, EVU-022, EVU-043, EVU-044.
- **Acceptance criteria:** Missing/expired Evuedit token receives 401; valid Evuedit token with no platform link receives connect action/error; revoked platform link blocks subsequent request; capability discovery does not reveal another user's account state.
- **Unit tests:** Entitlement and connection policy matrix.
- **Integration tests:** Two users with separate platform credentials, revoked/expired combinations, capabilities and execution endpoints.
- **Definition of done:** Auth gating is consistent across planner, direct jobs, and both SDKs.

#### EVU-046: Deliver first-release acceptance and reporting dashboard/export

- **Description:** Define and verify success measures: successful response generation, asset upload success, and advertising statistics reporting, including counts/failure categories and period.
- **Expected files/modules:** server stats response, admin/client reporting surfaces if specified, docs, examples, acceptance tests.
- **Dependencies:** EVU-030, EVU-031, EVU-043, EVU-044; target thresholds from PROJECT open question 10.
- **Acceptance criteria:** Metrics are attributable to Evuedit principal without recording secrets; report distinguishes attempted/succeeded/failed uploads and successful stats retrieval; thresholds are explicitly documented.
- **Unit tests:** Counters and aggregation, reset/persistence semantics, no cross-user attribution.
- **Integration tests:** Simulated full request flows update expected measurements and errors do not count as successful operations.
- **Definition of done:** Release acceptance report can be produced reproducibly from agreed test/deployment data.

### EPIC-08 — Scheduled social publishing (post-first-release)

Add durable scheduling and platform publishing only after the first release.

#### EVU-050: Define social post API and lifecycle

- **Description:** Finalize schedule/create/update/cancel/status lifecycle, timezone behavior, media constraints, retries, idempotency, audit, and deletion behavior for Facebook, Instagram, and LinkedIn.
- **Expected files/modules:** `AI_MANAGER/PROJECT.md`, `ARCHITECTURE.md`, `API_SPEC.md`, `DATABASE.md`.
- **Dependencies:** EVU-003, EVU-004, EVU-020.
- **Acceptance criteria:** Defines lifecycle state machine, ownership, edit/cancel cutoff, platform-specific constraints, idempotency, retry and audit rules.
- **Unit tests:** Not applicable to decision record; state transition test cases specified.
- **Integration tests:** Not applicable; scheduler/provider mock scenarios specified.
- **Definition of done:** Product approves contracts before implementation.

#### EVU-051: Add durable scheduled-post persistence and dispatcher

- **Description:** Implement scheduled post records and a single-server scheduler that claims due posts, dispatches to platform adapters, persists attempts, and resumes safely after restart.
- **Expected files/modules:** scheduler package, database/storage layer, `DATABASE.md`, service startup, deployment config, tests.
- **Dependencies:** EVU-050; selected persistence mechanism.
- **Acceptance criteria:** Due work is dispatched once under restart/retry conditions; time zone/DST handled by stored UTC instant plus source zone; failed work has retry/terminal state; scheduler does not block the media-job queue.
- **Unit tests:** Due-time calculations, DST, lock/claim transitions, retry policy.
- **Integration tests:** Restart recovery, duplicate worker prevention, provider failure and cancellation.
- **Definition of done:** Durable scheduler passes fault-injection tests for the single-server deployment.

#### EVU-052: Implement Facebook/Instagram scheduled publishing

- **Description:** Add media post creation and status tracking for approved Meta placements through the social publishing adapter.
- **Expected files/modules:** `internal/evumeta/` publishing adapter, social scheduler integration, schemas, SDK methods, docs/tests.
- **Dependencies:** EVU-050, EVU-051, EVU-043, approved Meta scopes/app review.
- **Acceptance criteria:** User can schedule, inspect, cancel where allowed, and receive final provider status; media constraints and approval behavior enforced.
- **Unit tests:** Payload validation, timezone conversion, status transitions and idempotency.
- **Integration tests:** Mock publish API success, delayed processing, rejection, retry, revoked auth and duplicate request.
- **Definition of done:** End-to-end post lifecycle works for approved Facebook/Instagram use cases.

#### EVU-053: Implement LinkedIn scheduled publishing

- **Description:** Add scheduled LinkedIn publishing for approved post types through the LinkedIn adapter.
- **Expected files/modules:** `internal/evulinkedin/` publishing adapter, scheduler integration, schemas, SDK methods, docs/tests.
- **Dependencies:** EVU-050, EVU-051, EVU-044, LinkedIn API/app approval.
- **Acceptance criteria:** Same lifecycle and user isolation as other platforms; LinkedIn-specific media constraints and errors are surfaced.
- **Unit tests:** Payload mapping, constraints, status/idempotency transitions.
- **Integration tests:** Mock success, provider processing delay, rejection, retry and expired token.
- **Definition of done:** End-to-end LinkedIn schedule/publish/status flow passes tests and docs.

### EPIC-09 — Release readiness and lifecycle

Align contracts, SDKs, cleanup guarantees, regional security review, and release acceptance.

#### EVU-060: Align public API schemas and SDK parity

- **Description:** Verify every server route/schema/example is represented consistently in API_SPEC and supported Node/Python client methods; decide OpenAPI generation/publishing approach.
- **Expected files/modules:** `AI_MANAGER/API_SPEC.md`, `tools/`, `server.go`, `packages/node-client/`, `packages/python-client/`, tests.
- **Dependencies:** Relevant M1–M4 API tasks.
- **Acceptance criteria:** Public request/response/error fields match implementation; Node/Python behavior is equivalent for promised functionality; compatibility and deprecation policy recorded.
- **Unit tests:** Schema contract tests and SDK serialization tests.
- **Integration tests:** Same API fixtures exercised from both SDKs.
- **Definition of done:** Documentation and client behavior pass contract checks.

#### EVU-061: Define retention, deletion, and account disconnect behavior

- **Description:** Map user asset clearing to job artifacts, pending local batches, Bunny copies, planner sessions, and platform connections; implement only the approved deletion scope.
- **Expected files/modules:** `AI_MANAGER/PROJECT.md`, `DATABASE.md`, `API_SPEC.md`, server cleanup and asset/session routes, Bunny integration, docs/tests.
- **Dependencies:** Product answer to PROJECT open question 2; EVU-021 for platform connection deletion.
- **Acceptance criteria:** Each data class has retention, user delete/revoke operation, result semantics, and propagation limits; local pending-asset rejection cannot delete remote Ads assets; secrets securely erased/invalidated per policy.
- **Unit tests:** Ownership, deletion idempotency, pending/local vs remote object separation.
- **Integration tests:** User deletes an asset/job/connection and verify server/Bunny/provider behavior promised by contract.
- **Definition of done:** User-visible cleanup guarantees are accurate and tested.

#### EVU-062: Security and deployment readiness for India and Germany

- **Description:** Review data flows, scopes, consent, retention, audit, encryption/key management, TLS and deployment guidance for target regions. Obtain qualified privacy/legal review where required.
- **Expected files/modules:** `AI_MANAGER/PROJECT.md`, `ARCHITECTURE.md`, `DATABASE.md`, `TECHNICAL_GUIDELINES.md`, deployment/docs and threat model.
- **Dependencies:** EVU-021, EVU-045, EVU-061; regional requirements from product/security stakeholders.
- **Acceptance criteria:** Data inventory and transfer locations documented; secrets/key controls and deletion policy tested; unresolved legal/data-residency gaps are launch blockers or explicitly accepted risks.
- **Unit tests:** Secret redaction, storage permission, access policy tests.
- **Integration tests:** Deployment configuration checks and credential isolation tests.
- **Definition of done:** Security review findings resolved or formally accepted before regional release.

#### EVU-064: Add Markdown linting to project checks

- **Description:** Select and configure a Markdown linter for repository documentation, provide a repeatable local command, and add it to the appropriate CI or release checks.
- **Expected files/modules:** Markdown linter configuration, dependency or tool-version declaration, CI/build checks, and `AI_MANAGER/TECHNICAL_GUIDELINES.md` or contributor documentation with the command.
- **Dependencies:** None; coordinate with EVU-060 to align lint rules with the documented API and repository conventions.
- **Acceptance criteria:** A pinned or otherwise reproducible linter checks maintained Markdown files; generated/vendor content is excluded intentionally; rules cover common formatting errors while supporting the repository's Markdown features; contributors can run the same check locally and CI fails on violations.
- **Unit tests:** Not applicable to the linter itself; add a small fixture or documented check demonstrating that a known violation fails.
- **Integration tests:** Run the linter over all maintained Markdown documentation and verify the CI/release workflow invokes it.
- **Definition of done:** Markdown linting is documented, reproducible locally, clean across maintained docs, and enforced in automated checks.

#### EVU-063: Release build and acceptance verification

- **Description:** Build supported server/CLI artifacts and run acceptance scenarios for response generation, image upload, Google Ads account/campaign reporting, and enabled first-release platforms.
- **Expected files/modules:** CI/build/release scripts, `TESTING.md`, docs, test fixtures and examples.
- **Dependencies:** M1–M4 exit criteria; EVU-046; EVU-060; EVU-062; EVU-064.
- **Acceptance criteria:** Clean build on supported targets; all relevant Go and SDK suites pass; Markdown lint passes; mocked provider tests run in CI; optional live smoke checklist is safe and opt-in; acceptance measures meet approved thresholds.
- **Unit tests:** Full relevant unit suites.
- **Integration tests:** Server/client end-to-end jobs and mocked OAuth/Ads provider flows; no production mutation.
- **Definition of done:** Release checklist signed off and limitations/configuration documented.

## 6. Cross-cutting test requirements

- Google API tests must assert `Authorization: Bearer`, `login-customer-id` when configured, v26 URLs, customer/account isolation, and correct `validateOnly` values.
- Never use real OAuth tokens or live mutating API calls in routine CI. Provide an explicit operator-run sandbox smoke test for credentials and permission verification.
- Test OAuth expiry/revocation, missing scopes, account with zero/one/multiple customers, manager-account routing, malformed GAQL, empty campaign results, and currency/micros formatting.
- Test planner routing with deterministic fixtures so account IDs, dates, and write intent are not invented. Any ambiguous account selection must result in a question/selection response.
- Test both CLI and server paths; server checks include Evuedit token ownership, per-user platform credential lookup, WebSocket auth, and client package response parsing.
- Test external-write confirmation and retry/idempotency behavior, including provider timeout after an accepted mutation.
- Test privacy controls: no OAuth secrets in prompts, logs, errors, capabilities, SDK responses, or job result files.
- Test cleanup separately for local generated assets, uploaded job artifacts, Bunny copies, pending planner batches, and assets that already exist in Google/Meta/LinkedIn.

## 7. Dependency order summary

```mermaid
flowchart LR
    A[EVU-001 QRTechno identity handoff] --> B[EVU-020 user identity]
    A --> C[EVU-021 QRTechno broker integration]
    D[EVU-010 Google regression tests] --> E[EVU-011 campaign list]
    D --> F[EVU-012 campaign details]
    D --> G[EVU-013 metrics summary]
    D --> H[EVU-014 safe GAQL]
    B --> C --> I[EVU-022 per-user client]
    C --> J[EVU-023 connection API/SDK]
    K[EVU-002 account selection contract] --> L[EVU-024 account selection flow]
    E --> L
    F --> L
    I --> L
    L --> M[EVU-030 result envelope]
    I --> N[EVU-031 upload hardening]
    M --> O[EVU-032 end-to-end planner flow]
    N --> O
    P[EVU-040 PDF contract] --> Q[EVU-041 extraction job] --> R[EVU-042 text inference chain]
    S[EVU-004 Facebook/LinkedIn scope] --> T[EVU-043 Meta Ads]
    S --> U[EVU-044 LinkedIn Ads]
    I --> V[EVU-045 platform entitlement]
    T --> V
    U --> V
    W[EVU-050 social lifecycle] --> X[EVU-051 scheduler] --> Y[EVU-052 Meta publishing]
    X --> Z[EVU-053 LinkedIn publishing]
    AA[EVU-064 Markdown linting] --> AB[EVU-063 release verification]
```

## 8. Planning notes and open gates

- Current Google standalone asset upload, accessible-customer listing, and generic GAQL are not blank-slate tasks; EVU-010 adds missing regression protection before extensions.
- Campaign list and campaign details are partially possible today through hand-written GAQL. The plan adds dedicated safe tools because the product expects an AI agent to complete these common tasks reliably.
- Google OAuth data should not be pushed from the Node/Python package into every request. The intended design is: SDK sends Evuedit token; server resolves the QRTechno user subject; server calls the QRTechno broker/proxy for delegated access; Google refresh-token custody stays with QRTechno.
- The account chain should be explicit: discover accessible customer accounts → ask/receive selection if ambiguous → validate selected account → run campaign/reporting or asset operation against that account. Never pick an account solely from LLM inference.
- The Google Ads first-release scope is account discovery, campaign list/detail/analytics, and standalone image asset upload. Full campaign creation/publishing remains deferred pending later approval and safety controls.
- Facebook and LinkedIn Ads features need product-owner selection of exact operations and verified API/app access before their implementation tasks can be estimated confidently.
- Service-level targets, data retention semantics, privacy requirements, API compatibility policy, and the exact QRTechno broker protocol remain gates noted in `PROJECT.md`, `ARCHITECTURE.md`, and `API_SPEC.md`.
