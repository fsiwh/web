#!/usr/bin/env bash
set -euo pipefail

# Run after reconciliation with the web app's S3 credentials in the environment.
# Set S3_BUCKET or WEB_ORIGIN when checking a different environment.
: "${AWS_ACCESS_KEY_ID:?set the S3 access key used by web}"
: "${AWS_SECRET_ACCESS_KEY:?set the S3 secret key used by web}"
bucket=${S3_BUCKET:-fsi-web}
origin=${WEB_ORIGIN:-https://fsi-wh.de}
export AWS_DEFAULT_REGION=${S3_REGION:-us-east-1}
export AWS_MAX_ATTEMPTS=1 AWS_PAGER=''
export AWS_REQUEST_CHECKSUM_CALCULATION=WHEN_REQUIRED AWS_RESPONSE_CHECKSUM_VALIDATION=WHEN_REQUIRED

code=$(curl --proto '=https' --silent --show-error --max-time 15 \
  --output /dev/null --write-out '%{http_code}' "${origin%/}/healthz")
[[ "$code" == 200 ]] || { printf 'HTTPS health check returned %s\n' "$code" >&2; exit 1; }

scratch=$(mktemp -d)
key="smoke/${scratch##*/}"
pid='' port='' dirty=''
s3() {
  aws --endpoint-url "http://127.0.0.1:$port" --cli-connect-timeout 5 \
    --cli-read-timeout 10 s3api "$@" --bucket "$bucket" --key "$key"
}
cleanup() {
  if [[ -n "$dirty" ]] && ! s3 delete-object >/dev/null; then
    printf 'Could not remove smoke object %s/%s\n' "$bucket" "$key" >&2
  fi
  if [[ -n "$pid" ]]; then
    kill "$pid" 2>/dev/null || true
    wait "$pid" 2>/dev/null || true
  fi
  rm -rf "$scratch"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

kubectl -n fsi-web port-forward --address 127.0.0.1 --pod-running-timeout=15s \
  svc/garage :3900 >"$scratch/forward" 2>&1 &
pid=$!
for ((i=0; i<40; i++)); do
  port=$(sed -n 's/^Forwarding from 127\.0\.0\.1:\([0-9][0-9]*\) -> 3900$/\1/p' "$scratch/forward")
  [[ -n "$port" ]] && break
  kill -0 "$pid" 2>/dev/null || break
  sleep 0.5
done
[[ -n "$port" ]] || { cat "$scratch/forward" >&2; exit 1; }

printf 'garage launch smoke test\n' >"$scratch/input"
dirty=1
s3 put-object --body "$scratch/input" >/dev/null
s3 get-object "$scratch/output" >/dev/null
cmp "$scratch/input" "$scratch/output"
s3 delete-object >/dev/null
dirty=
printf 'Public HTTPS and authenticated Garage write, read and delete passed.\n'
