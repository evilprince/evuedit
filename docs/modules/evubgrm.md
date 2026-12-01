# Background removal with `evubgrm`

`evubgrm` removes the background from a still image and exports a transparent PNG cutout. It runs locally through the `rembg` CPU runtime; source images are not uploaded to a cloud service.

## Install the runtime and model

The release binary does not bundle Python, rembg, or model weights. Install them in an isolated Python environment and download the default model with:

```sh
./scripts/install-evubgrm.sh
```

The script requires Python 3.11, 3.12, or 3.13. It installs `rembg[cpu,cli]` into `~/.local/share/evuedit/rembg-venv` and downloads the BiRefNet general model into `~/.local/share/evuedit/rembg-models`. The general model is about 1 GB and offers higher quality at the cost of more disk space and slower CPU inference. Use `./scripts/install-evubgrm.sh --model birefnet-general-lite` for a smaller BiRefNet model. The runtime also retains `u2net` and `u2netp` options. Models are cached locally and are not downloaded again unless removed.

The BiRefNet project identifies its code and released weights as MIT licensed. The required copyright and license notice is included in `third_party/BiRefNet-LICENSE.txt` and in the server image. The `rembg` software has its own license. U²-Net models remain available as alternatives. [BiRefNet model card](https://huggingface.co/ZhengPeng7/BiRefNet) · [BiRefNet project](https://github.com/ZhengPeng7/BiRefNet) · [rembg model list](https://github.com/danielgatis/rembg)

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

- `--model birefnet-general` — default higher-quality BiRefNet model; larger download and slower CPU inference.
- `--model birefnet-general-lite` — smaller BiRefNet model.
- `--model u2net` or `--model u2netp` — legacy model alternatives; `u2netp` is the smallest and quickest.
- `--decontaminate` — reduce source-background color fringing around soft edges. Enabled by default.
- `--alpha-matting` — refine soft edges such as hair or fur. This is slower; it takes precedence over decontamination.
- `EVU_REMBG_PATH` — override the `rembg` executable path when it is installed outside the default virtual environment or `PATH`.
- `EVU_REMBG_HOME` — override the model cache directory. The default is `~/.local/share/evuedit/rembg-models`.

## Errors and limitations

The module reports unsupported image formats, invalid input folders, output collisions, missing `rembg`, model download or inference failures, and incomplete output files. CPU inference can take time, especially for high-resolution images and alpha matting. The model may miss fine structures or confuse foreground and background in difficult images; inspect cutouts before using them in production layouts.

For a nonstandard runtime installation, set `EVU_REMBG_PATH=/path/to/rembg`. To pre-download a model without installing the runtime again, activate the rembg environment and run `rembg d birefnet-general` (or another supported model) with `REMBG_HOME` set to the model cache path.
