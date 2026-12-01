#!/bin/sh
set -eu

repo='evilprince/evuedit'
install_dir=${EVUEDIT_INSTALL_DIR:-"${HOME}/.local/bin"}
version=${EVUEDIT_VERSION:-latest}
ffmpeg_mode=prompt
imagemagick_mode=prompt
evubgrm_mode=prompt
case "$0" in
	sh|-sh|bash|-bash) script_dir= ;;
	*) script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" 2>/dev/null && pwd || true) ;;
esac

usage() {
	cat <<'EOF'
Install the prebuilt evuedit CLI from GitHub Releases.

Usage: scripts/install-release.sh [--version latest|TAG] [--install-dir PATH]
       [--with-ffmpeg | --without-ffmpeg] [--with-imagemagick | --without-imagemagick]
       [--with-evubgrm | --without-evubgrm]

Options:
  --version TAG       Install a release tag such as v0.2.0 (default: latest).
  --install-dir PATH  Install the binary here (default: ~/.local/bin).
  --with-ffmpeg       Install FFmpeg if missing using the system package manager.
  --without-ffmpeg    Skip the FFmpeg install prompt.
  --with-imagemagick  Install ImageMagick if missing using the system package manager.
  --without-imagemagick  Skip the ImageMagick install prompt.
  --with-evubgrm         Install the local rembg runtime and BiRefNet model.
  --without-evubgrm      Skip the background-removal runtime and model.
  --help              Show this help.

The installer creates ~/evueditout. FFmpeg is required for video presets, image
filters, and animated videos; ImageMagick is required for evuthumb.
BiRefNet background removal needs Python 3.11–3.13 and downloads about 1 GB.
EOF
}

while [ "$#" -gt 0 ]; do
	case "$1" in
		--version)
			[ "$#" -ge 2 ] || { printf '%s\n' '--version requires latest or a tag.' >&2; exit 2; }
			version=$2
			shift 2
			;;
		--install-dir)
			[ "$#" -ge 2 ] || { printf '%s\n' '--install-dir requires a path.' >&2; exit 2; }
			install_dir=$2
			shift 2
			;;
		--with-ffmpeg) ffmpeg_mode=install; shift ;;
		--without-ffmpeg) ffmpeg_mode=skip; shift ;;
		--with-imagemagick) imagemagick_mode=install; shift ;;
		--without-imagemagick) imagemagick_mode=skip; shift ;;
		--with-evubgrm) evubgrm_mode=install; shift ;;
		--without-evubgrm) evubgrm_mode=skip; shift ;;
		--help|-h) usage; exit 0 ;;
		*) printf 'Unknown option: %s\n' "$1" >&2; usage >&2; exit 2 ;;
	esac
done

os=$(uname -s)
case "$os" in
	Darwin) goos=darwin ;;
	Linux) goos=linux ;;
	*) printf 'Unsupported operating system: %s (supported: macOS and Linux).\n' "$os" >&2; exit 1 ;;
esac

arch=$(uname -m)
case "$arch" in
	x86_64|amd64) goarch=amd64 ;;
	aarch64|arm64) goarch=arm64 ;;
	*) printf 'Unsupported processor architecture: %s (supported: x86_64 and ARM64).\n' "$arch" >&2; exit 1 ;;
esac

asset="evuedit_${goos}_${goarch}.tar.gz"
if [ -n "${EVUEDIT_RELEASE_BASE_URL:-}" ]; then
	base_url=${EVUEDIT_RELEASE_BASE_URL%/}
elif [ "$version" = latest ]; then
	base_url="https://github.com/$repo/releases/latest/download"
else
	base_url="https://github.com/$repo/releases/download/$version"
fi

tmp_dir=$(mktemp -d "${TMPDIR:-/tmp}/evuedit-install.XXXXXX")
trap 'rm -rf "$tmp_dir"' EXIT HUP INT TERM

download() {
	url=$1
	destination=$2
	if command -v curl >/dev/null 2>&1; then
		curl -fsSL --retry 2 "$url" -o "$destination"
	elif command -v wget >/dev/null 2>&1; then
		wget -q "$url" -O "$destination"
	else
		printf '%s\n' 'Install curl or wget to download evuedit.' >&2
		exit 1
	fi
}

