# Video Editing Helper CLI — Development Plan

## Project goal

Build `evuedit`, a documented command-line helper for common video editing tasks. It should be straightforward to install and run from a terminal on Linux and macOS. Video encoding and filtering should use FFmpeg rather than reimplementing codec support.

## Recommended implementation language: Go

Use **Go** for the CLI. It produces a single native executable for each target platform, has a strong standard library for command-line programs and process management, and makes it practical to publish Linux and macOS builds without requiring users to install a language runtime. The CLI can invoke FFmpeg as an external dependency and report a clear installation/error message if FFmpeg is missing.

Python would be a reasonable choice for a quick prototype or a Python-heavy editing pipeline, but it adds runtime and packaging choices for end users. Since the goal is an installable terminal tool, Go is the better default. Keep the initial implementation small and verify FFmpeg availability at startup for commands that need it.

## Command shape

The initial interface can follow the proposed form, with a small usability adjustment: make the preset name an explicit value to `--apply`.

```sh
evuedit --tool preset --apply <presetName> --file <inputFile> --output <outputFile>
```

Example:

```sh
evuedit --tool preset --apply masala-gold --file ./clip.mp4 --output clip-graded.mp4
```

Use `evuedit --help` and `evuedit --tool preset --help` to expose usage, supported presets, and examples. The first implementation should never overwrite the input by default; validate paths and fail with actionable messages.

## Phases

### Phase 1 — Color preset application

- Establish the Go project structure and `evuedit` command entry point.
- Implement the `preset` tool with `--apply`, `--file`, and `--output` arguments.
- Define a small, named set of built-in color presets, each expressed as documented FFmpeg filter settings. Start with a few distinct looks (for example, neutral contrast, warm, cool, and monochrome) and make clear that they are starting points rather than universal grades.
- Check that the input exists, the output filename is safe, the preset name is supported, and FFmpeg is installed and runnable.
- Run FFmpeg without shell interpolation; surface useful progress/failure information and preserve the FFmpeg exit status where appropriate.
- Always write the output under `~/evueditout`, using `--output` as a filename. Create the folder at install time and on demand; never modify the source file.
- Add unit coverage for argument validation and preset configuration, plus an integration check using a generated short test clip when FFmpeg is available.
- Document installation/prerequisites, command syntax, preset names, examples, and common errors in `README.md` and built-in help.

**Phase 1 completion check:** a user can install/run the CLI on Linux or macOS, discover the available presets from documentation/help, and apply one to a video into a separate output file.

### Phase 2 — YouTube Shorts, Instagram Reels, and Facebook Reels output (complete)

- Keep the preset listing (`evuedit --tool preset --list`) and descriptions available.
- Require portrait input; reject landscape/square input with an actionable invalid-format error instead of cropping or padding it.
- Write MP4 using H.264 (`libx264`, CRF 20, medium preset, `yuv420p`) and AAC audio (128 kb/s), with fast-start metadata for web playback.
- Show FFmpeg's live encoding progress and stop processing when the user interrupts the CLI.
- Validate the source video with `ffprobe`, require an `.mp4` output filename, prevent input/output collisions, and never overwrite an existing output.
- Document accepted orientation, output format, quality defaults, and processing behavior.

### Phase 3 — Preset catalog, use cases, and tags (complete)

- Keep preset definitions in the versioned `presets.json` catalog separate from CLI implementation code; each definition contains its stable preset ID, color properties, description, and tags.
- Store the tag vocabulary and use-case definitions in the separate versioned `use_cases.json` catalog so recommendations can evolve without changing grade values.
- Match presets to a use case only when the preset contains all tags assigned to that use case.
- Provide CLI discovery with `--list-use-cases` and `--use-case <id>` while preserving existing preset IDs and application behavior.
- Validate catalog versions, unique IDs, required fields, supported values, and tag references with errors that identify the invalid entry or field.
- Add module tests and documentation for the JSON structure, tags, matching rules, and recommendation commands.

