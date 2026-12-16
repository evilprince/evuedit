# @evaevilp/evuedit-client

Node.js client for the evuedit processing server. It submits media over HTTP, tracks jobs over WebSockets, supports polling and cancellation, retrieves one-time JSON job responses, and downloads individual result files.

Requires Node.js 20 or newer.

Run the WebSocket client tests from this package directory with `npm test` after installing dependencies.

## Install

```sh
npm install @evaevilp/evuedit-client
```

Start the server first. See the [server and deployment guide](../../docs/server.md) for local, Docker, and Kubernetes setup. The examples below assume it is listening at `http://127.0.0.1:8080` and that `EVUEDIT_CLIENT_TOKEN` contains a client token issued by your admin backend.

## Connect and inspect capabilities

```js
import { EvueditClient } from '@evaevilp/evuedit-client';

const client = new EvueditClient({
  baseURL: process.env.EVUEDIT_SERVER_URL ?? 'http://127.0.0.1:8080',
  token: process.env.EVUEDIT_CLIENT_TOKEN
});

console.log(await client.health());

const { modules } = await client.capabilities();
for (const module of modules) {
  console.log(`${module.name}: ${module.description}`);
  for (const tool of module.tools) console.log(`  ${tool.name}: ${tool.description}`);
}
```

The token is sent as a Bearer token in HTTP requests and WebSocket handshakes. Keep it in an environment variable or a secret manager. `health()` reports server and media-tool availability; `capabilities()` returns the modules and tool schemas accepted by the server.

## Issue client tokens from an admin backend

The server's `EVUEDIT_SERVER_TOKEN` is the privileged admin credential. Keep it in your backend, never browser code. After your backend verifies a user's account and payment, it can create a client token that expires with the subscription:

```js
const admin = new EvueditClient({
  baseURL: process.env.EVUEDIT_SERVER_URL,
  adminToken: process.env.EVUEDIT_SERVER_TOKEN
});

const issued = await admin.createToken({
  name: `customer-${customerId}`,
  expiresAt: new Date(subscriptionEndsAt).toISOString(),
  inferenceDailyLimit: 250
});

// Return issued.token to the authenticated user once. Never log it.
```

The server stores only a hash of each token. `expiresAt` is an RFC3339 timestamp; alternatively, use `expiresIn` in seconds (60 seconds through 10 years). The server rejects expired tokens automatically. Client tokens default to 100 inference jobs per UTC day; pass `inferenceDailyLimit` to set 100–1,000,000 jobs, or update it later with `admin.setTokenInferenceLimit(issued.id, 500)`. The admin token itself has no inference job limit. Use `admin.listTokens()` to list token metadata and `admin.revokeToken(issued.id)` to revoke access early. Client tokens are scoped to their own jobs and planner sessions. The admin credential is required for all token-management methods.

Read server usage stats or inspect an issued client's usage with the admin client. These endpoints require `EVUEDIT_SERVER_TOKEN`; regular client tokens cannot access stats. Values are held in server memory and reset when the server restarts.

```js
console.log(await admin.stats());
console.log(await admin.tokenStats(issued.id));
```

The user can then use the issued token with the normal client API:

```js
const client = new EvueditClient({
  baseURL: process.env.EVUEDIT_SERVER_URL,
  token: issued.token
});

console.log(await client.health());
```

## Plan with a conversation session

`plan()` uses the authenticated WebSocket endpoint and can pass a caller-chosen session name to the server-side `evuai` planner. Set `OPENAI_API_KEY` in the server environment. The default planner wait timeout is five minutes; override it with `timeout` in milliseconds when the request needs a different limit. Reuse the same session name for follow-up requests; use a different name to start a separate conversation. Agent selection is optional: without `agent` or `agents`, OpenAI chooses the appropriate agents and modules. Supported agents are `image`, `video`, the separate `inference` agent, the separate `meta` agent, which answers read-only questions about Facebook and Instagram ad accounts, campaigns and insights, the separate `linkedin` agent, which answers read-only questions about LinkedIn ad accounts, campaigns and analytics, and the separate `damage` agent, which inspects one vehicle photo per job and returns a JSON report plus a numbered, colour-coded annotated image. Inference capability descriptions are included in the planner request, so OpenAI can select `image` plus `inference` when generation and image processing are both needed. The result's `agents` field reports the selected agents.

```js
const first = await client.plan({
  session: 'campaign-42',
  agent: 'image',
  query: 'make a warm YouTube thumbnail from ./dish.jpg with headline FRESH OFF THE GRILL'
});
console.log(first.output);

const followUp = await client.plan({
  session: 'campaign-42',
  query: 'make that one square and reduce the saturation'
});
console.log(followUp.output);
```

Your backend can also make a planner request on behalf of a client by using its admin-configured client and passing that client's active token as `userToken`:

