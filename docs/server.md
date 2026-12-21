# Go processing server and Node.js client

`evuedit serve` exposes the built-in modules as authenticated HTTP jobs and sends job events over WebSockets. The server runs modules in-process; it does not start the `evuedit` CLI as a child process.

## Start the server

Set a bearer token and start the server on localhost:

```sh
export EVUEDIT_SERVER_TOKEN="replace-with-a-long-random-token"
evuedit serve --listen 127.0.0.1:8080 --data-dir ./evuedit-server-data
```

The server requires a non-empty token. `EVUEDIT_SERVER_TOKEN` is the privileged server/admin credential: keep it on trusted backend systems and never put it in browser code or distribute it to end users. It can create, list, and revoke client tokens. Use `--listen 0.0.0.0:8080` only behind a trusted network boundary with TLS and authentication. The default upload limit is 1 GiB; configure it with `--max-upload-bytes`.

## API

All `/v1` routes require `Authorization: Bearer <token>`. Normal API routes accept the admin credential or an active client token. `/v1/admin/tokens` routes require the admin credential. `/healthz` is an unauthenticated, low-cost endpoint for container and Kubernetes probes.

| Method | Route | Purpose |
| --- | --- | --- |
| GET | `/healthz` | Liveness/readiness response |
| GET | `/v1/health` | FFmpeg, ffprobe, ImageMagick, and rembg runtime availability |
| GET | `/v1/capabilities` | Modules and strict tool schemas |
| GET | `/v1/stats` | In-memory usage stats for the server admin token (admin only) |
| GET | `/v1/admin/tokens/{id}/stats` | In-memory usage stats for a client token (admin only) |
| POST | `/v1/admin/tokens` | Create a client token with a required expiry (admin only; raw token returned once) |
| GET | `/v1/admin/tokens` | List client token metadata (admin only) |
| DELETE | `/v1/admin/tokens/{id}` | Revoke a client token immediately (admin only) |
| PATCH | `/v1/admin/tokens/{id}` | Set that token's inference jobs per UTC day (admin only) |
| POST | `/v1/jobs` | Submit a single-module job or an ordered image/video workflow; returns `202` and a job ID |
| GET | `/v1/jobs/{id}` | Read job state and result filenames |
| GET | `/v1/jobs/{id}/events?after={eventId}` | WebSocket job and log events; `after` resumes from an event ID |
| GET | `/v1/jobs/{id}/response` | Retrieve the job's one-time JSON response (one minute; consumes it) |
| GET | `/v1/jobs/{id}/result` | Alias for the one-time JSON response |
| GET | `/v1/jobs/{id}/files/{filename}` | Download one generated file |
| DELETE | `/v1/jobs/{id}` | Cancel queued or running work |
| GET | `/v1/agent` | WebSocket planner request; optional `session` value keeps a short server-side `evuai` conversation |

The multipart job request has a `module` field, an `options` JSON object, and uploaded file fields. The primary input must use the `file` field for modules that require an asset. The `evuinference` text-to-image and text generation capabilities take no input file; its `image_to_image` capability requires the source image in the `file` field. Additional accepted upload fields depend on the module (`compare_file`, `logo`, `foreground`, `headlines_file`, or `profile_lut`). File paths in `options` are rejected; the server uses private job workspaces and generated output names. Folder batch submission is not included yet. The `evudamage` module (the `damage` agent) takes one vehicle photo in the `file` field and returns a JSON report plus an annotated image; it is advertised only when the server has the damage runtime installed. See the [evudamage guide](modules/evudamage.md). The read-only `evumeta` module (the `meta` agent) takes no upload and is advertised only when `META_ACCESS_TOKEN` is set on the server; its result is a job-scoped `.json` file returned inline. See the [evumeta guide](modules/evumeta.md). The read-only `evulinkedin` module (the `linkedin` agent) works the same way and is advertised only when `LINKEDIN_ACCESS_TOKEN` is set on the server. The read-only `evutiktok` module (the `tiktok` agent) works the same way and is advertised only when `TIKTOK_ACCESS_TOKEN` is set on the server. The read-only `evumsads` module (the `msads` agent) is advertised only when both `MSADS_ACCESS_TOKEN` and `MSADS_DEVELOPER_TOKEN` are set. See the [evulinkedin guide](modules/evulinkedin.md).