if ! download "$base_url/$asset" "$tmp_dir/$asset"; then
	printf 'Could not download %s. Check that a GitHub Release exists for this version and that it includes this platform.\n' "$asset" >&2
	exit 1
fi
if ! download "$base_url/SHA256SUMS" "$tmp_dir/SHA256SUMS"; then
	printf '%s\n' 'Could not download release checksums; refusing to install an unverified binary.' >&2
	exit 1
fi

expected=$(awk -v asset="$asset" '$2 == asset { print $1; exit }' "$tmp_dir/SHA256SUMS")
[ -n "$expected" ] || { printf 'No checksum found for %s.\n' "$asset" >&2; exit 1; }
if command -v sha256sum >/dev/null 2>&1; then
	actual=$(cd "$tmp_dir" && sha256sum "$asset" | awk '{print $1}')
elif command -v shasum >/dev/null 2>&1; then
	actual=$(cd "$tmp_dir" && shasum -a 256 "$asset" | awk '{print $1}')
else
	printf '%s\n' 'Need sha256sum or shasum to verify the release download.' >&2
	exit 1
fi
[ "$actual" = "$expected" ] || { printf 'Checksum verification failed for %s.\n' "$asset" >&2; exit 1; }

members=$(tar -tzf "$tmp_dir/$asset")
expected_members=$(printf 'evuedit\nevuai')
[ "$members" = evuedit ] || [ "$members" = "$expected_members" ] || {
	printf 'Unexpected files in release archive: %s\n' "$members" >&2
	exit 1
}
tar -xzf "$tmp_dir/$asset" -C "$tmp_dir"
"$tmp_dir/evuedit" --help >/dev/null
if [ -f "$tmp_dir/evuai" ]; then
	"$tmp_dir/evuai" --help >/dev/null
fi

mkdir -p "$install_dir" "$HOME/evueditout"
install_dir=$(CDPATH= cd -- "$install_dir" && pwd)
cp "$tmp_dir/evuedit" "$install_dir/evuedit"
chmod 0755 "$install_dir/evuedit"
if [ -f "$tmp_dir/evuai" ]; then
	cp "$tmp_dir/evuai" "$install_dir/evuai"
	chmod 0755 "$install_dir/evuai"
	printf 'Installed evuai to %s/evuai\n' "$install_dir"
fi

printf 'Installed evuedit to %s/evuedit\n' "$install_dir"
printf 'Created %s/evueditout\n' "$HOME"
configure_path() {
	shell_name=${SHELL##*/}
	case "$shell_name" in
		zsh) profile="$HOME/.zshrc" ;;
		bash)
			if [ "$(uname -s)" = Darwin ]; then profile="$HOME/.bash_profile"; else profile="$HOME/.bashrc"; fi
			;;
		fish) profile="$HOME/.config/fish/config.fish" ;;
		*) profile="$HOME/.profile" ;;
	esac
	marker='# evuedit PATH setup'
	if [ -f "$profile" ] && grep -Fq "$install_dir" "$profile"; then
		printf 'PATH already references %s in %s\n' "$install_dir" "$profile"
		return
	fi
	quoted_install_dir=$(printf "'%s'" "$(printf '%s' "$install_dir" | sed "s/'/'\\\\''/g")")
	if ! {
		printf '\n%s\n' "$marker"
		if [ "$shell_name" = fish ]; then
			printf 'fish_add_path %s\n' "$quoted_install_dir"
		else
			printf 'case ":$PATH:" in\n'
			printf '  *:%s:*) ;;\n' "$quoted_install_dir"
			printf '  *) PATH=%s:"$PATH" ;;\n' "$quoted_install_dir"
			printf 'esac\nexport PATH\n'
		fi
	} >> "$profile"; then
		printf 'Could not update %s; add %s to PATH manually.\n' "$profile" "$install_dir" >&2
		return
	fi
	printf 'Added %s to PATH in %s. Restart your terminal to use evuedit.\n' "$install_dir" "$profile"
}

