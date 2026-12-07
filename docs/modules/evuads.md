# Google Ads image generation with `evuads`

`evuads` creates deterministic Google Ads image assets from a source image using the dimensions in the embedded, versioned `ads_templates.json` catalog. By default it fits the full image inside each target canvas and fills the remaining space with a blurred background derived from the source. This preserves source content while producing the exact requested dimensions. The input file is preserved.

## Commands

```sh
evuedit --module evuads --list
evuedit --module evuads --platform google --adtype performance_max --file ./product.jpg
evuedit --module evuads --platform google --adtype performance_max --file ./product.jpg --logo ./brand.png
evuedit --module evuads --platform google --adtype performance_max --file ./product.jpg --padding auto
evuedit --module evuads --platform google --adtype demand_gen --file ./product.jpg --padding '#f2ede7'
evuedit --module evuads --platform google --adtype performance_max --file ./product.jpg --fit crop
```

Supported ad types are `performance_max`, `demand_gen`, `responsive_display`, `search_image_assets`, and `fixed_display`. The input `--file` generates image assets. Optional `--logo` generates logo assets from a separate source. Campaign logo entries are skipped when `--logo` is not supplied. `--output-dir` changes the output directory; by default files go under `~/evueditout`.

Output names follow `<source-stem>_<asset-id>_<adtype>.jpg`, for example `product_landscape_performance_max.jpg`. Existing files are never overwritten. All output paths are checked before rendering begins.

## Image fitting and padding

- `--fit pad` is the default. It scales the full, auto-oriented source image to fit inside each required asset size, centers it, and fills unused canvas space. This avoids cutting off image edges.
- `--padding blur` is the default for padded outputs. It creates a cover-sized, blurred copy of the source behind the complete fitted image.
- `--padding auto` samples the source's outer 5% edge strips, averages their colors, and uses the result as a solid background. Transparent edges are sampled against white.
- `--padding '#RRGGBB'` uses a specified solid background color. Quote the value in shells where `#` starts a comment.
- `--fit crop` retains the earlier behavior: scale to cover the target, then center-crop. Padding options are ignored in crop mode.

The image aspect ratio determines how much padding is needed. If source and target ratios match, the source fills the canvas without extra padding. `--fit pad` keeps the entire source visible but does not detect or reposition a subject within it.

## Catalog

`ads_templates.json` has a top-level version, platform, shared JPEG output configuration, campaign map, and fixed display specification. Each campaign asset defines an ID, type, width, and height, plus optional ratio, minimum dimensions, required status, recommended count, maximum count, and safe area. Campaign copy constraints are retained in the catalog for future copy validation. `fixed_display` sizes are rendered by selecting `--adtype fixed_display` and use that section's tighter 150 KB limit.

The shared output configuration uses JPEG, quality 90, sRGB, and a 5 MB maximum. Assets larger than that limit are removed and reported with a suggestion to lower quality or dimensions. Google recommends keeping important content within the center 80% when a `safeArea` is defined; the tool does not inspect or reposition image content to enforce that guidance.

## Errors and dependencies

The module reports unsupported platform/ad type, missing input, unsupported image format, invalid catalog entries, existing outputs, missing ImageMagick, and rendered files over the configured size limit. Supported inputs are JPEG, PNG, and WebP. ImageMagick is required; install it with `scripts/install-imagemagick.sh` or configure `EVU_IMAGEMAGICK_PATH`.
