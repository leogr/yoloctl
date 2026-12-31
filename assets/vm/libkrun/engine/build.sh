#!/bin/bash
# Offline maintainer build. Supply a pristine git archive and a warm Cargo home.
set -euo pipefail

if [[ $# != 2 || $(uname -s) != Linux || $EUID == 0 ]]; then
    echo "Usage as a regular Linux user: bash build.sh SOURCE.tar NEW-DIRECTORY" >&2
    exit 1
fi
here=$(cd "$(dirname "$0")" && pwd)
source_tar=$1
out=$2
case "$(uname -m)" in
    x86_64|aarch64) target=$(uname -m)-unknown-linux-gnu ;;
    *) echo "Use a Linux amd64 or arm64 builder" >&2; exit 1 ;;
esac
if [[ $(rustc --version) != "rustc 1.95.0 "* || $(cargo --version) != "cargo 1.95.0 "* ]]; then
    echo "Select Rust and Cargo 1.95.0 for the launcher build" >&2
    exit 1
fi

# git -C "$LIBKRUN" archive --format=tar 35010041be248e17d662730b1869d249151918e2 -- . ':!examples' ':!.claude' > "$WORK/source.tar"
if [[ $(sha256sum < "$source_tar") != 'f05b40ccbddd5d3170d0272c7570cc7696d009c954fdc20ccbb051866c6777a9  -' ]]; then
    echo "Supply the pinned libkrun 2.0.0 source archive" >&2
    exit 1
fi
mkdir -m 700 -- "$out"
mkdir "$out/source"
tar --no-same-owner -xf "$source_tar" -C "$out/source"
cd -- "$out"
echo '13879613b8b60d04ec7f3776062ab8529a9674b740cfbc88af019fafc82cec01  source/Cargo.lock' |
    sha256sum --check --strict -
patch -d source -p1 --fuzz=0 < "$here/folder-server.patch"
mkdir source/src/libkrun/src/bin
cp "$here/launcher.rs" source/src/libkrun/src/bin/
cp "$here/../../../../internal/libkrun/testdata/launch.json" source/src/libkrun/src/bin/
export CARGO_TARGET_DIR="$PWD/target"
args=(--manifest-path source/src/libkrun/Cargo.toml --locked --offline --release
      --target "$target" --bin launcher --no-default-features --features blk,ffi,serde/derive)
cargo test "${args[@]}"
cargo test --manifest-path source/src/devices/Cargo.toml --locked --offline --lib virtio::fs
cargo build "${args[@]}"
cp "target/$target/release/launcher" launcher
sha256sum launcher > SHA256SUMS