### Phase 4 — Image filters (complete)

- Add the separate `evufilters` module; keep image filters distinct from video color presets.
- Support JPEG, PNG, and WebP input/output, with one still image frame per output.
- Provide `warm`, `cool`, `monochrome`, `vivid`, `soft`, and `neutral` filters with documented FFmpeg mappings.
- Store image filter definitions in a versioned `image_filters.json` catalog, separate from video presets.
- Support standard image resize targets (`square`, `portrait`, `story`, `landscape`, `youtube`, `instagram`, and Facebook placement sizes `facebook-video`, `facebook-feed`, `facebook-square`, `facebook-reels`, and `facebook-link-preview`; `facebook` aliases Reels), explicit output format conversion, and JPEG/WebP quality control.
- Write output under `~/evueditout`, reject unsafe paths and existing outputs, and report FFmpeg failures clearly.
- Add module-specific tests and the `docs/modules/evufilters.md` usage guide.
- Document examples, filter effects, formats, and common errors.

### Phase 5 — Thumbnail creation with `evuthumb` (complete)

Create a deterministic thumbnail generator for YouTube, Instagram, and all five Facebook placement canvases. The module uses Go, ImageMagick, and versioned JSON layout templates. It renders the source image, gradient, and text as separate layers; it does not use generative AI to redraw the dish or other source subject. Ten templates are available from `templates/`, with imported `street-food` replacing the base catalog entry of the same ID.

Proposed command:

```sh
evuedit --module evuthumb --template street-food --platform youtube \
  --file ./dish.jpg --headline "THE BEST STREET FOOD" --output street-food.jpg
```

For multiple variants, use a UTF-8 text file with one headline per line:

```sh
evuedit --module evuthumb --template street-food --platform instagram \
  --file ./dish.jpg --headlines-file ./headlines.txt --output street-food.jpg
```

Template catalog shape (one versioned JSON file can contain multiple templates):

```json
{
  "version": 1,
  "templates": [
    {
      "id": "street-food",
      "version": 1,
      "canvas": {
        "youtube": {"width": 1280, "height": 720},
        "instagram": {"width": 1080, "height": 1920},
        "facebook-video": {"width": 1280, "height": 720, "aspectRatio": "16:9"},
        "facebook-feed": {"width": 1080, "height": 1350, "aspectRatio": "4:5"},
        "facebook-square": {"width": 1080, "height": 1080, "aspectRatio": "1:1"},
        "facebook-reels": {"width": 1080, "height": 1920, "aspectRatio": "9:16"},
        "facebook-link-preview": {"width": 1200, "height": 630, "aspectRatio": "1.91:1"}
      },
      "layout": {
        "imageMode": "cover",
        "subjectPosition": "right",
        "gradient": "left-to-right",
        "headlinePosition": "left-center",
        "headlineMaxLines": 3,
        "headlineMaxWords": 5,
        "font": "assets/fonts/Anton-Regular.ttf",
        "fontSizeRatio": 0.09,
        "textColor": "#FFFFFF",
        "accentColor": "#FFD43B",
        "shadow": true
      },
      "export": {"format": "jpeg", "quality": 92, "colorSpace": "sRGB"}
    }
  ]
}
```

Planned scope and behavior:

