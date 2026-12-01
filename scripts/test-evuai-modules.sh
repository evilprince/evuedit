#!/bin/sh
set -u

usage() {
	cat <<'EOF'
Check that evuai routes representative prompts to every registered module.

Usage: scripts/test-evuai-modules.sh [path/to/evuai]

Requirements:
  - OPENAI_API_KEY set in the environment
  - evuai binary on PATH, or pass its path as the optional argument

This makes 12 OpenAI API requests (two per prompt), may incur usage charges,
and prints suggestions only. It does not execute the suggested evuedit commands.
Set EVUAI_TEST_DELAY to change the seconds between prompt runs (default: 3).
EOF
}

if [ "${1:-}" = "--help" ] || [ "${1:-}" = "-h" ]; then
	usage
	exit 0
fi
if [ "$#" -gt 1 ]; then
	usage >&2
	exit 2
fi

if [ -z "${OPENAI_API_KEY:-}" ]; then
	printf '%s\n' 'OPENAI_API_KEY is not set. Export it in this shell, then rerun this script.' >&2
	exit 2
fi

evuai_bin=${1:-evuai}
if ! command -v "$evuai_bin" >/dev/null 2>&1; then
	printf 'Cannot find evuai executable: %s\n' "$evuai_bin" >&2
	exit 2
fi

delay=${EVUAI_TEST_DELAY:-3}
case "$delay" in
	''|*[!0-9]*) printf '%s\n' 'EVUAI_TEST_DELAY must be a whole number of seconds.' >&2; exit 2 ;;
esac

umask 077
log_file=$(mktemp "${TMPDIR:-/tmp}/evuai-module-check.XXXXXX") || exit 1
trap 'rm -f "$log_file"' EXIT HUP INT TERM

passed=0
failed=0
run_case() {
	expected=$1
	prompt=$2

	printf '\n=== Expected module: %s ===\nPrompt: %s\n' "$expected" "$prompt"
	if "$evuai_bin" "$prompt" >"$log_file" 2>&1; then
		selected=$(sed -n 's/^Selected module: \([^[:space:]]*\).*/\1/p' "$log_file" | head -n 1)
		cat "$log_file"
		if [ "$selected" = "$expected" ] && grep -Fq "evuedit --module $expected" "$log_file"; then
			printf 'PASS: evuai selected %s and produced a CLI command\n' "$expected"
			passed=$((passed + 1))
		else
			printf 'FAIL: expected %s with a suggested CLI command; selected %s\n' "$expected" "${selected:-no module}"
			failed=$((failed + 1))
		fi
	else
		rc=$?
		cat "$log_file"
		printf 'FAIL: evuai exited with status %s while checking %s\n' "$rc" "$expected"
		failed=$((failed + 1))
	fi
}

run_case preset 'Apply the warm color preset to the portrait video ./samples/portrait.mp4 and save warm.mp4.'
sleep "$delay"
run_case evufilters 'Apply the vivid image filter to ./samples/dish.jpg and save dish-vivid.jpg.'
sleep "$delay"
run_case evubgrm 'Remove the background from ./samples/product.jpg and save product-cutout.png as a transparent PNG.'
sleep "$delay"
run_case evuthumb 'Create a YouTube thumbnail from ./samples/dish.jpg using the street-food template with the headline FRESH FROM THE GRILL. Save dish-thumb.jpg.'
sleep "$delay"
run_case evumotion 'Create a vertical Instagram promo video from ./samples/dish.jpg using the food-promo template and headline FRESH FROM THE GRILL. Save promo.mp4.'
sleep "$delay"
run_case evuads 'Generate Google Performance Max image assets from ./samples/product.jpg, using ./samples/logo.png as the logo.'

printf '\nModule routing summary: %s passed, %s failed.\n' "$passed" "$failed"
[ "$failed" -eq 0 ]
