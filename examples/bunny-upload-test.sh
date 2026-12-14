#!/bin/sh
set -eu

usage() {
  echo "Usage: $0 <local-file>" >&2
  exit 2
}

[ "$#" -eq 1 ] || usage
file=$1
[ -f "$file" ] || { echo "File not found: $file" >&2; exit 2; }

: "${EVUEDIT_BUNNY_STORAGE_ZONE:?Set the Bunny Storage Zone name}"
: "${EVUEDIT_BUNNY_STORAGE_PASSWORD:?Set the Bunny Storage Zone password}"
: "${EVUEDIT_BUNNY_STORAGE_ENDPOINT:?Set the region-specific Bunny Storage endpoint}"

case "$EVUEDIT_BUNNY_STORAGE_ENDPOINT" in
  https://*) ;;
  *) echo "EVUEDIT_BUNNY_STORAGE_ENDPOINT must start with https://" >&2; exit 2 ;;
esac

command -v curl >/dev/null 2>&1 || { echo "curl is required" >&2; exit 2; }
command -v python3 >/dev/null 2>&1 || { echo "python3 is required for safe URL encoding" >&2; exit 2; }

filename=$(basename "$file")
extension=$(printf '%s' "${filename##*.}" | tr '[:upper:]' '[:lower:]')
case "$extension" in
  jpg|jpeg) content_type=image/jpeg ;;
  png) content_type=image/png ;;
  webp) content_type=image/webp ;;
  gif) content_type=image/gif ;;
  bmp) content_type=image/bmp ;;
  pdf) content_type=application/pdf ;;
  csv) content_type=text/csv ;;
  xls) content_type=application/vnd.ms-excel ;;
  xlsx) content_type=application/vnd.openxmlformats-officedocument.spreadsheetml.sheet ;;
  *) content_type=application/octet-stream ;;
esac

storage_path=${EVUEDIT_BUNNY_STORAGE_PATH:-evuedit}
object_name="manual-test-$(date '+%Y%m%dT%H%M%S')-$$-$filename"
encoded_zone=$(python3 -c 'import sys, urllib.parse; print(urllib.parse.quote(sys.argv[1], safe="-._~"))' "$EVUEDIT_BUNNY_STORAGE_ZONE")
encoded_path=$(python3 -c 'import sys, urllib.parse; print("/".join(urllib.parse.quote(part, safe="-._~") for part in sys.argv[1].split("/") if part))' "$storage_path/manual-test/$object_name")
endpoint=${EVUEDIT_BUNNY_STORAGE_ENDPOINT%/}
storage_url="$endpoint/$encoded_zone/$encoded_path"

echo "Bunny upload configuration:"
printf '  EVUEDIT_BUNNY_STORAGE_ZONE=%s\n' "$EVUEDIT_BUNNY_STORAGE_ZONE"
printf '  EVUEDIT_BUNNY_STORAGE_PASSWORD=%s\n' "[set; redacted]"
printf '  EVUEDIT_BUNNY_STORAGE_ENDPOINT=%s\n' "$endpoint"
printf '  EVUEDIT_BUNNY_CDN_BASE_URL=%s\n' "${EVUEDIT_BUNNY_CDN_BASE_URL:-[not set]}"
printf '  EVUEDIT_BUNNY_STORAGE_PATH=%s\n' "$storage_path"
printf '  File=%s\n' "$file"
printf '  Content-Type=%s\n' "$content_type"
printf '  Storage URL=%s\n' "$storage_url"

response_file=$(mktemp)
trap 'rm -f "$response_file"' EXIT
trap 'exit 129' HUP
trap 'exit 130' INT
trap 'exit 143' TERM

http_status=$(curl --silent --show-error \
  --output "$response_file" \
  --write-out '%{http_code}' \
  --request PUT \
  --header "AccessKey: $EVUEDIT_BUNNY_STORAGE_PASSWORD" \
  --header "Content-Type: $content_type" \
  --data-binary "@$file" \
  "$storage_url") || {
    echo "Request to Bunny failed before receiving an HTTP response." >&2
    exit 1
  }

case "$http_status" in
  2*)
    echo "Upload succeeded (HTTP $http_status)."
    if [ -n "${EVUEDIT_BUNNY_CDN_BASE_URL:-}" ]; then
      cdn_base=${EVUEDIT_BUNNY_CDN_BASE_URL%/}
      echo "CDN URL: $cdn_base/$encoded_path"
    else
      echo "Storage object: $storage_url"
      echo "Set EVUEDIT_BUNNY_CDN_BASE_URL to print its public Pull Zone URL."
    fi
    ;;
  *)
    echo "Upload failed (Bunny HTTP $http_status). Response:" >&2
    head -c 2048 "$response_file" >&2
    echo >&2
    echo "Check the Storage Zone password, zone name, and primary-region endpoint." >&2
    exit 1
    ;;
esac
