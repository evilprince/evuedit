# Test cases

Run the project test suite from the repository root:

```sh
go test ./...
```

For a real FFmpeg end-to-end check using the included portrait fixture, run:

```sh
sh scripts/test-sample.sh
```

The script builds a temporary CLI binary, applies `masala-gold` to `examples/testdata/sample-portrait.mp4` as Rec.709 input, and checks for H.264, `yuv420p`, and 720x1280 output. It uses and removes a temporary home/output folder. The fixture source and checksum are recorded in `examples/testdata/README.md`.

The tests use Go's standard library. Motion and preset execution is checked with small fake `ffmpeg` and `ffprobe` executables, so tests do not encode real video or require FFmpeg to be installed. The fake executable tests use a POSIX shell, matching the project's Linux and macOS targets.

## Live `evuai` module routing check

To check real OpenAI module selection and argument suggestions, build `evuai`, set `OPENAI_API_KEY` in the current shell, and run:

```sh
go build -o evuai .
export OPENAI_API_KEY='your-api-key'
./scripts/test-evuai-modules.sh ./evuai
```

This live smoke suite tests six representative prompts against the unrestricted module list. It makes two API requests per prompt (12 total), checks the selected module and that a CLI command was produced, and prints each suggestion. It never executes those commands. API errors, rate limits, or routing mismatches count as failures. Use `EVUAI_TEST_DELAY=10` to space out the prompt runs more.

## CLI dispatch (`main_test.go`)

| Test case | Purpose |
| --- | --- |
| `TestExtractToolKeepsToolOptionsAndSupportsEqualsSyntax` | Confirms the global dispatcher accepts `--tool=name` and forwards all tool-specific arguments unchanged. |
| `TestRunSupportsPresetsModuleAliasAndDetailedHelp` | Confirms `--module presets --help` selects the preset module and prints preset descriptions, tags, and color parameter values. |
| `TestRunDispatchesToEvufiltersModule` | Confirms `--module evufilters --help` reaches the image filter tool and displays its options. |
| `TestRunDispatchesToEvuthumbModule` | Confirms `--module evuthumb --help` reaches the thumbnail module. |
| `TestExtractToolRejectsDuplicateSelectors` | Confirms ambiguous repeated `--tool`/`--module` selectors are rejected. |
| `TestRunDispatchesToSelectedTool` | Confirms the selected registered tool receives its own arguments and runs. |
| `TestRunRejectsUnknownToolAndRequiresSelector` | Confirms unknown tools and commands without a tool/module selector return clear errors. |

## Preset tool (`preset_test.go`)

| Test case | Purpose |
| --- | --- |
| `TestPresetToolHelpListsAvailablePresets` | Confirms help shows command syntax, the Samsung Log LUT option, and all catalog preset names. |
| `TestPresetCatalogLoadsVersionedSamsungLogPresets` | Confirms the catalog version, input/output profiles, all nine preset IDs, and exact `masala-gold` values. |
| `TestUseCaseCatalogMatchesPresetsByTags` | Confirms versioned tag/use-case catalog loading, valid cross-catalog tag references, all-tags matching behavior, and rejection of unknown preset tags. |
| `TestPresetToolListsUseCasesAndRecommendations` | Confirms use cases and tags are discoverable, matching presets are listed, unknown use cases fail clearly, and conflicting discovery flags are rejected. |
| `TestPresetFilterMapsCreativeControls` | Confirms the profile LUT stage comes before exposure, contrast/saturation, tone-curve, and warmth adjustments, and Rec.709 input skips the LUT. |
| `TestPresetToolListsPresetsAndRequiresProfileLUT` | Confirms users can list catalog entries and that Samsung Log work cannot silently skip its required technical conversion. |
| `TestPresetToolValidatesPresetAndRequiredPaths` | Confirms unknown presets and missing input/output paths are rejected. |
| `TestPresetToolRejectsLandscapeAndNonMP4Output` | Confirms Shorts processing rejects landscape input and non-MP4 output names. |
| `TestPresetToolRejectsUnsafeOrUnavailablePaths` | Confirms output names cannot escape `~/evueditout`, the input cannot also be the output, existing output is not overwritten, and a missing input fails. |
| `TestPresetToolRunsFFmpegWithSelectedFilter` | Uses fake FFmpeg/ffprobe programs to confirm portrait probing, color filter selection, H.264/AAC Shorts encoding defaults, fixed output directory, progress reporting configuration, success message, and per-run Rec.709 override without encoding video. |

