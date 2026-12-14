# Multi-agent workflows

Evuedit has three planner agents: image, video, and inference. Inference is a separate capability agent that can augment image or video work. The `agent` argument is optional: without it, OpenAI can choose the appropriate agents and modules from their descriptions and the enabled inference capability registry. Callers can also limit planning to one agent with `agent`, or a set of agents with `agents` as an array or comma-separated string. Planner results include the selected `agents`; each executable workflow step identifies its agent and module.

## Supported workflows

Workflows contain 2–5 sequential steps from this allowlist:

- Image agent: `evubgrm` removes backgrounds, `evufilters` applies a filter or resizes/converts, and `evuthumb` creates a template-based thumbnail.
- Video agent: `evumotion` creates an animated MP4 from an image, and `preset` applies a video color preset to an MP4.
- Inference agent: `evuinference` exposes enabled capabilities such as `generate_image`, `image_to_image`, and `generate_text`; the planner receives capability descriptions and input/setting limits, while provider/model IDs and credentials remain server-side.

The first step consumes the uploaded `file`. Each later step consumes the previous step's output. The server checks media compatibility: image modules and `evumotion` accept images; `preset` accepts video. For example, `evubgrm → evumotion → preset` is valid, while an image step after video output is rejected.

The planner can select image plus inference tools for a combined request, and returns the selected agents with its result. `submitWorkflow()` currently runs sequential file transformations from the image and video agents; inference capabilities are selected as separate tools, not workflow steps. Workflows also do not support `evuads` because it produces multiple outputs, branching, parallel steps, folder inputs, or auxiliary uploads such as a separate logo, `foreground`, `content_file`, or LUT. Use a single-module job when those inputs are needed. A `preset` step should set `input_profile: "rec709"` for an MP4 created by `evumotion`; the preset catalog defaults to Samsung Log and requires a LUT, which workflows do not upload.

## Plan and submit with Node.js

`client.plan()` returns human-readable planner output and, when OpenAI builds a multi-step plan, a structured `steps` array that can be passed to `submitWorkflow()`. No agent argument is required. To constrain routing, pass one `agent` or multiple `agents`:

```js
import { EvueditClient } from '@evaevilp/evuedit-client';

const client = new EvueditClient({
  baseURL: process.env.EVUEDIT_SERVER_URL,
  token: process.env.EVUEDIT_CLIENT_TOKEN
});

const plan = await client.plan({
  query: 'Remove the background, animate the product as a short Instagram video, then apply a Rec.709 color preset'
  // Optional constraint: agents: ['image', 'video']
});

if (!plan.steps) {
  console.log(plan.output); // A single-module suggestion has no workflow steps.
} else {
  const job = await client.submitWorkflow({
    steps: plan.steps,
    files: { file: './product.jpg' }
  });
  const events = job.watch();
  events.on('event', (event) => {
    if (event.type.startsWith('step_')) {
      console.log(event.stepIndex, event.agent, event.module, event.type, event.message);
    }
  });
  const result = await job.wait({ timeout: 10 * 60 * 1000 });
  events.close();
  console.log(result.resultFiles);
}
```

`agents` accepts `['image', 'video', 'inference']` or `'image,video,inference'`. The singular `agent` accepts any one of those names. Do not provide both `agent` and `agents`. If neither is set, OpenAI chooses from all enabled agents. Inference capability metadata is included in the planner context, and `plan.agents` reports the selected set.

Planning only prepares the workflow. `submitWorkflow()` queues execution as a separate call. Use the same client token for planning and submission so the job is owned by that client.

## Submit a workflow directly

`submitWorkflow()` accepts an ordered array of steps. Each step contains its `agent`, `module`, `inputFrom`, and module arguments. The first step must use `inputFrom: "input"`; later steps must use `inputFrom: "previous"`. The agent must match its module. Arguments must match the module's tool schema. The server manages `file`, `output`, and `output_dir`; omit them or pass null for server-managed fields. Do not include filesystem paths in step arguments.

```js
const job = await client.submitWorkflow({
  files: { file: './product.jpg' },
  steps: [
    {
      agent: 'image',
      module: 'evubgrm',
      inputFrom: 'input',
      arguments: {
        file: null,
        input_dir: null,
        output: null,
        model: 'birefnet-general',
        alpha_matting: null,
        decontaminate: true
      }
    },
    {
      agent: 'video',
      module: 'evumotion',
      inputFrom: 'previous',
      arguments: {
        template: 'food-promo',
        platform: 'instagram',
        file: null,
        input_dir: null,
        foreground: null,
        headline: 'NEW ARRIVAL',
        output: null
      }
    },
    {
      agent: 'video',
      module: 'preset',
      inputFrom: 'previous',
      arguments: {
        apply: 'cinematic-warm',
        file: null,
        input_dir: null,
        output: null,
        input_profile: 'rec709',
        profile_lut: null
      }
    }
  ]
});

const result = await job.wait();
if (result.state !== 'succeeded') throw new Error(result.error ?? result.state);
const response = await job.getResponse();
console.log(response.answer);
for (const output of response.files) console.log(output.name, output.url);
```

The final step's output is returned in the one-time JSON response. Intermediate assets are temporary and removed after the next step completes. If a step fails, the workflow stops and the job reports that step's failure. Cancellation uses the regular job API. With Bunny CDN configured, a final image is published as a CDN URL; video outputs use authenticated server file URLs.

## Job progress and validation

Workflow submission uses `POST /v1/jobs` with multipart fields `module=workflow`, `options={"steps":[...]}`, and one input upload named `file`. Each workflow has 2–5 steps. The server rejects unsupported modules, incorrect agent/module pairs, incompatible media types, invalid step order, unexpected arguments, invalid argument types/enums/ranges, arbitrary file paths, extra uploads, and server-managed output paths.

The job's `module` is `workflow`. Its WebSocket event stream includes `step_started`, `step_succeeded`, and `step_failed` events with `stepIndex`, `stepId`, `agent`, and `module`. Standard job status, cancellation, JSON response, file retention, and CDN behavior apply. Workflow jobs run sequentially in the existing bounded server queue.

## Run the tests

From the repository root, run the Go suite and Node client suite:

```sh
go test ./...
cd packages/node-client
npm install
npm test
```