- Accept a still image, template ID, platform (`youtube`, `instagram`, or any Facebook placement; `facebook` aliases Reels), and output filename. Accept headlines through exactly one of `--headline "quoted text"` or `--headlines-file <path>`; the text file is UTF-8 with one headline per line, and blank/whitespace-only lines are ignored.
- Render one image for a single `--headline`. In file mode, render one variation per non-empty line and name outputs from the requested output base with a stable zero-padded sequence (for example, `street-food-001.jpg`, `street-food-002.jpg`). Preflight all headline constraints and output names before rendering so a validation error or existing output does not leave a partial batch.
- Write generated files under `~/evueditout`; do not overwrite source images or existing outputs.
- Load templates from a versioned catalog, validate unique IDs, canvas dimensions, supported layout positions, fonts, colors, headline limits, and export settings. Keep template JSON separate from rendering code.
- Use ImageMagick for deterministic crop/cover placement, gradient overlay, text rendering, shadow, and JPEG export. Convert the final image to sRGB and honor configured quality.
- Fit the headline automatically: wrap at word boundaries within the maximum word/line counts, reduce font size until it fits the available region, then report a useful error if it cannot fit at the documented minimum size. Never silently clip text.
- Resolve bundled font paths relative to installed template assets, and report missing fonts or ImageMagick with installation guidance.
- Treat ImageMagick as an external runtime dependency, not a separate evuedit plugin: discover `magick` (or a verified ImageMagick `convert` on legacy installations), check that it runs, and use an optional `EVU_IMAGEMAGICK_PATH` override for nonstandard installations. The installer can install it through the system package manager; no manual configuration is needed for a standard install.
- Add template discovery/help, ten JSON templates, tests for single/file headline input, batch naming/preflight, template validation, and headline fitting, an ImageMagick integration check when available, and `docs/modules/evuthumb.md`.
- Resolve the default `sans-serif` font to a common macOS/Linux font file when available, because ImageMagick font-family aliases vary by installation.
- Implement comparison image input (`--compare-file`), deal price text (`--price`), restaurant subtitle text (`--secondary-text`), directional gradients, labels, badges, borders, outlines, panels, and safe areas declared by the imported layouts.

AI boundary for this module:

| Task | Planned method | Optional/free route |
| --- | --- | --- |
| Add text and gradients | Deterministic ImageMagick rendering | ImageMagick |
| Crop and resize | Deterministic image processing | ImageMagick or Go image libraries |
| Remove a background | Optional AI segmentation, added later | Local ComfyUI workflow/model |
| Create a new background | Optional image generation, added later | Local ComfyUI and compatible open-weight model |
| Generate headline ideas | Optional language-model feature, added later | Local model if already available |
| Produce many thumbnails | Template-driven batch processing | `evuedit` CLI |

For food and review content, preserve the original dish and use AI only for background work when requested. Keep text rendering separate from image-generation models so headlines remain correctly spelled. ImageMagick and the Go CLI provide a repeatable first release without requiring AI.

### Phase 6 — Join clips with `evujoin` (planned, after `evuthumb`)

Add a dedicated `evujoin` module that combines video clips from a folder into one output video.

Proposed command:

```sh
evuedit --module evujoin --folder ./clips --output joined.mp4
```

Proposed behavior:

- Read regular video files directly inside the supplied folder (no recursive traversal); sort names alphabetically, case-insensitively, for predictable clip order.
- Recognize common video extensions `.mp4`, `.mov`, `.m4v`, and `.mkv`; ignore non-video files.
- Require at least two clips, verify each with `ffprobe`, and fail clearly if a candidate clip cannot be read.
- Write one `.mp4` under `~/evueditout`, create the folder when needed, never alter source clips, and refuse to overwrite an existing output.
- Use FFmpeg to create a broadly compatible H.264/AAC MP4. Prefer re-encoding so clips with different source codecs can be joined reliably.
- Keep joining independent from the portrait-only preset module; joining does not imply Shorts/Reels formatting.
- Add `--help`, focused unit tests using fake FFmpeg/ffprobe programs, an optional generated-clip integration check, and `docs/modules/evujoin.md` before marking the phase complete.

Decisions to settle while implementing: how to handle different resolutions, frame rates, orientations, and audio presence; whether to expose explicit clip ordering; and which output quality defaults to use. Choose and document safe defaults rather than silently crop or stretch clips.

### Phase 7 — Release and distribution (complete)