## Image filter tool (`image_test.go`)

| Test case | Purpose |
| --- | --- |
| `TestImageFilterHelpAndList` | Confirms module help and `--list` show the available named image effects. |
| `TestImageFilterCatalogLoadsVersionedDefinitions` | Confirms the embedded JSON catalog loads its filter properties and rejects unsupported versions, duplicate IDs, and missing filter graphs. |
| `TestImageFilterPropertyCatalogPreservesFoodLooks` | Confirms filter property values map to exposure, color, and texture stages. |
| `TestImageFilterToolValidatesFilterPathsAndFormats` | Confirms unknown filters, missing required arguments, unsupported formats, and unsafe output paths fail before encoding. |
| `TestImageFilterToolRunsFFmpegAndDoesNotOverwrite` | Uses fake FFmpeg/ffprobe programs to verify filter graph selection, Facebook placement resize dimensions, explicit WebP conversion and quality, fixed output folder, success reporting, and existing-output protection. |
| `TestImageResizePresetsIncludePlatformDimensions` | Confirms YouTube maps to 1280×720 and Instagram/Facebook Reels map to 1080×1920, and the five Facebook image placements map to their named dimensions. |
| `TestImageFilterAllGeneratesOneNamedOutputPerFilter` | Uses fake FFmpeg/ffprobe programs to confirm `--filter all` runs each filter and writes a distinct suffixed output for each. |
| `TestImageFilterAllChecksEveryOutputBeforeProcessing` | Confirms an existing destination anywhere in an `all` batch prevents every encoding run before partial output is created. |

## Thumbnail tool (`thumb_test.go`)

| Test case | Purpose |
| --- | --- |
| `TestThumbTemplateCatalogValidation` | Confirms all twelve JSON template files are embedded, imported `street-food` overrides the base entry, YouTube/Instagram/Facebook canvas dimensions load, and malformed catalog versions or duplicate IDs are rejected. |
| `TestThumbHeadlineWrappingAndBatchNames` | Confirms wrapping preserves all headline words and batch output filenames are numbered deterministically. |
| `TestThumbToolHelpListAndHeadlineValidation` | Confirms help/template discovery and mutually exclusive headline sources and template word limits. |
| `TestImportedThumbTemplatesRequireTheirDynamicInputs` | Confirms comparison, deal, and restaurant templates require the second image, price, and subtitle input respectively. |
| `TestReadThumbHeadlines` | Confirms headline files are read in order, with whitespace trimmed and blank lines ignored. |
| `TestThumbRenderingInvokesImageMagickLayers` | Uses a fake ImageMagick executable to verify Facebook Reels canvas sizing, cover sizing, gradient composition, headline rendering, sRGB/JPEG export, and output reporting. |

The existing real ImageMagick render checks cover the original template set, including comparison, deal, and review cases with their required inputs. The unit renderer check additionally verifies the Facebook Reels 1080×1920 canvas.

## Bunny CDN and structured content (`bunny_test.go`)

