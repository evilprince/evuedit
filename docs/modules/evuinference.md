# Inference module

`evuinference` is the separate inference agent. It advertises named, enabled capabilities from the server registry, including each capability's task, inputs, settings, limits, and license notes. OpenAI may select inference alongside the image or video agent when a request needs both kinds of work. The selected tools receive only capability arguments; provider names, model IDs, provider routes, endpoints, and credentials stay server-side.

## First capability: generate_image

The first capability generates one PNG from a text prompt. Its defaults are in [`inference_capabilities.json`](../../inference_capabilities.json): provider `fal-ai`, model `black-forest-labs/FLUX.1-schnell`, and route `fal-ai/flux/schnell`. The Hugging Face model page currently lists fal.ai as a provider and declares the model's license as Apache-2.0. The page also requires users to agree to share Hugging Face account information before using the gated model page. Check access and model/provider availability before deploying.

The CLI uses the same capability registry:

```sh
export HF_TOKEN="your-hugging-face-token"
evuedit --module evuinference --check
evuedit --module evuinference \
  --prompt "A cinematic golden retriever on a windswept beach at sunset" \
  --width 1024 --height 1024 --output beach-dog.png
```

Output is written to `~/evueditout`. On the server, submit a job with `module: "evuinference"`, no file upload, and `options` containing `prompt`, `width`, `height`, and `output`. The existing job API reports queued/running/succeeded/failed/canceled status, streams progress logs, returns a result file, and uploads generated images to Bunny when CDN credentials are configured.

## Server configuration

Set `HF_TOKEN` in the server's secret environment. The capability is hidden from `/v1/capabilities` and excluded from the inference agent's tool list when the token is missing or the capability is disabled. Never place the token in the registry, request, or tool schema.

The embedded registry is the default. To change provider/model settings without rebuilding, write a validated registry JSON file into the deployment and set `EVUEDIT_INFERENCE_REGISTRY` to its server-side path. Keep `provider`, `model`, and provider-specific route IDs in that trusted configuration. The Hugging Face adapter currently supports the `fal-ai` provider; new providers need a server-side adapter. No arbitrary endpoint override is accepted.

Run `evuedit --module evuinference --check` during deployment setup to query current Hugging Face model metadata and confirm that the model has a live provider mapping matching the configured route. This performs no generation request. The mapping is checked again by the Hugging Face Hub before deploying a changed model/provider pair.

The `generate_image` tool name and argument schema stay stable while the registry changes model configuration. The model page is gated and provider availability can change; administrators should verify model access and service availability when deploying a changed registry. HF Inference Providers usage is billed at the provider rate through the Hugging Face account; this first adapter does not receive a reliable per-request charge amount, so job logs show `cost=not-reported` unless an `estimatedCostUSD` value is supplied in the registry.

## Limits and tracking

The default registry caps prompts at 4,000 characters, dimensions at 256–1024 pixels in multiples of 64, total output dimensions at 1,048,576 pixels, and generated files at 20 MiB. Calls have a 120-second timeout and retry once only when the provider reports temporary unavailability. Requests are cancellation-aware. Returned images must decode successfully and are saved as PNG.

The server permits up to 20 inference jobs per authenticated client per UTC day by default. Change this with `evuedit serve --inference-daily-limit <count>`. Daily usage is stored in `<data-dir>/inference-usage.json` with restricted file permissions and survives server restarts. Each inference job logs capability, provider/model, duration, request ID when available, and reported or unavailable cost information to job progress events.

The first capability has no fallback model. Add a fallback only when its task, inputs, output type, and limits match the primary capability; do not use inference fallback to stand in for an unrelated agent's missing tool.
