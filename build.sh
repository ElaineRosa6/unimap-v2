#!/usr/bin/env bash
# UniMap v2: Web + CLI only. No interactive prompts and no GUI dependency.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")"
mode="${1:-current}"
case "$mode" in
    current) targets=("$(go env GOHOSTOS)/$(go env GOHOSTARCH)") ;;
    --all) targets=(windows/amd64 windows/386 darwin/amd64 darwin/arm64 linux/amd64 linux/386 linux/arm64) ;;
    *) echo 'Usage: ./build.sh [current|--all]' >&2; exit 2 ;;
esac
version="${VERSION:-2.0.0}"
[[ "$version" =~ ^[A-Za-z0-9._+-]+$ ]] || { echo 'Invalid VERSION' >&2; exit 2; }
package=github.com/ElaineRosa6/unimap-v2/internal/appversion
flags="-X $package.Version=$version -X $package.BuildTime=$(date -u +%Y-%m-%dT%H:%M:%SZ)"
mkdir -p dist/configs
for target in "${targets[@]}"; do
    os="${target%/*}"
    arch="${target#*/}"
    extension=''
    [[ "$os" != windows ]] || extension=.exe
    suffix=''
    [[ "$mode" != --all ]] || suffix="-$os-$arch"
    for component in unimap-web unimap-cli; do
        binary="dist/$component$suffix$extension"
        GOOS="$os" GOARCH="$arch" CGO_ENABLED=0 go build -ldflags "$flags" -o "$binary" "./cmd/$component"
        echo "BUILT=$binary"
    done
done
# Never include configs/config.yaml or other local credentials in the package.
cp configs/config.clean.yaml configs/config.yaml.example dist/configs/
echo "BUILD_OK=$(pwd)/dist"