For sequential image/video transformations, submit `module=workflow`, one uploaded `file`, and `options={"steps":[...]}`. A workflow contains two to five steps across the image and video agents; each step consumes the original upload or the previous step's output and declares its agent. See the [multi-agent workflow guide](modules/workflows.md) for planner and Node client examples, validation rules, and current limitations.

`GET /v1/stats` requires the server admin token configured with `EVUEDIT_SERVER_TOKEN`; issued client tokens receive `403`. It returns stats recorded for the admin token itself. The admin can inspect an issued client's stats with `/v1/admin/tokens/{id}/stats`. Stats reset when the server restarts and are not written to disk. The response includes logical agent queries, OpenAI queries and API requests, input/output token counts reported by each API, Hugging Face fallback queries, and Hugging Face image inference and text generation request counts. Hugging Face input/output token totals include reported counts from text generation and the conversational fallback; image inference does not report text token usage. Counts cover planner requests made through this server's `/v1/agent` WebSocket and inference jobs submitted to it; standalone CLI calls are not included.

Each successful OpenAI Responses API call also writes one server log line with the OpenAI request ID, model, and reported input/output token counts. Failed or timed-out calls do not include token counts because OpenAI did not return usage data.

```sh
curl http://127.0.0.1:8080/v1/stats \
  -H "Authorization: Bearer $EVUEDIT_CLIENT_TOKEN"
```

Set `HF_TOKEN` in the server environment to enable the inference agent's Hugging Face capability. The admin token is unlimited. Client tokens default to 100 inference jobs per UTC day; configure the server default with `--inference-daily-limit` (minimum 100), or set an individual client's allowance when creating its token or later with the admin token. The per-token range is 100–1,000,000. Daily usage is charged when an `evuinference` job is submitted, not when `plan()` generates a suggestion. Usage records are persisted beneath the data directory. See the [inference module guide](modules/evuinference.md) for capability/model/provider configuration, task limits, and logging.

Create a client token with either `expiresIn` (seconds, from 60 seconds to 10 years) or `expiresAt` (an RFC3339 timestamp), but not both. The token is returned only in the creation response; the server persists its SHA-256 hash under `<data-dir>/.evuedit/tokens.json` with owner-only permissions. Expired and revoked tokens are rejected on HTTP and WebSocket requests. Jobs and planner sessions are isolated by client token. This initial token store is local to a single server instance; multi-replica deployments need shared token storage before scaling beyond one replica.

The admin panel should verify the user's account and payment on its backend before calling token-management methods. Do not send `EVUEDIT_SERVER_TOKEN` to the browser. Client tokens are bearer credentials; show the issued value once and let the user store it securely.

Example using the Node.js client from a trusted backend:

```js
import { EvueditClient } from '@evaevilp/evuedit-client';

const admin = new EvueditClient({
  baseURL: process.env.EVUEDIT_SERVER_URL,
  adminToken: process.env.EVUEDIT_SERVER_TOKEN
});

const issued = await admin.createToken({
  name: 'customer-123',
  expiresAt: new Date(subscriptionEndsAt).toISOString(),
  inferenceDailyLimit: 250
});
// Show issued.token to the authenticated user once; do not log it.

const userClient = new EvueditClient({
  baseURL: process.env.EVUEDIT_SERVER_URL,
  token: issued.token
});
console.log(await userClient.capabilities());
```

Use `admin.listTokens()` to display token metadata and `admin.revokeToken(id)` to end access before its expiry.
Use `admin.setTokenInferenceLimit(id, 500)` to change a client's daily inference allowance later. A client token cannot change its own allowance, and plan requests do not consume inference quota.

Example request:

```sh
curl -X POST http://127.0.0.1:8080/v1/jobs \
  -H "Authorization: Bearer $EVUEDIT_SERVER_TOKEN" \
  -F module=evuthumb \
  -F 'options={"template":"street-food","platform":"youtube","headline":"FRESH FROM THE GRILL"}' \
  -F file=@./dish.jpg
```

The job queue is bounded and processes one job at a time. Job state is in memory and resets when the server restarts. Uploaded inputs and local results are retained under the configured data directory for 24 hours, then removed. Bunny copies are retained in the Storage Zone until you remove them or configure a Bunny lifecycle policy.

### Publish generated images to Bunny CDN

The server can optionally upload generated image outputs to a Bunny Storage Zone after processing. Set all four required environment variables to enable it. A job response links uploaded images directly to their Bunny CDN URLs; other generated files use authenticated server download URLs. Without Bunny settings, all output links use the server host.