- Build and package versioned binaries for supported Linux and macOS architectures.
- Install the executable under the user's home directory and create `~/evueditout` during installation.
- Publish checksums and installation/upgrade/uninstall instructions.
- Add a release checklist covering clean-machine installation, FFmpeg detection, help output, and representative command runs.
- Document supported platforms, FFmpeg and ImageMagick requirements, version policy, and known limitations.
- Document `evuthumb` template and font asset installation.

### Phase 8 — Facebook publishing targets across existing modules (complete)

Add Facebook as a distinct publishing target to video presets and add the supplied Facebook placement formats to image filters and thumbnail templates.

- Extend the `preset` module's documented short-form targets to include Facebook Reels. Keep portrait-input validation and MP4 encoding behavior; this remains a vertical short-form video workflow.
- Add Facebook image resize targets to `evufilters`: video (1280×720, 16:9), feed (1080×1350, 4:5), square (1080×1080, 1:1), Reels (1080×1920, 9:16), and link preview (1200×630, 1.91:1).
- Add the same five Facebook canvases to every `evuthumb` template and accept their names with `--platform`.
- Keep `facebook` as a compatibility alias for `facebook-reels` in image resizing and thumbnail generation.
- Keep existing `youtube` and `instagram` target names and behavior unchanged.
- Store dimensions and aspect ratios in the resize map and thumbnail JSON templates; add CLI validation, tests, and module documentation.

### Phase 9 — Animated image-and-text videos with `evumotion` (complete)

Create short template-driven videos from a still image, text, and optional separately supplied subject layer. Templates define the canvas, image crop, text layout, animation IDs, timing, and export settings; users provide content, not arbitrary style values.

Proposed command:

```sh
evuedit --module evumotion --template food-promo --platform instagram \
  --file ./dish.jpg --headline "FRESH FROM THE GRILL" --output food-promo.mp4
```

Planned scope and behavior:

- Start with a single background image, one headline, a template, and a short MP4 output. This version uses a single headline, no audio, an 8-second/30-fps template, and a separate versioned motion JSON catalog.
- Let a template control crop and safe placement. The image may be panned or zoomed as one layer without requiring AI.
- Animate text with a small catalog of predictable effects such as fade, slide, and pop. Templates choose effects and timing; the command accepts the actual text.
- Support independent subject motion when the user supplies a transparent foreground cutout with `--foreground`. A flattened photo cannot move one object independently without a mask or reconstruction of the background.
- Keep automatic subject extraction and AI background generation optional and later. If added, constrain them to explicit template fields and provide a deterministic path without AI.
- Target YouTube Shorts, Instagram Reels, and Facebook Reels at 1080×1920, encode a silent H.264/yuv420p MP4 with FFmpeg, and write to `~/evueditout` without overwriting existing files.
- Add `--help`, template listing, JSON validation, motion/timing validation, rendering tests, optional FFmpeg integration coverage, and `docs/modules/evumotion.md`.

Initial scope decisions: one headline, no audio, and template-selected fade/slide-up/pop text animations plus none/float/slide-up subject animations. Timed script files and audio are later additions.

### Phase 10 — Folder batch processing for existing modules (complete)

Allow image and video modules to apply their selected filter, preset, or template to every supported input file in one folder.

Proposed interface:

```sh
evuedit --module evufilters --filter masala-glow --input-dir ./photos --output photos
```

Planned behavior:

