# Vehicle damage detection with `evudamage`

`evudamage` detects visible body damage in vehicle photos with a local YOLO model and writes an annotated image plus a JSON report. Results are **assistive**: every report has `requiresHumanReview: true`, and a person should confirm findings before they are relied on.

## Install

```sh
./scripts/install-evudamage.sh
```

This creates a Python venv at `~/.local/share/evuedit/damage-venv`, installs `ultralytics`, and downloads the weights to `~/.local/share/evuedit/damage-models/trained.pt`. Python 3.10–3.13 is required. Use `--weights-file PATH` to supply weights you already have, or `--runtime-only` to skip the model. The default weights come from [ReverendBayes/YOLO11m-Car-Damage-Detector](https://github.com/ReverendBayes/YOLO11m-Car-Damage-Detector).

Overrides: `EVU_DAMAGE_PYTHON` (interpreter), `EVU_DAMAGE_VENV` (venv folder), `EVU_DAMAGE_WEIGHTS` (weights file) or `--weights`.

> **Licensing:** Ultralytics is AGPL-3.0 unless you hold an enterprise licence, and the default weights were fine-tuned on a third-party dataset (CarDD). Review both before commercial use. The detector is isolated behind this module so the model can be replaced.

## Usage

```sh
evuedit --module evudamage --file ./front-left.jpg --output car1
evuedit --module evudamage --input-dir ./inspection-photos --conf 0.4
```

- `--file` with `--output <name>` writes `<name>.json` and `<name>-annotated.jpg` to `~/evueditout`.
- `--input-dir` processes supported images (JPEG, PNG, WebP) directly in a folder, writing `<stem>-damage.json` and `<stem>-damage-annotated.jpg` for each. One failing image is reported and the rest continue.
- `--conf` sets the minimum confidence (0.01–1, default 0.25).
- Existing outputs are never overwritten, and all names are checked before inference starts.

## Report format

```json
{
  "version": "1.0",
  "source": "car.jpg",
  "model": "trained.pt",
  "confidenceThreshold": 0.25,
  "image": { "width": 1920, "height": 1080 },
  "detections": [{ "class": "dent", "confidence": 0.9, "bbox": [x1, y1, x2, y2] }],
  "summary": { "dent": 1, "scratch": 2 },
  "annotatedImage": "car1-annotated.jpg",
  "requiresHumanReview": true,
  "disclaimer": "..."
}
```

`bbox` is in source-image pixels. Detections are sorted by confidence. Classes are `dent`, `scratch`, `crack`, `shattered_glass`, `broken_lamp`, and `flat_tire`.

## Accuracy notes

The model's author reports strong results for shattered glass and flat tires, and weaker results for dents (recall about 0.52) and cracks (mAP50 about 0.62), measured on its own test split. Validate on your own photos before depending on it. The function schema for planners is in [`tools/evudamage/tools.json`](../../tools/evudamage/tools.json); The `evuai` planner includes this module under the `damage` agent (for example `evuai --agent damage "check ./car.jpg for damage"`); it prints the `evuedit --module evudamage ...` command and never runs it. Workflows do not include this module (see Server jobs below).

## Server jobs

`evudamage` is a separate `damage` agent, like `evuinference`. The server advertises it in `/v1/capabilities` only when its machine has the damage runtime and model weights (`scripts/install-evudamage.sh`). Submit one vehicle photo per job:

```js
const job = await client.submitJob({
  module: 'evudamage',
  options: { file: null, input_dir: null, output: null, conf: null, output_dir: null },
  files: { file: './car.jpg' }
});
```

The server chooses job-scoped output names. The job result has two files: `<jobid>-output.json` (the report, returned inline as `rawData`, with a one-line `answer`) and `<jobid>-output-annotated.jpg` (the numbered, colour-coded image, uploaded to Bunny when CDN credentials are configured, otherwise served from the job file URL). Folder input (`input_dir`) is CLI-only and is rejected in server jobs. The module is not part of workflows because its report and annotated image are not a transformation step another module can consume. There is no per-token daily limit, because detection runs on the server's own CPU.

The report's `answer` field is a one-sentence summary such as "Detected 3 damage region(s): 2 dent, 1 scratch. Automated results need human review." Each detection also has `id` (the number drawn on the image), `areaPercent`, and a `size` bucket (small, medium, large) based only on how much of the photo the box covers; it is not a severity or repair estimate.