```sh
export EVUEDIT_BUNNY_STORAGE_ZONE="your-storage-zone"
export EVUEDIT_BUNNY_STORAGE_PASSWORD="your-storage-zone-password"
export EVUEDIT_BUNNY_STORAGE_ENDPOINT="https://storage.bunnycdn.com"
export EVUEDIT_BUNNY_CDN_BASE_URL="https://your-pull-zone.b-cdn.net"
export EVUEDIT_BUNNY_STORAGE_PATH="evuedit" # optional; defaults to evuedit
```

The storage endpoint must match the zone's primary region. The Storage Zone password is sent as Bunny's `AccessKey` header and should be provided through a Docker/Kubernetes Secret. The CDN base URL should point to a Pull Zone connected to that Storage Zone. Files are stored under `<storage-path>/<job-id>/<filename>` to avoid collisions. Only generated image files are published; non-image outputs remain on the server and use authenticated file URLs. Bunny's Storage API uses a binary `PUT` with the zone password, and Pull Zones use a `b-cdn.net` hostname by default. [Bunny Storage HTTP API](https://docs.bunny.net/storage/http), [Bunny platform domains](https://github.com/BunnyWay/documentation/blob/main/domains.mdx).

To test the Bunny credentials and regional endpoint with one local file before running a server job, export the same four Bunny variables and run:

```sh
./examples/bunny-upload-test.sh ./path/to/image.png
```

The script uploads to a unique `manual-test` object path, prints the HTTP status and (when configured) its CDN URL, and shows Bunny's response body if the upload fails. It does not print the storage password.

The JSON response contains `jobId`, a human-readable `answer`, `rawData` (parsed JSON for JSON text outputs or raw text otherwise), `files` (filename, media type, size, and URL), and `expiresAt`. Image and video jobs return file metadata and readable links. Text inference jobs include their generated text inline; when it is JSON, `rawData` contains the parsed object and `answer` uses its `answer` value or a readable rendering of its `data` field. The response is kept in memory for one minute after job completion and is removed after its first successful retrieval. A later request receives `410 response_expired`. File links remain available for the normal job retention period.

For Docker, pass the variables with `-e EVUEDIT_BUNNY_STORAGE_ZONE -e EVUEDIT_BUNNY_STORAGE_PASSWORD -e EVUEDIT_BUNNY_STORAGE_ENDPOINT -e EVUEDIT_BUNNY_CDN_BASE_URL` (and optionally `-e EVUEDIT_BUNNY_STORAGE_PATH`). For Kubernetes, expose the zone password from a Secret and the endpoint/base URL from configuration in the pod environment. Do not put the storage password in the image or source control.

The Kubernetes manifest has optional references for these Bunny variables, so Bunny publishing stays disabled until configured. Create the referenced resources, then restart the Deployment:

```sh
kubectl create secret generic evuedit-bunny \
  --from-literal=storage-zone="$EVUEDIT_BUNNY_STORAGE_ZONE" \
  --from-literal=storage-password="$EVUEDIT_BUNNY_STORAGE_PASSWORD"
kubectl create configmap evuedit-bunny \
  --from-literal=storage-endpoint="$EVUEDIT_BUNNY_STORAGE_ENDPOINT" \
  --from-literal=cdn-base-url="$EVUEDIT_BUNNY_CDN_BASE_URL" \
  --from-literal=storage-path="${EVUEDIT_BUNNY_STORAGE_PATH:-evuedit}"
kubectl rollout restart deployment/evuedit-server
```

The WebSocket agent endpoint accepts one JSON message per connection. Planner requests use `{ "type": "plan", "requestId": "...", "query": "...", "session": "optional-name", "agents": ["image", "inference"] }`. An admin-authenticated request may also include `userToken` to attribute planner query and provider-token usage to that active client token; this field is rejected for client-token connections, is validated by the server, and is never sent to OpenAI. Use it only from a trusted backend over HTTPS/WSS. Delegated sessions are scoped to the target client token. The `agents` field is optional; without it OpenAI chooses from image, video, and inference. The enabled inference capability descriptions, inputs, settings, limits, and license notes are included in planner context; provider/model IDs and credentials stay server-side. It replies with `plan.result`, selected `agents`, suggested output, plus structured `steps` for supported image/video workflows, or `plan.error`. Planning requires `OPENAI_API_KEY` in the server environment. Session history is persisted under `<data-dir>/.evuedit/sessions/`; names are caller supplied and sessions are serialized by the server to prevent concurrent updates from overwriting one another.

