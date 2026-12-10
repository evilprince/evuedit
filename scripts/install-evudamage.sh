#!/bin/sh
set -eu

usage='Usage: scripts/install-evudamage.sh [--weights-file PATH | --weights-url URL] [--runtime-only]'
weights_file=
weights_url=https://github.com/ReverendBayes/YOLO11m-Car-Damage-Detector/raw/main/trained.pt
runtime_only=0
while [ "$#" -gt 0 ]; do
	case "$1" in
		--weights-file) [ "$#" -ge 2 ] || { printf '%s\n' "$usage" >&2; exit 2; }; weights_file=$2; shift 2 ;;
		--weights-url) [ "$#" -ge 2 ] || { printf '%s\n' "$usage" >&2; exit 2; }; weights_url=$2; shift 2 ;;
		--runtime-only) runtime_only=1; shift ;;
		*) printf '%s\n' "$usage" >&2; exit 2 ;;
	esac
done

cat >&2 <<'NOTICE'
NOTICE: evudamage uses Ultralytics (AGPL-3.0 unless you hold an enterprise licence) and
model weights fine-tuned on a third-party dataset. Review both licences before using
this commercially.
NOTICE

home_dir=${HOME:?HOME must be set}
venv_dir=${EVU_DAMAGE_VENV:-"$home_dir/.local/share/evuedit/damage-venv"}
model_dir=${EVU_DAMAGE_MODEL_DIR:-"$home_dir/.local/share/evuedit/damage-models"}

python_cmd=
for candidate in python3.13 python3.12 python3.11 python3; do
	if command -v "$candidate" >/dev/null 2>&1; then
		version=$("$candidate" -c 'import sys; print("%d.%d" % sys.version_info[:2])' 2>/dev/null || true)
		case "$version" in 3.10|3.11|3.12|3.13) python_cmd=$candidate; break ;; esac
	fi
done
if [ -z "$python_cmd" ]; then
	printf '%s\n' 'Python 3.10-3.13 is required. Install Python, then rerun this script.' >&2
	exit 1
fi

mkdir -p "$(dirname "$venv_dir")" "$model_dir"
[ -x "$venv_dir/bin/python" ] || "$python_cmd" -m venv "$venv_dir"
"$venv_dir/bin/python" -m pip install --upgrade pip
"$venv_dir/bin/python" -m pip install ultralytics
printf 'Installed the detection runtime at %s\n' "$venv_dir"

if [ "$runtime_only" -eq 1 ]; then
	printf '%s\n' 'Skipping model weights; pass --weights to evuedit or set EVU_DAMAGE_WEIGHTS.'
	exit 0
fi
target="$model_dir/trained.pt"
if [ -n "$weights_file" ]; then
	cp "$weights_file" "$target"
else
	curl -fL --retry 3 -o "$target" "$weights_url"
fi
# A Git LFS pointer is a tiny text stub, not a model.
if [ "$(wc -c < "$target")" -lt 4096 ]; then
	printf '%s\n' "$target looks like a Git LFS pointer, not real weights. Download the actual trained.pt and pass --weights-file." >&2
	rm -f "$target"
	exit 1
fi
printf 'Installed model weights at %s\n' "$target"
