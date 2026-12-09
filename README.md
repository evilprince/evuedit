# evuedit

`evuedit` is a command-line helper for video and image editing tasks. It uses a tool-based interface: each editing tool owns its options and implementation, while shared CLI dispatch selects the tool. The `preset` tool applies video color presets; `evufilters` applies named effects to still images.

## Install

Install a prebuilt release on macOS or Linux without installing Go:

```sh
curl -fsSL https://raw.githubusercontent.com/evilprince/evuedit/main/scripts/install-release.sh | sh -s -- --with-ffmpeg --with-imagemagick --with-evubgrm
```

This one command installs all media dependencies and the BiRefNet runtime. The model itself (about 1 GB) downloads in the background; `evubgrm` becomes ready when it finishes. Progress is recorded in `~/.local/share/evuedit/rembg-birefnet-general-download.status` and `~/.local/share/evuedit/rembg-birefnet-general-download.log`.

To install a specific release, such as `v0.2.0`, run:

```sh
curl -fsSL https://raw.githubusercontent.com/evilprince/evuedit/main/scripts/install-release.sh | sh -s -- --version v0.2.0
```

The installer selects the matching platform build, verifies its checksum, installs `evuedit` and `evuai` to `~/.local/bin`, creates `~/evueditout`, and adds the install directory to the detected shell's startup file. Open a new terminal after installation to use the commands by name. The one-command setup above installs FFmpeg, ImageMagick, and the local rembg runtime; the BiRefNet model downloads in the background. Go is needed only for building from source. See [INSTALL.md](INSTALL.md) for version selection, dependency installation options, source installation, and release publishing.

The prebuilt CLI still uses external media tools: FFmpeg (`ffmpeg` and `ffprobe`) for video presets, image filters, and animated videos, and ImageMagick (`magick`) for thumbnails. The optional `evubgrm` module uses a local Python/rembg runtime and model installed with `scripts/install-evubgrm.sh`.

## Requirements

- Linux or macOS
- FFmpeg available on `PATH` (`ffmpeg` and `ffprobe` commands)
- ImageMagick available on `PATH` (needed for `evuthumb`)
- Python 3.11–3.13 (needed for `evubgrm`; the all-in-one installer sets up rembg and BiRefNet)
- Go 1.22 or later only when building from source

## Build from source

```sh
go build -o evuedit .
```

Run `./scripts/install.sh` to build and install `evuedit` and `evuai` to `~/.local/bin`. The installer creates `~/evueditout` and can install FFmpeg, ImageMagick, and the local rembg runtime with their corresponding `--with-*` options. The BiRefNet model downloads in the background when `--with-evubgrm` is selected. Separate helpers are available at `./scripts/install-ffmpeg.sh`, `./scripts/install-imagemagick.sh`, and `./scripts/install-evubgrm.sh`. These package installers do not install Homebrew itself. Ensure `~/.local/bin` is on your `PATH`. To build for another supported OS/architecture, set Go's `GOOS` and `GOARCH` before running `go build` (for example, `GOOS=linux GOARCH=amd64 go build -o evuedit-linux-amd64 .`).

## Apply a color preset

```sh
evuedit --tool preset --apply masala-gold --file ./clip.mp4 --output clip-graded.mp4 --profile-lut "./Samsung Log to Rec709 3DLUT_v1.0.cube"
```

