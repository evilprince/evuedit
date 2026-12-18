# Evuedit Product Requirements

## Document status

Requirements draft for review. This document describes the product evidenced by the repository README and module, server, workflow, and client documentation. Architecture design and implementation planning are out of scope until this draft is approved.

## 1. Product summary

Evuedit is an AI agent orchestrator platform for marketing activities. It is exposed through a local command-line application (`evuedit`), a natural-language planner (`evuai`), an authenticated processing server, and Node.js and Python client libraries. Its intended scope includes image/video tools, AI models via Hugging Face, vehicle damage detection, PDF extraction, and integrations for Google Ads, Facebook Ads, LinkedIn Ads, and scheduled social posts. Current repository documentation covers only part of that intended scope; current support and planned capabilities are distinguished below.

The system is intended to let a person or a host application request media work in natural language or structured module arguments, execute supported tasks locally or as server jobs, and retrieve generated files and structured results. The planner may choose tools and prepare arguments; execution depends on the interface and action. The server accepts jobs and exposes progress, cancellation, results, and file links.

## 2. Business objective

Help local creators and marketing teams manage marketing-related work through AI agents that orchestrate specialized tools for creative production, content/data processing, advertising, and later social publishing. Developers will be a subsequent audience, using the npm and Python packages to integrate Evuedit agents and tools. Keep tools modular so they can be selected and composed by an agent.

Users obtain an Evuedit token from their profile on qrtechno.com. Developers access the service through the npm and Python packages. The initial success measures are successful response generation, successful asset uploads, and reporting advertising-platform statistics. Detailed commercial and subscription rules remain to be specified.

## 3. Target users and use cases

### Primary users

- **Content creators and small marketing teams:** prepare thumbnails, social images, campaign image sizes, short videos, and background cutouts.
- **Application developers (later priority):** integrate media jobs, planning, workflows, progress, and results through npm or Python packages.
- **Service operators / administrators:** deploy the server, configure provider credentials and optional storage, issue/revoke client tokens, and inspect usage.
- **Advertising operators:** connect their authorized Google, Facebook, or LinkedIn accounts; prepare advertising assets; and access supported advertising data and actions.
- **Social media operators:** prepare content and, in a later phase, schedule/publish posts to Facebook, Instagram, and LinkedIn.
- **Vehicle inspection users:** submit vehicle photos for assistive visible-damage detection and human review.

### Core use cases

1. Install and run a media tool locally from a terminal.
2. Ask `evuai` to select an appropriate module, prepare its arguments, and execute a supported local command; optionally inspect a plan without executing it.
3. Submit a single module job to a hosted server, watch progress, cancel it, and retrieve its answer, structured data, and generated files.
4. Plan and submit a supported sequential image/video workflow.
5. Generate or edit images, or transform supplied text using configured inference capabilities.
6. Generate Google Ads image assets locally, then query Ads accounts or upload generated assets through the Google Ads agent.
7. Use Facebook and LinkedIn marketing tools as those integrations are delivered; use Facebook/Instagram tools for currently documented read-only insights where available.
8. Obtain an Evuedit token through a qrtechno.com profile and use it to access enabled service capabilities; developers later integrate through npm/Python packages.
9. Analyze a vehicle photo for possible visible damage, with a human reviewing the assistive result.
10. Extract content from PDFs and process the extracted text, subject to the available extraction capability.
11. In a later phase, schedule posts to Facebook, Instagram, and LinkedIn.

## 4. Product scope and feature priority

### First release goals (product-owner scope)

The first release is intended to provide tools for image generation, image editing, video generation, vehicle damage detection, PDF extraction, and Google Ads, Facebook Ads, and LinkedIn Ads. Local creators and marketing teams are the priority; developer integrations follow. Existing repository support does not yet match all of these goals: the current docs describe image generation/editing, selected video generation, vehicle damage detection, Google Ads account/metrics/asset upload, and read-only Meta Ads (Facebook/Instagram). They do not document LinkedIn Ads support or end-to-end PDF extraction. Those are delivery gaps to resolve during product planning, not assumed completed features.

Social posting and scheduling for Facebook, Instagram, and LinkedIn are planned after the first release.

### Current documented baseline

The repository already implements or documents the following baseline. This list is a product scope proposal based on the current repository, not a claim that every deployment has every optional dependency enabled.