For caller-owned tools, send `{ "type": "suggest", "requestId": "...", "query": "...", "agentDescription": "...", "tools": [...] }` to the same authenticated WebSocket. `tools` uses OpenAI function-tool definitions with `strict: true`. The server strictly accepts only these five request fields, validates the schemas, and sends only the supplied description, query, and tool definitions (plus fixed routing instructions) to OpenAI. It responds with `suggest.result` containing `suggestions: [{ "name": "function_name", "arguments": {} }]` and optional explanatory `output`, or `suggest.error`. This path is stateless, uses OpenAI only, never executes the suggested functions, and never adds Evuedit modules or agent context. The caller must validate and execute returned suggestions. `OPENAI_API_KEY` is required; the model comes from the server's `OPENAI_MODEL` setting or its default.

The `evuai` CLI also accepts `--suggest-tools <path>` and `--agent-description <text>` with a query to return the same suggestion data as JSON. For example: `evuai --suggest-tools ./tools.json --agent-description "Prepares social posts" --query "Create a post for our coffee launch"`. This mode rejects session and built-in agent/module selection flags.

## Docker

Build and run the image:

```sh
docker build -t evuedit-server:0.1.0 .
docker volume create evuedit-data
docker run --rm \
  -e EVUEDIT_SERVER_TOKEN="$EVUEDIT_SERVER_TOKEN" \
  -p 127.0.0.1:8080:8080 \
  -v evuedit-data:/data \
  -v /opt/evuedit/rembg-models:/data/.local/share/evuedit/rembg-models:ro \
  evuedit-server:0.1.0
```

The image includes FFmpeg, ImageMagick, and the Python/rembg runtime, but does not bundle the roughly 1 GB BiRefNet model. Download the model once on the Docker host, then bind-mount its cache read-only into the container. The example assumes a host cache at `/opt/evuedit/rembg-models`; the container uses `/data/.local/share/evuedit/rembg-models`. Ensure the model files are readable by the container's UID 10001. The image runs as a non-root user and stores job files under `/data`.

Download the host cache once with `REMBG_HOME=/opt/evuedit/rembg-models /opt/evuedit/rembg-venv/bin/rembg d birefnet-general`. The server image build installs the runtime with `--runtime-only`, so rebuilding the image does not download the model again. Keep the host cache in place when replacing the container.

## Kubernetes

Create a token Secret and build or publish the image referenced in `deploy/kubernetes.yaml`:

```sh
kubectl create secret generic evuedit-server-auth \
  --from-literal=token="$(openssl rand -hex 32)"
docker build -t evuedit-server:0.1.0 .
```

Make the image available to the cluster, then apply the manifest:

```sh
kubectl apply -f deploy/kubernetes.yaml
```

The manifest starts one replica with a PVC, readiness/liveness probes, resource bounds, a non-root security context, and an internal `ClusterIP` Service. The model cache path is under `/data`, so it persists on that PVC across pod restarts. Add your cluster’s Gateway or ingress configuration separately when outside-cluster clients need access, and terminate TLS at that boundary. The Node.js client can use `http://evuedit-server:8080` from a pod in the same namespace.

## Node.js package

The package source is in [`packages/node-client`](../packages/node-client/README.md). It supports Node.js 20+, streaming file uploads, Promise and callback forms, polling, cancellation, result downloads, and reconnecting WebSocket event streams.

## Python package

The synchronous Python client is in [`packages/python-client`](../packages/python-client/README.md). Install it from a repository checkout with `python -m pip install -e ./packages/python-client`. It provides matching job, workflow, planner, suggestion, stats, token management, and reconnecting WebSocket event-stream methods.

```python
import os
from evuedit_client import EvueditClient

with EvueditClient(
    os.environ["EVUEDIT_SERVER_URL"],
    token=os.environ["EVUEDIT_CLIENT_TOKEN"],
) as client:
    plan = client.plan("Create an Instagram thumbnail for my coffee brand")
    print(plan["output"])
```

```js
import { EvueditClient } from '@evaevilp/evuedit-client';

const client = new EvueditClient({
  baseURL: 'http://evuedit-server:8080',
  token: process.env.EVUEDIT_CLIENT_TOKEN
});
```
