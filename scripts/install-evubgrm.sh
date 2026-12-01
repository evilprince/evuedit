#!/bin/sh
set -eu

model=birefnet-general
case "$#" in
	0) ;;
	2)
		if [ "$1" = "--model" ] && { [ "$2" = "birefnet-general" ] || [ "$2" = "birefnet-general-lite" ] || [ "$2" = "u2net" ] || [ "$2" = "u2netp" ]; }; then
			model=$2
		else
			printf '%s\n' 'Usage: scripts/install-evubgrm.sh [--model birefnet-general|birefnet-general-lite|u2net|u2netp]' >&2
			exit 2
		fi
		;;
	*) printf '%s\n' 'Usage: scripts/install-evubgrm.sh [--model birefnet-general|birefnet-general-lite|u2net|u2netp]' >&2; exit 2 ;;
esac

home_dir=${HOME:?HOME must be set}
venv_dir=${EVU_REMBG_VENV:-"$home_dir/.local/share/evuedit/rembg-venv"}
model_dir=${EVU_REMBG_HOME:-"$home_dir/.local/share/evuedit/rembg-models"}

python_cmd=
for candidate in python3.13 python3.12 python3.11 python3; do
	if command -v "$candidate" >/dev/null 2>&1; then
		version=$("$candidate" -c 'import sys; print("%d.%d" % sys.version_info[:2])' 2>/dev/null || true)
		case "$version" in 3.11|3.12|3.13) python_cmd=$candidate; break ;; esac
	fi
done
if [ -z "$python_cmd" ]; then
	printf '%s\n' 'Python 3.11, 3.12, or 3.13 is required. Install Python, then rerun this script.' >&2
	exit 1
fi

mkdir -p "$(dirname "$venv_dir")" "$model_dir"
if [ ! -x "$venv_dir/bin/python" ]; then
	"$python_cmd" -m venv "$venv_dir"
fi
"$venv_dir/bin/python" -m pip install --upgrade pip
"$venv_dir/bin/python" -m pip install 'rembg[cpu,cli]'
REMBG_HOME="$model_dir" "$venv_dir/bin/rembg" d "$model"

printf 'Installed rembg runtime at %s\n' "$venv_dir"
printf 'Downloaded the %s model into %s\n' "$model" "$model_dir"
printf '%s\n' 'The model runs locally; the first inference may take longer while the runtime initializes.'