- Local CLI and modular tool selection for image, video, inference, advertising, and analysis functions.
- Image filters, thumbnail/template generation, background removal, Google Ads image sizing, video presets, and template-based animated shorts.
- `evuai` natural-language routing and argument preparation, including optional plan-only operation, session context, and Hugging Face fallback for unmatched requests. The server's `/v1/agent` is suggestion-only; local CLI execution and server-job execution are distinct flows.
- Authenticated server jobs for available modules, progress events, cancellation, one-time result response, file retrieval, and configured retention.
- Node.js and synchronous Python client libraries for server interaction.
- Validated sequential image/video workflows of two to five steps.
- Configurable Hugging Face inference capabilities for image generation, image-to-image editing, and supplied-text generation/transformation.
- Google Ads v26 account discovery, read-only GAQL querying, asset mutation validation, and explicit upload of generated assets. The combined generate-and-upload and prepare/upload/reject-with-local-session flows are documented.
- Read-only Meta Ads queries and assistive vehicle-damage analysis where their optional runtime/credentials are enabled.
- Admin-issued expiring client tokens, per-client inference job quota, and usage reporting.
- Optional Bunny CDN publication for generated server image outputs.

### Future enhancements / explicitly not in current scope

- Create, configure, or publish complete Google Ads campaigns, ad groups, ads, budgets, or targeting. The first release does not require full campaign publishing; current Google integration only uploads standalone assets.
- Social post scheduling/publishing to Facebook, Instagram, and LinkedIn; planned after the first release.
- Facebook/LinkedIn ad write operations beyond whatever is explicitly implemented and documented; current Meta support is read-only and LinkedIn support is not documented.
- Workflow execution for inference, Google Ads, Meta, damage analysis, branching, parallel steps, folders, or auxiliary uploads.
- Server-side folder/batch submission (documented as unsupported; folder processing is local CLI only for selected modules).
- Multi-replica server operation with shared job, session, token, and quota state; current token/job constraints are described as single-instance/in-memory in relevant areas.
- General workflow authoring UI and organization/team tenancy; repository docs do not define these.
- Provider-independent inference routing beyond configured supported adapters, and guaranteed model fallback behavior.

## 5. Functional requirements

### FR-1: Modular CLI

- The CLI shall expose independently scoped modules with module-specific options and validation.
- The CLI shall provide help/capability discovery and clear errors for unsupported values, missing dependencies, invalid inputs, and output conflicts.
- Tools that generate files shall identify their output location and shall not overwrite existing outputs unless a future explicit policy is approved.

### FR-2: Media processing

- Image tools shall support documented filters, resizing/conversion, templates, background removal, and Google Ads asset dimensions for supported input formats.
- Video tools shall support documented color presets and animated short-video generation with documented source/profile requirements.
- Processing shall preserve source files and produce outputs with documented formats, dimensions, and naming rules.
- Batch folder processing, where available locally, shall be non-recursive, deterministic in file ordering, collision-checked, and report per-file failures.

### FR-3: Natural-language planning and routing

- The planner shall select from enabled agent/module tools and provide structured tool arguments conforming to the tool schema.
- Callers may constrain planner selection to one or more agents/modules.
- Plan-only/suggestion interfaces shall not imply execution. Executable local CLI actions and server job submission shall have an explicit execution path.
- Inference-backed planning shall use configured prompt/tool limits and return actionable errors when input exceeds limits or inference is unavailable.
- Session-enabled planning shall scope conversation/pending local asset state to the selected session and caller.
- A fallback model may answer unmatched requests only when configured; it must not substitute for a missing unrelated tool.

### FR-4: Server jobs and results

- The server shall authenticate `/v1` job and client endpoints with bearer tokens; health probe behavior shall be documented separately.
- The server shall accept a module, validated options, and module-specific uploaded files, then return a job identifier.
- The server shall expose job state and progress events, support cancellation where work has not irreversibly completed, and return readable and raw results plus file metadata/links.
- Result response consumption, expiration, file retention, upload size limits, queue behavior, and restart behavior shall be clearly communicated to clients.
- The server shall isolate job artifacts and planner sessions by client token.

### FR-5: Workflows