configure_path
install_ffmpeg() {
	if [ -n "$script_dir" ] && [ -f "$script_dir/install-ffmpeg.sh" ]; then
		sh "$script_dir/install-ffmpeg.sh"
	else
		download "https://raw.githubusercontent.com/$repo/main/scripts/install-ffmpeg.sh" "$tmp_dir/install-ffmpeg.sh"
		sh "$tmp_dir/install-ffmpeg.sh"
	fi
}

install_imagemagick() {
	if [ -n "$script_dir" ] && [ -f "$script_dir/install-imagemagick.sh" ]; then
		sh "$script_dir/install-imagemagick.sh"
	else
		download "https://raw.githubusercontent.com/$repo/main/scripts/install-imagemagick.sh" "$tmp_dir/install-imagemagick.sh"
		sh "$tmp_dir/install-imagemagick.sh"
	fi
}

if ! command -v ffmpeg >/dev/null 2>&1 || ! command -v ffprobe >/dev/null 2>&1; then
	if [ "$ffmpeg_mode" = install ]; then
		install_ffmpeg
	elif [ "$ffmpeg_mode" = prompt ] && [ -r /dev/tty ] && [ -w /dev/tty ]; then
		printf '%s' 'FFmpeg is required for video presets, image filters, and animated videos. Install it now using your system package manager? [y/N] ' > /dev/tty
		read -r answer < /dev/tty
		case "$answer" in
			y|Y|yes|YES|Yes) install_ffmpeg ;;
			*) printf '%s\n' 'Skipping FFmpeg. Install it later with scripts/install-ffmpeg.sh.' ;;
		esac
	else
		printf '%s\n' 'Note: FFmpeg is not on PATH; video presets, image filters, and animated videos will need it. Install later with scripts/install-ffmpeg.sh.'
	fi
fi
if ! command -v magick >/dev/null 2>&1 && ! { command -v convert >/dev/null 2>&1 && convert -version 2>&1 | head -n 1 | grep -q ImageMagick; }; then
	if [ "$imagemagick_mode" = install ]; then
		install_imagemagick
	elif [ "$imagemagick_mode" = prompt ] && [ -r /dev/tty ] && [ -w /dev/tty ]; then
		printf '%s' 'ImageMagick is required for evuthumb. Install it now using your system package manager? [y/N] ' > /dev/tty
		read -r answer < /dev/tty
		case "$answer" in
			y|Y|yes|YES|Yes) install_imagemagick ;;
			*) printf '%s\n' 'Skipping ImageMagick. Install it later with scripts/install-imagemagick.sh.' ;;
		esac
	else
		printf '%s\n' 'Note: ImageMagick is not on PATH; evuthumb will need it. Install later with scripts/install-imagemagick.sh.'
	fi
fi

install_evubgrm() {
	if [ -n "$script_dir" ] && [ -f "$script_dir/install-evubgrm.sh" ]; then
		sh "$script_dir/install-evubgrm.sh" --background
	else
		download "https://raw.githubusercontent.com/$repo/main/scripts/install-evubgrm.sh" "$tmp_dir/install-evubgrm.sh"
		sh "$tmp_dir/install-evubgrm.sh" --background
	fi
}

if [ "$evubgrm_mode" = install ]; then
	install_evubgrm
elif [ "$evubgrm_mode" = prompt ] && [ -r /dev/tty ] && [ -w /dev/tty ]; then
	printf '%s' 'Install the local BiRefNet background-removal runtime and model (~1 GB)? [y/N] ' > /dev/tty
	read -r answer < /dev/tty
	case "$answer" in
		y|Y|yes|YES|Yes) install_evubgrm ;;
		*) printf '%s\n' 'Skipping evubgrm. Install it later with scripts/install-evubgrm.sh.' ;;
	esac
elif [ "$evubgrm_mode" = prompt ]; then
	printf '%s\n' 'Note: evubgrm setup was skipped in non-interactive mode. Re-run with --with-evubgrm to install BiRefNet.'
fi
