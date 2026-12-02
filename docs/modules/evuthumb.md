# Thumbnail generation with `evuthumb`

`evuthumb` creates a still image for YouTube, Instagram, or Facebook placements from a source photo, a JSON layout template, and headline text. Rendering is deterministic: the original subject is kept, while cover crop, gradient, accent bar, shadow, and text are drawn by ImageMagick. Generative AI is not required.

## Requirements

- ImageMagick (`magick` preferred; a verified ImageMagick `convert` command is also accepted)
- JPEG, PNG, or WebP source image
- A system font family known to ImageMagick, or a font file referenced by the template

Install ImageMagick with `./scripts/install-imagemagick.sh`, or let `./scripts/install.sh` offer to install it. You can point to a nonstandard executable with `EVU_IMAGEMAGICK_PATH=/path/to/magick`.

## List templates

```sh
evuedit --module evuthumb --list
evuedit --module evuthumb --help
```

Every template provides YouTube (1280×720), Instagram (1080×1920), and Facebook placement canvases: `facebook-video` (1280×720, 16:9), `facebook-feed` (1080×1350, 4:5), `facebook-square` (1080×1080, 1:1), `facebook-reels` (1080×1920, 9:16), and `facebook-link-preview` (1200×630, 1.91:1). `--platform facebook` remains an alias for `facebook-reels`.

## Generate one thumbnail

```sh
evuedit --module evuthumb \
  --template street-food \
  --platform youtube \
  --file ./dish.jpg \
  --headline "THE BEST STREET FOOD" \
  --output street-food.jpg
```

The headline can contain spaces when quoted in the shell. Use `--platform` with any canvas name above. For example, use `facebook-feed` for a 4:5 feed image.

## Generate from a headline file

Create a UTF-8 file with one headline per line. Empty lines are ignored.

```text
BEST STREET FOOD IN TOWN
TRY THIS SPICY DISH
OUR FAVORITE NIGHT MARKET
```

Run:

```sh
evuedit --module evuthumb \
  --template street-food \
  --platform facebook \
  --file ./dish.jpg \
  --headlines-file ./headlines.txt \
  --output street-food.jpg
```

The CLI preflights all headlines and destination names before rendering. Multiple headlines produce numbered files such as `street-food-001.jpg` and `street-food-002.jpg`. It refuses to overwrite any existing destination.

## Template catalog

The versioned base catalog is [`thumb_templates.json`](../../thumb_templates.json). The CLI also embeds each JSON template in [`templates/`](../../templates/) and merges them by ID; a file in that folder replaces a base catalog entry with the same ID. Rebuild `evuedit` after editing either source. The templates folder provides twelve distinct templates.

Four templates accept additional content on the command line:

```sh
evuedit --module evuthumb --template food-comparison --platform youtube \
  --file ./budget-dish.jpg --compare-file ./premium-dish.jpg \
  --headline "BUDGET OR PREMIUM" --output comparison.jpg

evuedit --module evuthumb --template food-deal --platform instagram \
  --file ./dish.jpg --headline "GREAT FOOD UNDER 500" --price 499 --output deal.jpg

evuedit --module evuthumb --template restaurant-review --platform youtube \
  --file ./dish.jpg --headline "A HIDDEN GEM IN MUMBAI" \
  --secondary-text "Bandra, Mumbai · 4.8/5" --output review.jpg

evuedit --module evuthumb --template game-review --platform youtube \
  --file ./skatepark-background.jpg --headline "THE HYPE IS REAL" \
  --secondary-text "FIRST IMPRESSIONS" --output skate-review.jpg
```

The comparison template requires `--compare-file`; the food-deal template requires `--price`; and the restaurant-review and game-review templates require `--secondary-text`. Other templates reject those options. Template fonts in `assets/fonts/` fall back to a common installed system font when the bundled example font is absent.

Available template IDs are `automotive-offer`, `cafe-coffee`, `dessert`, `fine-dining`, `food-challenge`, `food-comparison`, `food-deal`, `game-review`, `instagram-cover`, `restaurant-review`, `street-food`, and `youtube-review`. `--list` prints their descriptions. The JSON settings control cover or split-cover cropping, directional gradients, headline placement and safe areas, labels, optional panels and borders, text outlines, comparison labels, and JPEG export quality. Split comparison uses the two supplied images, one on each side.

## Structured JSON content

Use `--content-file` with the `automotive-offer` template to supply brand, headline emphasis colors, body copy and highlight, palette, and annotation data in one JSON file. `instagram-feed` creates a 1080×1350 (4:5) image. See [`examples/sahelo-content.json`](../../examples/sahelo-content.json).

