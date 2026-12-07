#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."
if [[ "${1:-}" == --docker ]]; then
    [[ $# == 1 ]] || { echo 'Docker mode uses docker-compose.yml; no local options accepted' >&2; exit 2; }
    docker compose up -d
    docker compose ps
    echo 'Docker startup requested; health endpoint: http://localhost:8449/health'
    exit 0
fi
config="${1:-configs/config.yaml}"
if [[ $# == 0 && ! -f "$config" ]]; then config=configs/config.clean.yaml; fi
[[ -f "$config" ]] || { echo "Config not found: $config" >&2; exit 1; }
bash ./build.sh
binary=./dist/unimap-web
[[ "$(go env GOHOSTOS)" != windows ]] || binary+=.exe
"$binary" -version
exec "$binary" -config "$config" -port "${2:-0}"
