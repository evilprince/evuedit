#!/bin/sh
set -eu

model=birefnet-general
background=0
runtime_only=0
usage='Usage: scripts/install-evubgrm.sh [--model birefnet-general|birefnet-general-lite|u2net|u2netp] [--background|--runtime-only]'
while [ "$#" -gt 0 ]; do
	case "$1" in
		--model)
			[ "$#" -ge 2 ] || { printf '%s\n' "$usage" >&2; exit 2; }
			model=$2
			shift 2
			;;
		--background) background=1; shift ;;
		--runtime-only) runtime_only=1; shift ;;
		*) printf '%s\n' "$usage" >&2; exit 2 ;;
	esac
done
case "$model" in
	birefnet-general|birefnet-general-lite|u2net|u2netp) ;;
	*) printf '%s\n' "$usage" >&2; exit 2 ;;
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

printf 'Installed rembg runtime at %s\n' "$venv_dir"
if [ "$runtime_only" -eq 1 ]; then
	printf '%s\n' 'Skipping model download; provide a model cache at runtime.'
elif [ "$background" -eq 1 ]; then
	state_dir=$(dirname "$model_dir")
	mkdir -p "$state_dir"
	status_file="$state_dir/rembg-$model-download.status"
	pid_file="$state_dir/rembg-$model-download.pid"
	log_file="$state_dir/rembg-$model-download.log"
	if [ -f "$status_file" ] && grep -q '^complete$' "$status_file"; then
		printf 'The %s model is already downloaded in %s\n' "$model" "$model_dir"
	elif [ -f "$pid_file" ] && kill -0 "$(cat "$pid_file")" 2>/dev/null; then
		printf 'The background model download is already running (PID %s)\n' "$(cat "$pid_file")"
	else
		printf '%s\n' 'downloading' > "$status_file"
		nohup sh -c '
			model_dir=$1
			rembg_bin=$2
			model=$3
			status_file=$4
			if REMBG_HOME="$model_dir" "$rembg_bin" d "$model"; then
				printf "%s\n" complete > "$status_file"
			else
				result=$?
				printf "failed (%s)\n" "$result" > "$status_file"
				exit "$result"
			fi
		' evubgrm-model-download "$model_dir" "$venv_dir/bin/rembg" "$model" "$status_file" > "$log_file" 2>&1 < /dev/null &
		printf '%s\n' "$!" > "$pid_file"
		printf 'Started downloading the %s model in the background.\n' "$model"
		printf 'Status: %s\nLog: %s\n' "$status_file" "$log_file"
	fi
	printf '%s\n' 'The CLI is installed now; background removal is ready when the model download finishes.'
else
	REMBG_HOME="$model_dir" "$venv_dir/bin/rembg" d "$model"
	printf 'Downloaded the %s model into %s\n' "$model" "$model_dir"
fi
printf '%s\n' 'The model runs locally; the first inference may take longer while the runtime initializes.'
