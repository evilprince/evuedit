# Inference module

`evuinference` is the separate inference agent. It advertises named, enabled capabilities from the server registry, including each capability's task, inputs, settings, limits, and license notes. It supports text-to-image generation, text-guided image-to-image editing, and text/data work: extract structured fields from supplied text, including PDF text already extracted by another tool; summarize, classify, clean, normalize, translate, rewrite, or transform supplied text. It can also combine with image/video agents when needed. Provider names, model IDs, provider routes, endpoints, and credentials stay server-side.

The text capability accepts prompt text only. It does not open local file paths, parse PDF bytes, or perform OCR. For PDF extraction, first use a PDF/OCR tool to produce page text, then pass that text to `generate_text` or the Python client's `extract_structured_pages()` helper.

## Image generation: `generate_image`

The first capability generates one PNG from a text prompt. Its defaults are in [`inference_capabilities.json`](../../inference_capabilities.json): provider `fal-ai`, model `black-forest-labs/FLUX.1-schnell`, and route `fal-ai/flux/schnell`. The Hugging Face model page currently lists fal.ai as a provider and declares the model's license as Apache-2.0. The page also requires users to agree to share Hugging Face account information before using the gated model page. Check access and model/provider availability before deploying.

## Edit an image from a prompt

The `image_to_image` capability accepts an input image and a text instruction, then writes an edited PNG. The default registry uses provider `fal-ai` and model `black-forest-labs/flux-3-image-klein`; it limits input images to 20 MB and prompts to 4,000 characters. The input may be PNG, JPEG, or WebP. The model is released under the FLUX Kommunity License; review its commercial-output conditions before deployment.

```sh
evuedit --module evuinference \
  --capability image_to_image \
  --file ./cat.png \
  --prompt "Turn the cat into a tiger while keeping the pose and background" \
  --output tiger.png
```

For a server job, submit `module: 'evuinference'`, set `options.capability` to `image_to_image`, include the prompt and output filename, and upload the source image in the `file` field. The server writes a PNG result and returns its job file URL. Provider/model routing stays in the server's inference registry.

```js
const job = await client.submitJob({
  module: 'evuinference',
  options: {
    capability: 'image_to_image',
    prompt: 'Turn the cat into a tiger while keeping the pose and background',
    output: 'tiger.png'
  },
  files: { file: './cat.png' }
});
```

The CLI uses the same capability registry:

```sh
export HF_TOKEN="your-hugging-face-token"
evuedit --module evuinference --check
evuedit --module evuinference \
  --prompt "A cinematic golden retriever on a windswept beach at sunset" \
  --width 1024 --height 1024 --output beach-dog.png
```

Output is written to `~/evueditout`. On the server, submit a job with `module: "evuinference"`, no file upload, and `options` containing `prompt`, `width`, `height`, and `output`. The existing job API reports queued/running/succeeded/failed/canceled status, streams progress logs, returns a result file, and uploads generated images to Bunny when CDN credentials are configured.

## Image to video (disabled by default)

`image_to_video` turns one PNG, JPEG, or WebP image into an MP4 with sound, using `fal/MiniMax-H3-Realism-People-LoRA` through Hugging Face and fal-ai. The model's trigger word (`r34l1sm`) is added to your prompt automatically.

**Read the license before enabling it.** The model follows the MiniMax H3 Community License: it is not licensed for use in the US, EU, UK or South Korea without a separate MiniMax license; commercial products must display "MiniMax H3"; written permission is needed above USD 20 million yearly revenue; impersonating a person without consent is prohibited; and public AI-generated video must be disclosed. A service that lets others generate video also needs safeguards and a way to report misuse, which `evuedit` does not provide.

To enable it, set `EVUEDIT_ENABLE_CAPABILITIES=image_to_video`. It only switches on capabilities that are already in the registry (comma-separated for several).

```sh
export HF_TOKEN="..."
export EVUEDIT_ENABLE_CAPABILITIES=image_to_video

evuedit --module evuinference --capability image_to_video --check
evuedit --module evuinference --capability image_to_video \
  --file cat.png --prompt "The cat starts to dance" --duration 5 --output dance.mp4

# or in plain language, through the planner
evuai --query "make ./cat.png start dancing"
```