```sh
evuedit --module evuthumb --template automotive-offer --platform instagram-feed \
  --file ./clean-generated-artwork.png --content-file ./sahelo-content.json \
  --output sahelo.jpg
```

The input artwork should not already contain the text or logo from the JSON, or the overlay will duplicate it. `main_object` and `document_type` describe the artwork for downstream image-generation workflows; `evuthumb` itself composes a supplied image and does not generate or isolate objects.

### Add remote logos and image assets

Structured content can include up to ten HTTPS image URLs. Coordinates and dimensions are normalized from `0` to `1` relative to the output canvas. Assets are composited in ascending `z_index` order, then the text layer is drawn over them.

```json
"assets": [
  {
    "type": "logo",
    "src": "https://cdn.example.org/sahelo-logo.svg",
    "position": {"x": 0.06, "y": 0.04},
    "size": {"width": 0.28, "height": 0.09},
    "fit": "contain",
    "opacity": 1,
    "z_index": 10
  },
  {
    "type": "icon",
    "src": "https://cdn.example.org/vehicle-check.png",
    "position": {"x": 0.24, "y": 0.57},
    "size": {"width": 0.12, "height": 0.12},
    "fit": "contain"
  }
]
```

Supported asset formats are SVG, PNG, JPEG, and WebP. SVGs with scripts, external references, or active content are rejected. Downloads require public HTTPS hosts, are limited to 8 MB each, and follow at most three HTTPS redirects. `fit` is `contain` by default; `cover` crops to fill the specified box. Omitted opacity defaults to `1`.

The `game-review` template adapts a bold gaming-thumbnail layout with a right-positioned subject, large outlined headline on the left, `GAME PREVIEW` label, and bottom-left secondary caption.

The renderer adds text and layout effects over one source image. It does not create or layer separate characters or other foreground cutouts, so provide a source image that already contains the desired subjects if that composition is needed.

The initial template requests the `sans-serif` font. The CLI first resolves that default to a common installed font file on macOS or Linux, then falls back to ImageMagick's font lookup. A template can instead name a font family or a font file; absolute paths are used directly and relative paths resolve from the current working directory. Ensure any custom font is installed on the machine running the CLI.

## Layout and headline behavior

- `imageMode: cover` scales the source to fill the canvas and crops excess pixels. `subjectPosition` selects the crop anchor (`left`, `center`, or `right`).
- The `left-to-right` gradient darkens the headline side and fades toward transparency; `none` disables it.
- `left-to-right-soft`, `bottom-up`, and `bottom-up-soft` select alternate gradient directions and falloff.
- Labels, price and subtitle badges, panel overlays, borders, text outlines, and split-image dividers render when enabled by the template.
- Headline positions include left/center/right, top-center, and bottom-left. Template safe-area ratios keep text away from platform UI regions.
- Text wraps on word boundaries within the template word and line limits. ImageMagick measures the actual font, and the CLI reduces point size until the headline fits. If it cannot fit at the minimum size, it errors before rendering any image.
- The accent color is drawn as a vertical bar alongside the headline. The optional shadow is rendered behind the headline.
- Export is JPEG in sRGB at the template's configured quality (92 for the initial template).

## Output and errors

Output is always written under `~/evueditout`; `--output` must be a JPEG filename only. The CLI creates the directory when needed. It leaves the input unchanged and rejects existing output files and input/output collisions.

The module reports errors for unknown templates or platforms, unsupported input formats, invalid headline sources, too many words, headlines that cannot fit, unavailable fonts, missing or failed ImageMagick commands, and existing outputs. For a nonstandard ImageMagick installation, set `EVU_IMAGEMAGICK_PATH` to the executable path.

## Create thumbnails from a folder

Use `--input-dir` instead of `--file` to apply the same template, platform, headline, and optional template inputs to each supported image:

```sh
evuedit --module evuthumb --template street-food --platform instagram \
  --input-dir ./dish-photos --headline "BEST STREET FOOD" --output thumbnails.jpg
```

Supported direct inputs are JPEG, PNG, and WebP; subfolders are not traversed. Files are processed in case-insensitive alphabetical order, and unsupported regular files are reported and skipped. Each image produces `<input-stem>-<template-id>.jpg`. When using `--headlines-file`, each image produces the template's numbered headline variations, for example `dish-street-food-001.jpg`. The same headline list is reused for every input image. All output names are checked before rendering; a collision or existing file stops the batch before any thumbnail is created. Rendering failures are reported per file while later images continue.