- Add `--input-dir` alongside `--file`; require exactly one input mode. Start with direct files in the selected folder and do not recurse into subfolders.
- Sort input names case-insensitively for predictable processing order. Report unsupported file types rather than silently processing them.
- Reuse the selected module settings for each file: presets and LUT settings for videos; filter, resize, format, and quality for images; template and headline settings for thumbnails and motion videos.
- Derive a unique output filename from each input filename plus the selected preset/filter/template ID. Keep all outputs under `~/evueditout` and never overwrite an existing file.
- Validate the whole batch and preflight destination names before processing. Report per-file failures and a final success/failure summary so one invalid source does not hide the status of the remaining files.
- For `evuthumb` and `evumotion`, apply the same selected headline to each image in the initial version. Headline-per-image mapping and recursive traversal can be considered later.
- For video presets, validate each file independently; landscape or square clips remain invalid. For `evujoin`, folder input already represents an ordered set of clips and remains a separate operation.
- Add CLI help, tests for mixed extensions, stable ordering, naming, collision checks and partial failures, plus module-guide updates for each supported module.

The batch input contract will be shared where practical, while each module retains its own supported extensions, output type, and processing rules.

### Phase 11 — Go processing server and Node.js client (planned)

Expose the existing Go editing modules over a versioned HTTP API so a Node.js application can submit media jobs, follow progress, and retrieve generated files without invoking the CLI as a child process.

Recommended shape:

```text
Node.js application -> Node client -> HTTP API -> Go processing services -> FFmpeg / ImageMagick
```

Proposed server command and API surface:

```sh
evuedit serve --listen 127.0.0.1:8080 --data-dir ./evuedit-server-data
```

- `GET /v1/health` — readiness and required media tool availability.
- `GET /v1/capabilities` — supported modules, options, presets, filters, templates, and platform formats.
- `POST /v1/jobs` — submit one module operation or a batch with media uploaded as multipart/form-data and module options as constrained JSON fields.
- `GET /v1/jobs/{id}` — read queued/running/succeeded/failed/canceled status and progress when available.
- `GET /v1/jobs/{id}/events` — stream ordered job lifecycle and progress events over Server-Sent Events (SSE).
- `GET /v1/jobs/{id}/result` — download the generated file, or a ZIP for a multi-file result.
- `DELETE /v1/jobs/{id}` — request cancellation for a running job.

Implementation phases within Phase 11:

1. Extract module processing and validation into Go service functions shared by the current CLI and HTTP handlers. Keep CLI flags and existing behavior backward-compatible; the server must call these functions directly rather than start `evuedit` subprocesses.
2. Give every server job a private work directory and generated output names. Stream uploads to disk with size limits. Do not accept arbitrary server file paths, output paths, FFmpeg arguments, ImageMagick commands, or raw filter graphs from API callers.
3. Run media processing asynchronously through a bounded worker queue. Return `202 Accepted` and a job ID; expose stable job states and useful progress/errors. Enforce per-job timeouts, cancellation, concurrency limits, and retention cleanup.
4. Add a JavaScript client package that supports Node.js 20 and newer and uses Node's built-in `fetch` where possible. Keep the API usable from plain JavaScript; provide TypeScript declarations and examples as an additional convenience. Promise-based methods are the primary interface, and callback forms should also be supported for core operations such as job submission, waiting for completion, cancellation, and result download. Make the job handle event-based, exposing `progress`, `completed`, `failed`, and `canceled` events; connect it to the SSE endpoint and reconnect safely using event IDs. Provide a polling fallback and a `wait()` Promise helper for environments where streaming is unavailable or not desired.
5. Secure the service for its deployment boundary: bind to localhost by default; require bearer-token authentication and TLS at a trusted reverse proxy when reachable over a network. Add request-size limits and avoid logging headline text, credentials, or uploaded media contents.
6. Document server installation/configuration, API request and response schemas, Node.js 20+ requirement, plain JavaScript and TypeScript usage, Promise and callback examples, Node client event names and payloads, SSE reconnection and polling fallback, deployment, failure modes, and media-tool prerequisites. Add API handler, event ordering/reconnection, job lifecycle, security-boundary, and client tests, including callback and Promise behavior.

Recommended first deployment is the Go server on the same host or private network as the Node.js app, with multipart uploads and HTTP result downloads. This keeps the API portable and avoids granting the Go process access to arbitrary paths on the Node server. A shared-storage mode can be added later if duplicate large-file transfers become costly.

