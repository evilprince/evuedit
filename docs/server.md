# Go processing server and Node.js client

`evuedit serve` exposes the built-in modules as authenticated HTTP jobs and sends job events over WebSockets. The server runs modules in-process; it does not start the `evuedit` CLI as a child process.

## Start the server

Set a bearer token and start the server on localhost:

```sh
export EVUEDIT_SERVER_TOKEN="replace-with-a-long-random-token"
evuedit serve --listen 127.0.0.1:8080 --data-dir ./evuedit-server-data
```

The server requires a non-empty token. Use `--listen 0.0.0.0:8080` only behind a trusted network boundary with TLS and authentication. The default upload limit is 1 GiB; configure it with `--max-upload-bytes`.

## API

All `/v1` routes require `Authorization: Bearer <token>`. `/healthz` is an unauthenticated, low-cost endpoint for container and Kubernetes probes.

| Method | Route | Purpose |
| --- | --- | --- |
| GET | `/healthz` | Liveness/readiness response |
| GET | `/v1/health` | FFmpeg, ffprobe, ImageMagick, and rembg runtime availability |
| GET | `/v1/capabilities` | Modules and strict tool schemas |
| POST | `/v1/jobs` | Submit multipart media and JSON options; returns `202` and a job ID |
| GET | `/v1/jobs/{id}` | Read job state and result filenames |
| GET | `/v1/jobs/{id}/events?after={eventId}` | WebSocket job and log events; `after` resumes from an event ID |
| GET | `/v1/jobs/{id}/result` | Download generated files as a ZIP |
| DELETE | `/v1/jobs/{id}` | Cancel queued or running work |
| GET | `/v1/agent` | WebSocket planner request; optional `session` value keeps a short server-side `evuai` conversation |

The multipart job request has a `module` field, an `options` JSON object, and uploaded file fields. The primary input must use the `file` field. Additional accepted upload fields depend on the module (`compare_file`, `logo`, `foreground`, `headlines_file`, or `profile_lut`). File paths in `options` are rejected; the server uses private job workspaces and generated output names. The initial server accepts one primary input per job; folder batch submission is not included yet.

Example request:

```sh
curl -X POST http://127.0.0.1:8080/v1/jobs \
  -H "Authorization: Bearer $EVUEDIT_SERVER_TOKEN" \
  -F module=evuthumb \
  -F 'options={"template":"street-food","platform":"youtube","headline":"FRESH FROM THE GRILL"}' \
  -F file=@./dish.jpg
```

The job queue is bounded and processes one job at a time. Job state is in memory and resets when the server restarts. Uploaded inputs and results are retained under the configured data directory for 24 hours, then removed.

The WebSocket agent endpoint accepts one JSON message per connection: `{ "type": "plan", "requestId": "...", "query": "...", "session": "optional-name" }`. It replies with `plan.result` and the suggested command text, or `plan.error`. Planning requires `OPENAI_API_KEY` in the server environment. Session history is persisted under `<data-dir>/.evuedit/sessions/`; names are caller supplied and sessions are serialized by the server to prevent concurrent updates from overwriting one another.

## Docker

Build and run the image:

```sh
docker build -t evuedit-server:0.1.0 .
docker volume create evuedit-data
docker run --rm \
  -e EVUEDIT_SERVER_TOKEN="$EVUEDIT_SERVER_TOKEN" \
  -p 127.0.0.1:8080:8080 \
  -v evuedit-data:/data \
  evuedit-server:0.1.0
```

The image includes FFmpeg, ImageMagick, Python/rembg, and the BiRefNet general model used by `evubgrm`. The roughly 1 GB model is downloaded during image build, so the image is substantially larger and builds require access to PyPI and the model host. It runs as a non-root user and stores job files under `/data`.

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

The manifest starts one replica with a PVC, readiness/liveness probes, resource bounds, a non-root security context, and an internal `ClusterIP` Service. Add your cluster’s Gateway or ingress configuration separately when outside-cluster clients need access, and terminate TLS at that boundary. The Node.js client can use `http://evuedit-server:8080` from a pod in the same namespace.

## Node.js package

The package source is in [`packages/node-client`](../packages/node-client/README.md). It supports Node.js 20+, streaming file uploads, Promise and callback forms, polling, cancellation, result downloads, and reconnecting WebSocket event streams.

```js
import { EvueditClient } from '@evaevilp/evuedit-client';

const client = new EvueditClient({
  baseURL: 'http://evuedit-server:8080',
  token: process.env.EVUEDIT_SERVER_TOKEN
});
```
