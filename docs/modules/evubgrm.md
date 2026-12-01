# Background removal with `evubgrm`

`evubgrm` removes the background from a still image and exports a transparent PNG cutout. It runs locally through the `rembg` CPU runtime; source images are not uploaded to a cloud service.

## Install the runtime and model

The release binary does not bundle Python, rembg, or model weights. Install them in an isolated Python environment and download the default model with:

```sh
./scripts/install-evubgrm.sh
```

The script requires Python 3.11, 3.12, or 3.13. It installs `rembg[cpu,cli]` into `~/.local/share/evuedit/rembg-venv` and downloads the Apache-2.0 U²-Net model into `~/.local/share/evuedit/rembg-models`. This model is about 176 MB. Use the lighter model instead with `./scripts/install-evubgrm.sh --model u2netp`; it is also available as a runtime option. Models are cached locally and are not downloaded again unless removed.

The rembg code is MIT licensed, while model weights have separate licenses. This module only offers the U²-Net `u2net` and `u2netp` models, whose upstream repository is Apache-2.0. It does not select rembg's BRIA model, which has separate commercial-use terms. [rembg project](https://github.com/danielgatis/rembg) · [U²-Net license](https://github.com/xuebinqin/U-2-Net)

## Remove one image background

```sh
evuedit --module evubgrm \
  --file ./product.jpg \
  --output product-cutout.png
```

Accepted input formats are JPEG, PNG, and WebP. Output must be a PNG filename because alpha transparency is preserved in PNG. Outputs are written under `~/evueditout`; the module refuses to overwrite an existing file or the source image.

## Process a folder

```sh
evuedit --module evubgrm --input-dir ./photos
```

The module processes supported files directly inside the folder in case-insensitive alphabetical order; it does not traverse subfolders. Each output is named `<input-stem>-cutout.png` in `~/evueditout`. Unsupported files are ignored. Before inference, the module checks for duplicate output names and existing files so it will not overwrite results. A per-image failure is reported while other images continue.

## Options

- `--model u2net` — general-purpose model and default. Higher quality than the lightweight alternative, with a larger download and slower CPU inference.
- `--model u2netp` — smaller, faster model; first use downloads its model if it was not installed by the setup script.
- `--decontaminate` — reduce source-background color fringing around soft edges. Enabled by default.
- `--alpha-matting` — refine soft edges such as hair or fur. This is slower; it takes precedence over decontamination.
- `EVU_REMBG_PATH` — override the `rembg` executable path when it is installed outside the default virtual environment or `PATH`.
- `EVU_REMBG_HOME` — override the model cache directory. The default is `~/.local/share/evuedit/rembg-models`.

## Errors and limitations

The module reports unsupported image formats, invalid input folders, output collisions, missing `rembg`, model download or inference failures, and incomplete output files. CPU inference can take time, especially for high-resolution images and alpha matting. The model may miss fine structures or confuse foreground and background in difficult images; inspect cutouts before using them in production layouts.

For a nonstandard runtime installation, set `EVU_REMBG_PATH=/path/to/rembg`. To pre-download a model without installing the runtime again, activate the rembg environment and run `rembg d u2net` or `rembg d u2netp` with `REMBG_HOME` set to the model cache path.