| Test case | Purpose |
| --- | --- |
| `TestBunnyConfigFromEnvironment` | Confirms publishing is disabled without settings, complete settings load, partial settings and non-HTTPS endpoints fail. |
| `TestBunnyObjectAndPublicURLPaths` | Confirms storage object paths and public CDN URLs are escaped and assembled correctly. |
| `TestUploadJobImagesSendsBinaryAndReturnsCDNURL` | Uses a TLS test server to verify Bunny receives a binary PUT with AccessKey/content type and that only image outputs receive CDN URLs. |
| `TestStructuredContentAcceptsAssetsAndRejectsUnsafePlacement` | Confirms valid HTTPS assets parse and normalized placement outside the canvas is rejected. |
| `TestThumbAssetURLValidation` | Confirms HTTP, credentials, and loopback asset URLs fail, and checks SVG active/external-content rejection. |
| `TestServerJobSnapshotIncludesCDNResultURLs` | Confirms CDN URLs appear in a server job snapshot. |
| `TestEvuthumbPlannerSchemaIncludesStructuredContentAndCDNDescription` | Confirms `evuai` receives the new structured template/placement fields and the server accepts `content_file` uploads. |

### Optional real ImageMagick integration check

The unit test uses a fake executable so it is fast and deterministic. With ImageMagick installed, verify the actual renderer and font setup against a real source photo:

```sh
evuedit --module evuthumb --template street-food --platform youtube \
  --file ./dish.jpg --headline "THE BEST STREET FOOD" --output thumb-smoke.jpg
magick identify "$HOME/evueditout/thumb-smoke.jpg"
```

Expected output is a JPEG with `1280x720` dimensions and sRGB color. Repeat with `--platform instagram` or `--platform facebook-reels` and a distinct output filename to verify the `1080x1920` vertical canvas. The `facebook` alias selects the same canvas. Use `facebook-video`, `facebook-feed`, `facebook-square`, or `facebook-link-preview` to check their respective canvases. This check also catches ImageMagick font lookup differences that the fake executable cannot detect.


## Motion tool (`motion_test.go`)

| Test case | Purpose |
| --- | --- |
| `TestMotionTemplateCatalogValidation` | Confirms the embedded versioned catalog loads its starter template and vertical canvas. |
| `TestMotionFilterGraphSelectsTemplateAnimations` | Confirms the template-selected headline fade and independent subject float are compiled into the FFmpeg filter graph. |
| `TestMotionToolRunsFFmpegAndWritesOutput` | Uses fake FFmpeg to verify foreground compositing, animated text, H.264/yuv420p silent MP4 settings, and output location. |
| `TestMotionToolValidatesArgumentsAndOutput` | Confirms missing arguments, unsupported platforms, directory traversal, and non-MP4 output names fail before processing. |

## Folder batch processing (`batch_test.go` and module tests)

| Test case | Purpose |
| --- | --- |
| `TestFolderBatchSortsFilesSkipsUnsupportedAndContinuesFailures` | Confirms direct-file discovery, case-insensitive ordering, unsupported-file reporting, and continued processing after a per-file failure. |
| `TestFolderBatchPreflightsAllOutputsAndRejectsMixedInputModes` | Confirms duplicate derived output names and simultaneous `--file`/`--input-dir` are rejected before processing. |
| `TestPresetFolderBatchAppliesPresetToEachVideo` | Uses fake FFmpeg/ffprobe tools to verify preset reuse, video ordering, output naming, and unsupported-file reporting. |
| `TestImageFilterFolderBatchCreatesStableNames` | Uses fake FFmpeg/ffprobe tools to verify filter reuse, image ordering, output naming, and skipped files. |
| `TestThumbFolderBatchAppliesTemplateAndHeadline` | Uses fake ImageMagick to verify one template/headline is applied to each image with source-based names. |
| `TestMotionFolderBatchCreatesOneVideoPerImage` | Uses fake FFmpeg to verify one same-template video is generated per still image. |

## WebSocket server and Node client (`server_websocket_test.go`)

The Go server tests authenticate WebSocket handshakes, exchange planner messages, replay job events, and verify subscriptions are removed on disconnect. When Node.js and the Node client dependencies are installed, `go test ./...` also launches the Node client against the Go server to cover planner requests and event-stream disconnect cleanup. Those cross-language cases skip when Node or its dependencies are unavailable.

The Node client package has its own protocol tests for bearer authentication, session forwarding, abort handling, and remote disconnects:

```sh
cd packages/node-client
npm install
npm test
```