- The server shall accept ordered workflows of two to five supported image/video steps, validate module/agent pairings and media compatibility, and pass step output to the next step.
- Invalid steps, arguments, file paths, and unsupported upload combinations shall be rejected before processing.
- Workflow progress and failure shall identify the affected step; a failed step shall stop subsequent steps.

### FR-6: Inference

- The inference agent shall expose only enabled capabilities and shall keep provider credentials, model routing, and provider-specific endpoints server-side.
- Supported capability inputs, output types, file requirements, size/prompt/token/time limits, and capability/provider usage behavior shall be enforced and documented.
- Text extraction/transformation requires text input; raw PDF parsing/OCR is outside the documented text capability.
- Generated image files and text responses shall be returned through the applicable job result mechanism.

### FR-7: Google Ads (`evumarketing`) and creative assets (`evuads`)

- `evuads` shall generate Google Ads image assets from supported source images and versioned size catalogs.
- `evumarketing` shall resolve the authenticated user's Google Ads authorization through the QRTechno-owned OAuth/delegation contract and Google Ads API v26 to list accessible customers and execute read-only GAQL queries. Google Ads access is limited to the required `https://www.googleapis.com/auth/adwords` scope. The current operator-wide environment credential is a legacy implementation detail, not the target multi-user flow.
- Account-dependent Google Ads actions shall use an account accessible through the authenticated user's current Google connection. If more than one account matches or the request is ambiguous, the agent shall ask the user to choose and shall not run the action until the choice is resolved. A remembered choice shall be scoped to the user's named planner session and Google connection, not shared across sessions or users, and access shall be revalidated on every operation.
- Cost values in micros shall be identified and converted for human-readable output where applicable.
- Asset mutation shall support validation before application. Any action that uploads to Google Ads shall be selected only for an explicit upload/submit intent and shall communicate that submission applies the validated operation.
- Generated assets may be prepared in a local session, then explicitly submitted or rejected; rejection may remove only the recorded local generated files and must not delete remote account assets.
- Upload shall be described as standalone asset upload, not campaign creation/publication.

### FR-8: Advertising and social platform integrations

- The product shall add marketing tools for Google Ads, Facebook Ads, and LinkedIn Ads as part of the intended first-release scope, subject to each platform's authorization, API permissions, and capability availability.
- The user shall provide or authorize their own platform credentials through a supported secure connection flow; platform tools shall only be available to an authenticated Evuedit user with an active Evuedit token and valid platform authorization.
- Platform capabilities shall clearly distinguish read/reporting, asset upload, campaign mutation, and social posting/scheduling. A platform integration shall not imply a capability that is not implemented for that platform.
- Facebook, Instagram, and LinkedIn post scheduling/publishing is a later phase, not a first-release requirement.
- Before enabling consequential external writes, define an approval/confirmation policy and audit behavior. The current Google asset upload behavior is the baseline for an explicit user request; future campaign actions may need additional approval controls.

### FR-9: Meta Ads and vehicle damage

- Current Meta Ads functions are read-only and require authorized Meta access. Future Facebook Ads write capabilities must be explicitly defined and documented as they are added.
- Vehicle damage results shall include a human-review requirement and shall not be represented as repair estimates or definitive inspection outcomes.
- Optional modules shall be advertised only when their required runtime/model/credentials are available.

### FR-10: Client libraries and administration

- Node.js and Python clients shall support documented server operations, authentication, job lifecycle, workflows/planning as implemented, and result downloads.
- Admin-only operations shall create, list, revoke, and update client tokens and inspect applicable usage.
- Raw client tokens shall only be returned at creation and stored securely; privileged server credentials shall remain server-side.
- Users shall be able to obtain/manage their Evuedit access token from their qrtechno.com profile; the exact profile and token lifecycle contract is to be defined.

### FR-11: Optional image publishing

- When configured, the server may upload generated image outputs to Bunny Storage and return CDN links.
- Bunny credentials shall be supplied through protected runtime configuration and shall not be logged or embedded in source/control files.
- Other files shall use authenticated server links unless explicitly supported otherwise.

## 6. Non-functional requirements

