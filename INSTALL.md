# Install evuedit

The easiest way to install evuedit is to download a prebuilt release. This works on 64-bit macOS and Linux, including Apple Silicon and ARM64 Linux, and does not require Go.

## Install the latest release

Open Terminal and run:

```sh
curl -fsSL https://raw.githubusercontent.com/evilprince/evuedit/main/scripts/install-release.sh | sh -s -- --with-ffmpeg --with-imagemagick --with-evubgrm
```

This installs both executables and the FFmpeg, ImageMagick, and local background-removal dependencies in one command. BiRefNet's roughly 1 GB model download runs in the background after the Python runtime is installed, so you can use other modules while it downloads. Background removal becomes available when the model is ready. Its progress is recorded in `~/.local/share/evuedit/rembg-birefnet-general-download.status` and `~/.local/share/evuedit/rembg-birefnet-general-download.log`.

To install a specific release, pass its tag to the installer:

```sh
curl -fsSL https://raw.githubusercontent.com/evilprince/evuedit/main/scripts/install-release.sh | sh -s -- --version v0.2.0
```

The installer downloads the matching macOS or Linux package, checks its SHA-256 checksum, installs `evuedit` and `evuai` to `~/.local/bin`, and creates `~/evueditout` for generated files. If dependencies are missing, it offers to install FFmpeg and ImageMagick using your system package manager, and offers the local BiRefNet runtime. Package installation may ask for your administrator password. Use `--with-ffmpeg`, `--with-imagemagick`, and `--with-evubgrm` to install dependencies without prompts; use corresponding `--without-*` options to skip them. To install all dependencies without prompts:

```sh
curl -fsSL https://raw.githubusercontent.com/evilprince/evuedit/main/scripts/install-release.sh | sh -s -- --with-ffmpeg --with-imagemagick --with-evubgrm
```

Go is not needed to run a prebuilt release. During installation, the installer detects your shell and adds the install directory to its startup file (`.zshrc`, Bash's startup file, or Fish config). This is safe to run more than once. Open a new terminal window after installation for the updated `PATH` to take effect; the installer cannot change the environment of a terminal that is already open.

Confirm the installation:

```sh
evuedit --help
evuai --help
```

The `evuai` CLI needs `HF_TOKEN` and the enabled `generate_text` capability. It selects a module, prepares arguments, logs the equivalent `evuedit` command, and executes the selected module by default. Use `--plan-only` to skip execution. Google Ads uploads require an explicit submit/upload request; pending asset batches can be uploaded or rejected across turns with the same `--session` name. See the [evuai guide](docs/modules/evuai.md).

## Install external tools

The evuedit executable is self-contained, but media processing uses these separate programs:

- FFmpeg, including `ffmpeg` and `ffprobe`, for video presets, image filters, and animated videos.
- ImageMagick, with the `magick` command, for thumbnail generation. The release installer can offer to install it or install it directly with `--with-imagemagick`.
- Python 3.11–3.13 for local background removal. The all-in-one release installer adds the rembg runtime and downloads the BiRefNet general model in the background (about 1 GB).

To install or refresh the local runtime and model separately, use:

```sh
curl -fsSL https://raw.githubusercontent.com/evilprince/evuedit/main/scripts/install-evubgrm.sh | sh
```

The release installer can offer to install FFmpeg and ImageMagick. The dependency scripts are also available from a source checkout.

## Install from source

To build the current source yourself, install Go 1.22 or later and run:

```sh
git clone https://github.com/evilprince/evuedit.git
cd evuedit
./scripts/install.sh
```

This source installer builds both executables locally. Use `./scripts/install-imagemagick.sh` for ImageMagick or `./scripts/install-evubgrm.sh` for the optional background-removal runtime and model.

## Uninstall

Remove the installed executable:

```sh
rm "$HOME/.local/bin/evuedit"
```

The `~/evueditout` folder contains your generated media and is left untouched.

## Release maintainer notes

After merging code to `main`, create and push a version tag to publish a release:

```sh
git tag v0.2.0
git push origin v0.2.0
```

GitHub Actions builds archives for macOS Intel, Apple Silicon, Linux x86_64, and Linux ARM64, creates `SHA256SUMS`, and publishes them to GitHub Releases. Once a release exists, users can install it with the command above. The repository must be public for anyone to download its releases without signing in.
