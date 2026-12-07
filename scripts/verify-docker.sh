#!/usr/bin/env sh
set -eu

PORT="${PORT:-18449}"
KEEP_ARTIFACTS="${KEEP_ARTIFACTS:-0}"
SUFFIX="$(date +%s)"
IMAGE="unimap-v2:closure-$SUFFIX"
CONTAINER="unimap-v2-closure-$SUFFIX"
VOLUME="unimap-v2-closure-$SUFFIX"
ROOT="$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)"
CONFIG="$ROOT/configs/config.docker.yaml"
BASE="http://127.0.0.1:$PORT"

cleanup() {
  [ "$KEEP_ARTIFACTS" = "1" ] && return 0
  docker rm -f "$CONTAINER" >/dev/null 2>&1 || true
  docker volume rm "$VOLUME" >/dev/null 2>&1 || true
  docker image rm "$IMAGE" >/dev/null 2>&1 || true
}
trap cleanup EXIT INT TERM

wait_healthy() {
  i=0
  while [ "$i" -lt 40 ]; do
    status="$(docker inspect --format '{{.State.Health.Status}}' "$CONTAINER" 2>/dev/null || true)"
    [ "$status" = "healthy" ] && return 0
    [ "$status" = "unhealthy" ] && return 1
    i=$((i + 1))
    sleep 1
  done
  return 1
}

docker build -t "$IMAGE" "$ROOT"
docker volume create "$VOLUME" >/dev/null
docker run --rm -v "$VOLUME:/app/data" "$IMAGE" sh -c 'head -c 32 /dev/urandom > /app/data/hmac.secret && chmod 600 /app/data/hmac.secret'
API_KEY="$(docker run --rm -e UNIMAP_HMAC_SECRET_FILE=/app/data/hmac.secret -v "$VOLUME:/app/data" "$IMAGE" ./unimap-cli apikey \
  -store /app/data/api_keys.json -description docker-closure \
  -permissions api:read,api:execute,api:write -expires 1h | tail -n 1)"
test -n "$API_KEY"

docker run -d --name "$CONTAINER" --read-only --tmpfs /tmp:rw,noexec,nosuid,size=16m \
  -e UNIMAP_HMAC_SECRET_FILE=/app/data/hmac.secret \
  -p "127.0.0.1:$PORT:8449" -v "$VOLUME:/app/data" \
  --mount "type=bind,source=$CONFIG,target=/app/configs/config.docker.yaml,readonly" \
  "$IMAGE" ./unimap-web -config /app/configs/config.docker.yaml >/dev/null
wait_healthy

UID_VALUE="$(docker exec "$CONTAINER" id -u)"
test "$UID_VALUE" != "0"

curl -fsS -X POST "$BASE/api/v2/auth/fofa/apikey" \
  -H "X-API-Key: $API_KEY" -H 'Content-Type: application/json' \
  -d '{"api_key":"docker-fixture-key","email":"fixture@example.test"}' >/dev/null
curl -fsS -X POST "$BASE/api/v2/query" \
  -H "X-API-Key: $API_KEY" -H 'Content-Type: application/json' \
  -d '{"queries":{"fixture-engine":"port=443"},"page_size":1}' >/dev/null

docker exec "$CONTAINER" sh -c 'test -s /app/data/engine_credentials.enc && test -s /app/data/engine_credentials.key && test -n "$(find /app/data/results -type f -name "*.json" -print -quit)"'
BEFORE="$(docker exec "$CONTAINER" sha256sum /app/data/engine_credentials.enc | cut -d' ' -f1)"
docker restart "$CONTAINER" >/dev/null
wait_healthy
AFTER="$(docker exec "$CONTAINER" sha256sum /app/data/engine_credentials.enc | cut -d' ' -f1)"
test "$BEFORE" = "$AFTER"
curl -fsS "$BASE/api/v2/auth/status" -H "X-API-Key: $API_KEY" | grep -q fofa

printf '{"image":"%s","container":"%s","uid":"%s","health":"healthy","read_only_rootfs":true,"credential_sha256":"%s","persistence":"credential and result snapshots survived restart"}\n' \
  "$IMAGE" "$CONTAINER" "$UID_VALUE" "$AFTER"