- **Security:** TLS at public trust boundaries; bearer credentials and third-party OAuth/API tokens kept in secrets; admin credentials never exposed to browser/end-user code; validate and constrain uploads, options, paths, and schemas; redact secrets from logs and errors.
- **Privacy and isolation:** jobs and planning sessions scoped to client identity; document what source files, prompts, generated outputs, and third-party API data are retained and for how long. User-provided platform authorization must be scoped and protected per user.
- **Reliability:** provider/network failures, cancellation, malformed model output, timeouts, and partial workflow failure should produce understandable failure states without falsely reporting success. Retries must avoid duplicate irreversible mutations.
- **Performance and capacity:** bounded job queue and upload/inference limits; response-time and throughput objectives remain to be set.
- **Usability:** copyable CLI/API examples, discoverable capabilities, readable errors and results, progress feedback, and clear distinction between planning, execution, validation, and external publication.
- **Portability:** documented support is macOS/Linux; local media dependencies and optional Python runtimes/models must be discoverable and diagnosable.
- **Maintainability/extensibility:** each tool owns its options and implementation; schemas, module guides, catalogs, and tests should remain aligned as modules evolve.
- **Compatibility:** public CLI flags, API contracts, client package behavior, API versions, and model/provider registry changes need versioning/compatibility policy; no formal policy is defined in the reviewed docs.
- **Observability:** job state/progress and provider usage should be visible to operators; do not log credentials. Usage/cost reporting is incomplete for some inference provider calls.
- **Regional/privacy requirements:** India and Germany are target regions. Applicable privacy, consent, data residency, and regulatory requirements need to be identified before deployment in those regions.
- **Accessibility/localization:** no requirements documented; clarify whether terminal-only interaction is sufficient for initial releases.

## 7. Feature dependencies

| Capability | Depends on |
| --- | --- |
| Local image/video modules | `evuedit` CLI; module-specific tools (FFmpeg/ffprobe, ImageMagick); input/output filesystem access |
| Background removal | Python/rembg runtime, BiRefNet model/cache, supported Python version |
| `evuai` planning and text formatting | enabled `generate_text` capability, Hugging Face token/provider access; tool schemas and prompt limits |
| Hugging Face image generation/editing | enabled inference capability, HF credentials, configured provider/model access; source upload for image-to-image |
| Server processing | server deployment, server auth token, persistent data directory, installed module dependencies |
| Client integration | reachable server URL, client token, matching client package/API behavior |
| Workflow submission | server job support plus supported image/video module schemas and media-compatible step ordering |
| Google account/metrics/asset actions | Active Evuedit token mapped to a QRTechno user, QRTechno-owned Google Ads authorization/delegation, Ads scope/permissions, API v26 access, optional MCC ID; image upload also depends on `evuads` and source files |
| Meta queries | valid user-authorized Meta access token and required permissions; access also requires a valid Evuedit token |
| LinkedIn Ads | LinkedIn integration implementation, user authorization, and required API permissions; this is a documented product goal but not current documented repository capability |
| PDF extraction | PDF extraction/OCR capability and supported PDF input; repository docs currently describe text processing of already-extracted text rather than raw PDF parsing |
| Social post scheduling | platform publishing APIs/permissions, scheduling state and execution capability; planned after first release |
| Vehicle damage reports | installed runtime, model weights, supported Python and image input |
| Bunny CDN links | zone, storage password, regional endpoint, and connected CDN base URL configured on server |
| Client token administration | trusted backend that protects server admin credential and verifies its own user/payment policy |

## 8. Edge cases and risks