The Node.js integration should feel event-based even though it uses standard HTTP: submit the job over HTTP, consume progress and terminal events over SSE, and fall back to status polling when necessary. WebSockets are not required for the initial version because job updates flow from Go to Node; they can be considered later if interactive two-way control is needed.

Initial API decisions: use in-memory job state for the first server release and document that active job tracking resets on restart; keep completed media in the configured data directory only for a documented retention period. Add persistent job metadata and external queue/storage integration only if restart recovery or multi-instance scaling becomes a requirement. Keep video/audio inclusion specific to each module: for example, `evumotion` currently produces silent videos.

### Phase 12 — Local image background removal with `evubgrm` (implementation added; tests pending)

Add a module that removes image backgrounds locally and saves transparent PNG cutouts. The initial implementation used U²-Net. The current default is BiRefNet general, with BiRefNet general-lite and U²-Net variants available as alternatives.

Proposed commands:

```sh
./scripts/install-evubgrm.sh
evuedit --module evubgrm --file ./product.jpg --output product-cutout.png
evuedit --module evubgrm --input-dir ./photos
```

- Support JPEG, PNG, and WebP inputs, local inference, transparent PNG output, optional alpha matting, and default edge color decontamination.
- Use `birefnet-general` by default and allow `birefnet-general-lite`, `u2net`, and `u2netp` as alternatives. Create an isolated Python 3.11–3.13 environment and pre-download the selected model in a dedicated installer script; cache model weights outside CLI release archives.
- For folder mode, process only direct child files in stable case-insensitive order, preflight output collisions, name outputs `<input-stem>-cutout.png`, and continue after per-file errors.
- Preserve the shared output directory and no-overwrite behavior. Resolve the rembg executable and model cache with documented environment overrides.
- Add the `evubgrm` tool registry entry, strict OpenAI tool schema, module-selection description, CLI help, module guide, README/install documentation, server/Docker runtime support, and module-focused validation and command tests.

The Docker image should install Python/rembg and include the default model in a reusable layer/cache so background-removal jobs work in the server deployment. Keep the standalone CLI's Python/model setup optional.

## Documentation deliverables

- `README.md`: project overview, prerequisites, installation, quick start, and links to detailed usage.
- `docs/modules/<tool>.md`: one usage guide per CLI module, updated with each module's implementation; cover purpose, command/flags/defaults, examples, input/output contract, processing behavior, and errors.
- `docs/modules/README.md`: module guide index and documentation standard.
- Preset guide: included looks, intended effect, CLI usage, Shorts/Reels input/output rules, and FFmpeg processing settings.
- Development guide: build, test, release, and contribution instructions.
- Keep examples copyable and test them as part of release verification.

## Initial scope decisions

- **Runtime:** Go executable; FFmpeg is an external prerequisite for video operations.
- **Platforms:** Linux and macOS (including the architectures selected for release builds).
- **Phase 1 scope:** apply built-in color presets to one input video and write one output video.
- **Output location:** always generate files in `~/evueditout`; `--output` is a filename, not a path.
- **Safety:** never overwrite the input or an existing output implicitly; communicate validation and FFmpeg errors clearly.
- **Interface:** retain the requested `--tool preset` shape initially; consider conventional subcommands later only if they improve the interface without breaking documented usage.
- **Extensibility:** use a tool registry and a tool interface so each future tool owns its flags, validation, and execution. Shared dispatch remains responsible only for selecting a tool and showing the global tool list.
- **Short-form output:** Phase 2 targets portrait source footage for Shorts/Reels, keeps the source's portrait dimensions, and encodes a broadly compatible MP4 delivery file. Landscape input is an error; the CLI does not crop or pad it.
- **Facebook scope:** Phase 8 adds Facebook Reels for video presets and five named Facebook image placements for resizing and thumbnails.