```js
const plan = await admin.plan({
  query: 'Create an image for my coffee launch',
  userToken: issued.token,
  session: 'campaign-42'
});
```

The server accepts `userToken` only when the WebSocket is authenticated with `adminToken`. It validates that the token is active, attributes planner query and provider-token usage to that client's token ID, and scopes the session to that client. The token is not forwarded to OpenAI. Send this only from your trusted backend over HTTPS/WSS. This attributes planner usage; `plan()` itself does not submit an inference job or consume its daily job allowance.

The session history is stored by the server under its data directory with owner-only file permissions. The Node client does not create or infer a session name. Without `session`, each planning request is stateless. This endpoint returns a suggested command; it does not execute it.

Pass `agents: ['image', 'inference']` or `agents: 'image,inference'` to constrain planning to both agents. If planning returns an image/video workflow, `plan.steps` contains each step's agent, module, input reference, and arguments. Pass those steps and the original input asset to `submitWorkflow()` to queue them as one server job. Inference tools may also be returned as complementary suggestions; those are not yet executable as workflow steps. See the [multi-agent workflow guide](../../docs/modules/workflows.md) for the full schema and supported modules.

## Suggest caller-defined tools

Use `suggestTools()` when another server owns the tools and execution. It sends only the query, your agent description, and the function schemas you pass to the authenticated `/v1/agent` WebSocket. OpenAI selects zero or more tools and returns their names and arguments as data. Evuedit does not execute those calls, add built-in module tools, use session history, or fall back to Hugging Face. Your server remains responsible for validation and execution.

```js
const suggestion = await client.suggestTools({
  query: 'Create a square promotional image for our new coffee blend',
  agentDescription: 'Prepares and publishes branded social media content.',
  tools: [{
    type: 'function',
    name: 'prepare_instagram_post',
    description: 'Prepare an image post for Instagram.',
    parameters: {
      type: 'object',
      properties: {
        prompt: { type: 'string', description: 'Image generation prompt' },
        aspect_ratio: { type: 'string', enum: ['1:1', '4:5'], description: 'Image aspect ratio' }
      },
      required: ['prompt', 'aspect_ratio'],
      additionalProperties: false
    },
    strict: true
  }]
});

console.log(suggestion.suggestions);
// [{ name: 'prepare_instagram_post', arguments: { prompt: '...', aspect_ratio: '1:1' } }]
```

The server requires `OPENAI_API_KEY`; it uses `OPENAI_MODEL` or the server default. Keep credentials on the server. Suggestion requests are stateless and accept only `type`, `requestId`, `query`, `agentDescription`, and `tools`.

## Submit a job

Pass the module name, an `options` object, and uploaded files. For example, submit an image to `evuthumb`:

```js
const job = await client.submitJob({
  module: 'evuthumb',
  files: { file: './dish.jpg' },
  options: {
    template: 'street-food',
    platform: 'youtube',
    headline: 'FRESH FROM THE GRILL',
    output: 'thumbnail.jpg'
  }
});

console.log(`Queued job ${job.id}`);
```

File fields must be uploaded through `files`, not supplied as filesystem paths in `options`. A file value can be a path string, `{ path, filename }`, or `{ data: buffer, filename }`:

```js
import { readFile } from 'node:fs/promises';

const image = await readFile('./dish.jpg');
const job = await client.submitJob({
  module: 'evuthumb',
  files: {
    file: { data: image, filename: 'dish.jpg' },
    headlines_file: './headlines.txt'
  },
  options: { template: 'street-food', platform: 'youtube' }
});
```

The primary input field is `file` for modules that require an uploaded asset. The `evuinference` text-to-image and text generation capabilities accept no file; its `image_to_image` capability requires a source image in `files.file`. Additional upload fields vary by module and are listed in the capabilities response. The server creates unique output names and does not accept arbitrary server paths. Folder and batch submission are not supported.

For example, enqueue the configured image-generation capability:

```js
const imageJob = await client.submitJob({
  module: 'evuinference',
  options: {
    prompt: 'A cinematic golden retriever on a windswept beach at sunset',
    width: 1024,
    height: 1024,
    output: 'beach-dog.png'
  }
});
```

To generate long-form text with the configured Hugging Face model:

```js
const textJob = await client.submitJob({
  module: 'evuinference',
  options: {
    capability: 'generate_text',
    prompt: 'Write a detailed guide to planning a small urban garden.',
    max_tokens: 6000,
    output: 'urban-garden-guide.txt'
  }
});
```

To run multiple image/video modules sequentially, use `submitWorkflow({ steps, files: { file } })`. Each step declares its `agent`; `inputFrom` is `input` for the first step or `previous` for later steps. The server validates the agent/module pairing and media handoff, then manages file handoff and generated output names.

## Follow job progress

`job.watch()` opens a reconnecting WebSocket stream. Attach listeners immediately after submitting to receive subsequent events. Log output is emitted as `progress`; all messages are also emitted as `event`.