The preset catalog currently declares Samsung Log input and Rec.709 SDR working output. Samsung Log footage needs the technical Samsung Log-to-Rec.709 LUT before the creative controls can be applied; pass that `.cube` file with `--profile-lut`. Samsung publishes the transform from its [Samsung Log Video developer page](https://developer.samsung.com/mobile/samsung-log-video.html). The LUT file is not bundled with `evuedit`; download it from Samsung and keep it locally. For footage already in Rec.709, use `--input-profile rec709` to skip the Samsung Log transform for that run.

### Shorts/Reels input and output

The preset tool is intended for YouTube Shorts, Instagram Reels, and Facebook Reels. Input must be portrait video (`height > width`); landscape and square clips fail with an `invalid format` error. The CLI does not crop, pad, or rotate footage. It preserves the source's portrait dimensions and encodes MP4 with H.264 (`libx264`, `yuv420p`, CRF 20, medium encoder preset) and AAC audio at 128 kb/s. Fast-start metadata is enabled for web playback. The source should already be correctly oriented and framed vertically. `ffprobe` (normally installed with FFmpeg) is required to validate the input dimensions.

`--output` takes a filename only and must end in `.mp4`. Every generated file is written to `~/evueditout/<filename>`; directory components in `--output` are rejected. The CLI creates `~/evueditout` if it does not exist. The source is left unchanged, and an existing output file is never overwritten. FFmpeg displays live encoding progress and diagnostics in the terminal; press Ctrl-C to cancel.

## Presets

For complete usage examples, input requirements, output settings, and descriptions of every look, see the [preset module guide](docs/modules/preset.md). The [module documentation index](docs/modules/README.md) lists module guides and the documentation standard for future tools. The Google Ads API agent is documented in the [`evumarketing` module guide](docs/modules/evumarketing.md).

Discover recommendations with `evuedit --tool preset --list-use-cases`, then inspect matches with `evuedit --tool preset --use-case food-video`. Preset color properties and tags are stored separately from the tag vocabulary and use-case definitions in `presets.json` and `use_cases.json`; both are embedded at build time.

| Name | Effect |
| --- | --- |
| `masala-gold` | Warm golden color with restrained highlights and lifted shadows |
| `midnight-diner` | Darker, higher contrast, subdued color, and deeper shadows |
| `cafe-cream` | Soft, bright look with warm tones and open shadows |
| `street-food-pop` | Vivid color and punchier contrast |
| `chefs-table` | Restrained, natural color with protected highlights |
| `cinematic-warm` | Warm highlights with gently reduced saturation |
| `cool` | Cooler blue-toned image with moderate contrast |
| `monochrome` | Black and white with a modest contrast lift |
| `neutral-contrast` | Slightly richer contrast and color |

See available tools and command usage in the terminal:

```sh
evuedit --help
evuedit --tool preset --help
evuedit --module presets --help
evuedit --tool preset --list
```

Each preset stores `exposureEV`, `contrast`, `saturation`, `highlights`, `shadows`, `warmth`, and `lutIntensity`. Exposure is measured in stops; contrast and saturation are multipliers; highlights, shadows, and warmth use a normalized `-1.0` to `1.0` range. Exposure, contrast/saturation, tone curve, and warmth map to FFmpeg filters in that order after the input-profile LUT. `lutIntensity` is reserved for creative LUT blending and must remain `0.0` until a creative LUT stage is added. Presets are starting points, and their appearance depends on the source footage.

The catalog's top-level `inputProfile` and `workingOutput` apply to the catalog as a whole. Supported values are `samsung-log` and `rec709` for input, and `rec709-sdr` for output. Changing these values changes the color pipeline for every listed preset. For `rec709` input, omit `--profile-lut`.

## Image filters

List available image filters with `evuedit --module evufilters --list`. Apply a filter with `evuedit --module evufilters --filter warm --file ./photo.jpg --output photo-warm.jpg`, or generate every filter variation with `evuedit --module evufilters --filter all --file ./photo.jpg --output photo.jpg`. Adjust effect intensity with `--strength 0-100`; tune `--exposure`, `--brightness`, `--contrast`, `--saturation`, `--temperature`, and `--tint` for image and color correction. In `all` mode the output is named `photo-<filter>.jpg` for each available filter. Resize with `--resize facebook-video`, `facebook-feed`, `facebook-square`, `facebook-reels`, or `facebook-link-preview` for the named Facebook placements; `--resize facebook` remains an alias for Reels. YouTube and Instagram sizes remain available. Convert with `--format webp`, and set JPEG/WebP quality with `--quality 85`. Supported image formats are JPEG, PNG, and WebP. Image filter definitions are kept in the versioned `image_filters.json` catalog. See the [image filter module guide](docs/modules/evufilters.md) for the catalog structure, effects, formats, and output settings.

## Thumbnail generation

Create YouTube, Instagram, and Facebook placement covers from a JSON layout template and a headline with `evuedit --module evuthumb --template street-food --platform facebook --file ./dish.jpg --headline "THE BEST STREET FOOD" --output thumbnail.jpg`. The `instagram-feed` placement provides a 1080×1350 (4:5) canvas; Facebook supports video (1280×720), feed (1080×1350), square (1080×1080), Reels (1080×1920), and link preview (1200×630) canvases. The twelve templates in `templates/` include `automotive-offer`, which accepts structured copy and remote icon/logo assets through `--content-file`. ImageMagick is required. See the [thumbnail module guide](docs/modules/evuthumb.md) for template settings and layout behavior.

## Google Ads image assets

Generate campaign image variants with `evuedit --module evuads --platform google --adtype performance_max --file ./product.jpg`. By default, each exact-size output keeps the full source image and fills unused space with a blurred source background. Choose `--padding auto` to sample and average the source's edge colors, `--padding '#f2ede7'` for a solid color, or `--fit crop` to center-crop. Files are named from the input stem, size, and ad type, such as `product_landscape_performance_max.jpg`, and written under `~/evueditout`. Add `--logo ./logo.png` to generate the campaign's logo asset sizes. See the [Google Ads module guide](docs/modules/evuads.md) for supported ad types and catalog behavior.

## Errors

The CLI reports errors for missing or unsupported options, unknown presets, landscape or square input, unavailable input/output paths, an output filename that is not MP4, an existing output file, missing profile LUT, or missing/failed FFmpeg/ffprobe. FFmpeg's diagnostic output is passed through to the terminal.

## Remove image backgrounds

Install the local inference runtime and default BiRefNet model with `./scripts/install-evubgrm.sh` from a source checkout, or `curl -fsSL https://raw.githubusercontent.com/evilprince/evuedit/main/scripts/install-evubgrm.sh | sh` after installing a release. The general model download is about 1 GB; choose `--model birefnet-general-lite` during setup for the smaller BiRefNet variant. Then create a transparent PNG with `evuedit --module evubgrm --file ./product.jpg --output product-cutout.png`. The module also supports non-recursive folders; see the [background remover guide](docs/modules/evubgrm.md) for model, edge-refinement, and setup details.

The `evuai` module selector includes `evubgrm`; for example, `evuai "remove the background from ./product.jpg"` suggests the corresponding CLI arguments and command. `evuai` prepares the command but does not execute it.

## Adding another tool

New editing features should be implemented as separate tools. Implement the `Tool` interface (`Name`, `Description`, and `Run`) and register the tool in `main.go`. Define that tool's flags in its own `Run` method using a dedicated `flag.FlagSet`. This keeps options such as trim ranges or resize dimensions scoped to the tool that uses them, while preserving the shared `evuedit --tool <name> ...` interface.

OpenAI function tool schemas for using a model to prepare CLI arguments are in [`tools/`](tools/README.md), with one strict `tools.json` per module. They describe parameters only; map the returned values to CLI flags and execute `evuedit` separately.

Build the planner as a separate executable with `go build -o evuai .`. Set `OPENAI_API_KEY`, then ask for a suggested command with `./evuai "make a warm thumbnail from ./dish.jpg with the headline FRESH OFF THE GRILL"`. By default, OpenAI can identify the right agents and modules. Use `--agent image`, `--agent video`, or `--agent inference` to constrain it to one agent, or `--agents image,inference` to combine image tools with enabled inference capabilities. Workflows can sequence compatible image and video modules. The image agent covers filters, background removal, thumbnails, and Google Ads; the video agent covers presets and motion; the inference agent exposes server-configured model capabilities such as image generation. Use `--session <name>` to preserve a short local context for follow-up requests. Limit module choices with `--module evuthumb,evufilters`, or select a model with `--model <model>` (the default is `OPENAI_MODEL` or `gpt-6.1-terra`). `evuai` prints the selected agents, tool arguments, and any structured workflow plan; it never runs the commands. When no module fits, it can use Hugging Face as a low-priority fallback if `HF_TOKEN` is set; see the [evuai guide](docs/modules/evuai.md).

To check module routing against OpenAI, run `./scripts/test-evuai-modules.sh ./evuai` after setting `OPENAI_API_KEY`. The script makes 12 API requests across six representative prompts and does not execute suggested commands.

To exercise server-side agent selection through the Node client, set `EVUEDIT_SERVER_URL` and `EVUEDIT_CLIENT_TOKEN`, then run [`examples/node-client-agent-cases.mjs`](examples/node-client-agent-cases.mjs). It covers automatic, image, video, inference, image-plus-inference, and image/video workflow prompts; see the [case notes](docs/node-client-agent-examples.md).

## Tests

Run the test suite with `go test ./...`. The test case list and a description of each case are in [TESTING.md](TESTING.md).

## Animated short videos

Create a silent, template-driven vertical video from a still image and headline with `evuedit --module evumotion --template food-promo --platform instagram --file ./dish.jpg --headline "FRESH FROM THE GRILL" --output food-promo.mp4`. Add `--foreground ./dish-cutout.png` to animate a transparent subject layer separately. FFmpeg is required; output is written under `~/evueditout`. See the [evumotion guide](docs/modules/evumotion.md).

## Folder batch processing

Image and video modules accept `--input-dir` to apply the same filter, preset, template, or background removal to supported files directly in a folder. For example, `evuedit --module evufilters --filter masala-glow --input-dir ./photos --output photos.jpg` or `evuedit --module evubgrm --input-dir ./photos`. Inputs are sorted, subfolders are not traversed, output collisions are checked before processing, and per-file failures are reported. See the individual module guides for accepted formats and output names.

## Processing server and client libraries

Start the authenticated Go job server by exporting a token, then running `evuedit serve --listen 127.0.0.1:8080 --data-dir ./evuedit-server-data`. It accepts multipart uploads, processes jobs in-process, streams job events over WebSockets, and returns result ZIP files. It supports sequential 2–5 step workflows across image and video agents; see the [workflow guide](docs/modules/workflows.md) and [server deployment/API docs](docs/server.md). A Node.js client package is in [`packages/node-client/`](packages/node-client/README.md), and a synchronous Python client package is in [`packages/python-client/`](packages/python-client/README.md). Docker and a single-replica Kubernetes manifest are also included.

The inference agent advertises enabled capabilities alongside the image and video agents. It supports image generation and long-form text generation through Hugging Face Inference Providers; the default text model is `Qwen/Qwen2.5-72B-Instruct`. Set `HF_TOKEN` on the server to enable inference capabilities. OpenAI can select inference with image or video agents when a task needs both. See the [inference module guide](docs/modules/evuinference.md) for model configuration, limits, and licensing notes.