The variable also applies to `evuedit serve`: everyone using that server can then generate video, including users in excluded countries.

`--duration` is 4 to 15 seconds (default 5) and the resolution is 768P. The job is queued at the provider and can take several minutes; it gives up after 15 minutes. A job that times out may still finish and be billed. The submit is never retried. Video is not supported inside multi-step workflows yet. To use another fal video model, change `model`, `providerModelID`, `loraWeights`, `triggerWord` and `resolution` in the registry.

This path has been tested only against a mock server, not the live provider.

## Long text generation: `generate_text`

The long-text capability sends a chat-completion request to Hugging Face's OpenAI-compatible Inference Providers endpoint, using the model configured in [`inference_capabilities.json`](../../inference_capabilities.json). The default model is `Qwen/Qwen2.5-72B-Instruct`. The model and provider route are server-controlled. It accepts up to 32,000 prompt characters, limits generated output to 8,192 tokens, and writes the response as a `.txt` job result.

Use the inference agent to plan a text extraction/transformation request, or submit it directly:

```js
const job = await client.submitJob({
  module: 'evuinference',
  options: {
    capability: 'generate_text',
    prompt: 'Write a detailed guide to planning a small urban garden.',
    max_tokens: 6000,
    output: 'urban-garden-guide.txt'
  }
});
```

`max_tokens` must be between 1 and 8,192. The job response returns the generated text inline as `rawData` and provides a readable `answer`; the file is also available through its file URL. The local CLI prints a JSON response with `answer`, `rawData`, and `outputPath`. Text output is not uploaded to the image CDN.

## Server configuration

Set `HF_TOKEN` in the server's secret environment. The capability is hidden from `/v1/capabilities` and excluded from the inference agent's tool list when the token is missing or the capability is disabled. Never place the token in the registry, request, or tool schema.

The embedded registry is the default. To change provider/model settings without rebuilding, write a validated registry JSON file into the deployment and set `EVUEDIT_INFERENCE_REGISTRY` to its server-side path. Keep `provider`, `model`, and provider-specific route IDs in that trusted configuration. The Hugging Face adapter currently supports the `fal-ai` provider; new providers need a server-side adapter. No arbitrary endpoint override is accepted.

Run `evuedit --module evuinference --check` during deployment setup to query current Hugging Face model metadata and confirm that an image capability has the configured live provider mapping, or that a text capability has at least one live inference provider. This performs no generation request. Availability is checked again by the Hugging Face Hub before deploying a changed model/provider pair.

Tool names and argument schemas (`generate_image`, `image_to_image`, `image_to_video`, `generate_text`) stay stable while the registry changes model configuration. Model access and provider availability can change; administrators should verify them when deploying a changed registry. HF Inference Providers usage is billed at the provider rate through the Hugging Face account; the adapters do not currently receive a reliable per-request charge amount, so job logs show `cost=not-reported` unless an `estimatedCostUSD` value is supplied in the registry.

## Limits and tracking

The default registry caps image prompts at 4,000 characters, dimensions at 256–1024 pixels in multiples of 64, total output dimensions at 1,048,576 pixels, and generated files at 20 MiB. Image calls have a 120-second timeout and retry once only when the provider reports temporary unavailability. Text prompts are capped at 32,000 characters, generated text at 8,192 tokens and 1 MiB, with a 300-second timeout. Requests are cancellation-aware. Returned images must decode successfully and are saved as PNG.

The server allows an unlimited number of inference jobs for its admin token. Client tokens default to 100 jobs per UTC day. Change the server default with `evuedit serve --inference-daily-limit <count>` (minimum 100), or configure a specific token's allowance from your trusted backend when creating the token or with `setTokenInferenceLimit()`. Per-token limits can range from 100 to 1,000,000 jobs per UTC day. The limit applies when submitting an `evuinference` job; planner `plan()` calls only produce suggestions and do not consume inference quota. Daily usage is stored in `<data-dir>/inference-usage.json` with restricted file permissions and survives server restarts. Each inference job logs capability, provider/model, duration, request ID when available, and reported or unavailable cost information to job progress events.

Each capability currently has one configured model and no fallback. Add a fallback only when its task, inputs, output type, and limits match the primary capability; do not use inference fallback to stand in for an unrelated agent's missing tool.