- Planner/tool schemas or source text exceed provider prompt limits; model responses may be truncated or malformed, including invalid JSON or missing/incorrect fields.
- External inference providers may time out, be unavailable, change model access, impose rate limits, or return content in an unexpected format; provider cost may not be reliably reported.
- OAuth token expiry, user revocation, missing Google permissions, incorrect manager account ID, unsupported GAQL fields, customer ID formatting, and partial Google API errors.
- A retry of a mutation may create duplicate assets unless operation identity/idempotency is defined. Validation success does not guarantee later application success if account state changes.
- A user may confuse asset upload with campaign publication. The current product does not publish campaigns.
- A pending local asset session may be absent, stale, reused incorrectly, or point to files that were moved/deleted. Rejection should only remove its own generated files.
- Generated image dimensions, file size, format, or source fit can fail platform/catalog constraints; safe-area guidance is not automatically enforced.
- Large uploads, model files, temporary workspaces, retained job files, and Bunny copies can consume storage; retention and external CDN lifecycle are distinct.
- Server restart loses in-memory job state/results and planner session behavior as documented; current token storage is local to one instance and is not sufficient for multi-replica operation.
- One-at-a-time bounded processing can create queue delays; no published service-level target is defined.
- A workflow can fail after earlier steps completed; intermediate outputs are temporary and external calls are not transactional.
- Vehicle damage models can miss/overstate damage and have model/dataset licensing implications; require independent human review.
- User-provided Google/Facebook/LinkedIn authorization can be expired, revoked, over-scoped, or mishandled; connect and revoke flows and secure token storage are required.
- Platform API access can be restricted by app review, account permissions, regional availability, quotas, or changing terms; availability must be checked per integration.
- India and Germany introduce privacy and data-handling obligations that are not yet mapped to specific requirements.
- Local execution of a planned command can expose paths or produce unintended work if planner arguments are not validated; plan-only and execution semantics must remain explicit.
- Provider/model licensing, generated media rights, third-party API terms, and user data retention obligations need operational review before commercial deployment.

## 9. Assumptions

1. The requested product is the complete Evuedit repository product: an AI agent orchestrator platform for marketing activities, not only the `evumarketing` Google Ads module.
2. Current README and docs are the baseline source of truth for existing behavior; undocumented implementation details are not treated as committed requirements.
3. Initial users are local creators and marketing teams; developers using the plugins/packages are a later priority. An operator remains responsible for deployment and service secrets.
4. First release goals include image generation/editing, video generation, damage detection, PDF extraction, and Google/Facebook/LinkedIn Ads tools. Scheduled social posts are planned after first release. Current repository documentation does not yet establish that all first-release goals are implemented.
5. Local CLI use and hosted server use are both in scope, but have distinct execution, storage, and security behavior.
6. External integrations are available only to users with an Evuedit token and are further gated by their own valid third-party authorization and permissions.
7. qrtechno.com owns Google OAuth consent, refresh-token custody, and revocation. It also issues Evuedit access tokens; the Evuedit server must map each validated token to the stable qrtechno user identity. Google credentials are not passed through the Node/Python SDK. The exact trusted server-to-server identity and short-lived Google access-token broker contract remains to be designed.
8. Consequential external actions will have an approval policy; the user agrees this should be planned, but the exact approval flow and any spend caps remain undecided. An explicit upload request is the documented approval signal for current Google Ads asset uploads.
9. Primary deployment for now is local CLI and a single self-hosted server. Managed multi-tenant/high-availability hosting is not a current assumption.

## 10. Open questions for product owner

1. What are the precise service targets for availability, queue latency, job duration, throughput, and recovery after restart? You indicated these targets are not known yet.
2. What data retention and deletion guarantees apply to uploads, prompts, job outputs, planner sessions, logs, and CDN copies? You confirmed asset clearing is provided; define which asset types/surfaces this covers and whether deletion must propagate to Bunny or platform copies.
3. What exact approval policy should govern external writes (asset upload, ad changes, future social posts): explicit natural-language intent, UI confirmation, or both? Are spend/budget caps required before any future campaign mutation?
4. What exact server-to-server contract will qrtechno.com provide for Evuedit token validation/user identity and short-lived Google Ads access-token delegation (endpoint, service authentication, claims, error behavior, and availability)?
5. Which specific Google, Facebook, and LinkedIn Ads actions are required in first release beyond currently documented account discovery, reporting, and Google asset upload?
6. What PDF extraction behavior is expected (text extraction, OCR for scanned pages, structured field extraction, page-level evidence, file limits, and supported languages)?
7. Which privacy, consent, data residency, and audit requirements apply in India and Germany?
8. What supported client/runtime versions and API/CLI compatibility policy should be promised?
9. Are local CLI and single-server self-hosted the only first-release deployment modes? (Current assumption: yes.)
10. What defines success thresholds for the stated measures: successful response generation, asset upload success, and advertising-statistics reporting?

## 11. Approval checkpoint

The product owner has confirmed the overall product scope, priority audiences, first-release feature areas, token access premise, regional targets, initial deployment model, and success-measure categories. Please review this revised requirements draft and answer or defer the remaining questions above. Architecture design should begin only after you approve the requirements.