```js
const events = job.watch();
events.on('open', () => console.log('Connected to job event stream'));
events.on('progress', (event) => console.log(event.message));
events.on('completed', (event) => console.log('Job completed', event));
events.on('failed', (event) => console.error('Job failed', event.message));
events.on('canceled', () => console.log('Job canceled'));
events.on('connectionError', (error) => console.error('Event connection:', error));
```

The stream reconnects automatically and resumes after the last event ID. Close it when you no longer need updates:

```js
events.close();
```

You can also poll without opening a WebSocket. `refresh()` returns the latest snapshot, and `wait()` polls until the job reaches `succeeded`, `failed`, or `canceled`:

```js
const snapshot = await job.wait({ pollInterval: 1000, timeout: 10 * 60 * 1000 });
if (snapshot.state !== 'succeeded') {
  throw new Error(snapshot.error ?? `Job ended as ${snapshot.state}`);
}
const response = await job.getResponse();
console.log(response.answer);
console.log(response.rawData);
for (const output of response.files) console.log(output.name, output.url);
```

Use `getResponse()` after job completion to retrieve one JSON response containing a readable `answer`, `rawData`, and output `files`. It is available for one minute and is consumed by its first successful retrieval. Bunny-enabled image files link directly to Bunny; other generated files use authenticated URLs on the server host.

`wait()` accepts an optional `AbortSignal`, as do job submission and response/file retrieval:

```js
const controller = new AbortController();
const job = await client.submitJob({
  module: 'evuthumb',
  files: { file: './clean-artwork.png', content_file: './sahelo-content.json' },
  options: { template: 'automotive-offer', platform: 'instagram-feed' },
  signal: controller.signal
});

// Later, cancel the local wait or an in-progress request:
controller.abort();
```

Aborting `wait()` stops the client from polling; it does not cancel server work. Call `job.cancel()` to request cancellation of the queued or running job:

```js
const snapshot = await job.cancel();
console.log(snapshot.state, snapshot.cancelRequested);
```

## Read the response and download files

`getResponse()` returns the one-time JSON response. `downloadResult()` is retained as an alias and returns the same object; with `outputPath`, it saves JSON instead:

```js
const response = await job.getResponse();
console.log(response.answer);
console.log(response.rawData);
for (const output of response.files) console.log(output.name, output.url);

await job.downloadFile(response.files[0].name, { outputPath: `./${response.files[0].name}` });
```

## Errors

HTTP errors are thrown as `EvueditAPIError`, which includes `status`, `code`, and parsed `body` when the server returns an API error. Network, timeout, file, and abort failures use standard errors.

```js
import { EvueditAPIError } from '@evaevilp/evuedit-client';

try {
  const job = await client.submitJob({ /* job details */ });
  await job.wait();
} catch (error) {
  if (error instanceof EvueditAPIError) {
    console.error(error.status, error.code, error.message);
  } else {
    console.error(error);
  }
}
```

## API reference

- `new EvueditClient({ baseURL, token, timeout?, fetchImpl? })`
- `client.health()` — server and media-tool status.
- `client.capabilities()` — supported modules and tool schemas.
- `client.stats()` — server-token usage stats (admin credential required).
- `client.tokenStats(id)` — usage stats for one issued client token (admin credential required).
- `client.createToken({ name, expiresIn | expiresAt })` — create an expiring client token (admin credential required).
- `client.listTokens()` — list token metadata (admin credential required).
- `client.revokeToken(id)` — revoke a token (admin credential required).
- `client.submitJob({ module, options?, files, signal? })` — upload files and queue work; resolves to an `EvueditJob`.
- `client.submitWorkflow({ steps, files, signal? })` — queue a validated two-to-five-step workflow across image/video modules as one job.
- `job.refresh()` — fetch the latest job snapshot.
- `job.watch({ after?, reconnect?, maxReconnectDelay? })` — listen to WebSocket events, reconnecting and replaying from the supplied event ID.
- `job.wait({ pollInterval?, timeout?, signal? })` — poll until a terminal job state.
- `job.cancel()` — request cancellation.
- `job.getResponse({ signal? })` — retrieve the one-time JSON response with readable answer, raw data, and file links.
- `job.downloadResult({ outputPath?, signal? })` — alias for `getResponse()`; optionally save that JSON to disk.
- `job.downloadFile(fileName, { outputPath?, signal? })` — download one output file as a `Buffer` or save it and return the path.

Core methods also support an optional Node-style callback. Promise usage is recommended:

```js
client.submitJob(jobOptions, (error, job) => {
  if (error) return console.error(error);
  job.wait((waitError, snapshot) => {
    if (waitError) return console.error(waitError);
    console.log(snapshot.state);
  });
});
```

## Publish

```sh
npm login
npm publish --access public
```

The package name uses the `@evaevilp` npm scope.
