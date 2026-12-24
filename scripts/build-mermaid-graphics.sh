#!/usr/bin/env bash
# Reproduce the checked-in graphical Mermaid renderer from locked, cached crates.
set -euo pipefail
root=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd -P)
source_dir="$root/third_party/mermaid-graphics"
target=${1:?usage: build-mermaid-graphics.sh NEW_TARGET_DIR [--write]}
[[ $# -le 2 && (${2-} == '' || ${2-} == --write) && $target == /* && ! -e $target ]]
[[ $(rustc --version) == 'rustc 1.95.0 (59807616e 2026-04-14)' ]]
[[ $(cargo --version) == 'cargo 1.95.0 '* ]]
cargo_cache=$(realpath "${CARGO_HOME:-$HOME/.cargo}")
export CARGO_INCREMENTAL=0 CARGO_BUILD_JOBS=2 LC_ALL=C TZ=UTC
export CARGO_ENCODED_RUSTFLAGS="--remap-path-prefix=$source_dir=/yoloctl-mermaid-graphics"$'\x1f'"--remap-path-prefix=$cargo_cache=/cargo"
# Crate names must not depend on the building machine, or the bytes differ.
RUSTC=$(command -v rustc)
export RUSTC RUSTC_WRAPPER="$root/third_party/mermaid-text/rustc-repro.py"
YOLOCTL_MERMAID_RECIPE_HASH=$(sha256sum "$source_dir/Cargo.lock" | cut -d' ' -f1)
export YOLOCTL_MERMAID_RECIPE_HASH
cargo build --manifest-path "$source_dir/Cargo.toml" --offline --locked --release --target wasm32-wasip1 --target-dir "$target"
built="$target/wasm32-wasip1/release/yoloctl_mermaid_graphics.wasm"
if [[ ! -f $built ]]; then
    built="$target/wasm32-wasip1/release/yoloctl-mermaid-graphics.wasm"
fi
artifact="$root/internal/mermaid/wasm/mermaid-graphics.wasm"
if [[ ${2-} == --write ]]; then
    cp "$built" "$artifact"
else
    cmp "$built" "$artifact"
fi
sha256sum "$artifact"
