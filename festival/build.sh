#!/bin/sh
# Build the same immutable bundle for Web, the edge, and local acceptance.
set -eu
cd "$(dirname "$0")"
output=${1:-../static/festival}
mkdir -p "$output"
export CARGO_TARGET_DIR=${CARGO_TARGET_DIR:-target}
for scene in spring christmas ice courtyard; do
    cargo build --locked --offline --release --target wasm32-unknown-unknown --features "$scene"
    cp "$CARGO_TARGET_DIR/wasm32-unknown-unknown/release/lantern.wasm" "$output/$scene.wasm"
done
cp assets/portal.js assets/render.js assets/*.css assets/*.webp "$output/"
# Avoid a blocking network import at worker startup. The main-thread
# fallback can still load the same bridge without the worker entry point.
cat assets/render.js assets/worker.js >"$output/worker.js"
cd "$output"
{
    # Version two delegates lifecycle and first paint to the core shell.
    printf '{"version":2,"files":{'
    comma=''
    for file in portal.js worker.js render.js festival.css christmas.wasm spring.wasm ice.wasm courtyard.wasm \
                christmas.webp spring.webp ice.webp courtyard.webp; do
        size=$(wc -c <"$file")
        test "$size" -gt 0 && test "$size" -le 8388608 || exit 1
        hash=$(sha256sum "$file")
        printf '%s"%s":"%s"' "$comma" "$file" "${hash%% *}"
        comma=,
    done
    printf '}}\n'
} >manifest.json.new
mv manifest.json.new manifest.json
