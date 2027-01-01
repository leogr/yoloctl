#!/bin/bash
# Linux only. One fresh Mac archive from staged sources and tools.
set -euo pipefail
unset CDPATH TAR_OPTIONS
umask 077
export PATH=/usr/bin:/bin
fail() { echo "$1" >&2; exit 1; }

usage="Run bash build-mac.sh [INPUT [NEW-ARCHIVE]] as a regular Linux user with absolute paths"
[[ $# -le 2 && $EUID != 0 && $(uname -s) == Linux ]] || fail "$usage"
input=${1-"$HOME/yoloctl-libkrun-mac"}
out=${2-"$input/archive"}
[[ $input == /* && $out == /* ]] || fail "$usage"
here=$(cd -P -- "$(dirname -- "$0")" && pwd)
cd -P -- "$input" || fail "Stage the inputs in $input as described in README-mac.md"
root=$PWD
target=aarch64-apple-darwin
[[ -f source.tar && ! -L source.tar ]] || fail "Create $root/source.tar with the git archive command in README.md"
[[ -d vendor && ! -L vendor ]] || fail "Stage $root/vendor with cargo vendor --locked --offline as in README-mac.md"
for name in cargo rustc; do
    [[ ! -L rust && -x rust/bin/$name ]] || fail "Stage Rust 1.95.0 including $root/rust/bin/$name"
done
compgen -G "rust/lib/rustlib/$target/lib/libstd-*.rlib" >/dev/null ||
    fail "Stage the Rust 1.95.0 standard library for $target under $root/rust"
command -v cc >/dev/null || fail "Use a Linux builder with a C toolchain. Check cc --version"

# Use the same public git archive and lock file as the Linux launcher.
[[ $(sha256sum < source.tar) == 'f05b40ccbddd5d3170d0272c7570cc7696d009c954fdc20ccbb051866c6777a9  -' ]] ||
    fail "Create the pinned libkrun 2.0.0 source.tar with the git archive command in README.md"

mkdir "$out" || fail "Choose a new absolute archive directory with a writable parent"
cd -P -- "$out"
out=$PWD
src="$out/source"
bin="$src/src/libkrun/src/bin"
mkdir "$out/home" "$out/tmp" "$out/cargo" "$src"
export HOME="$out/home" TMPDIR="$out/tmp"
tool=(env -i "PATH=$root/rust/bin:/usr/bin:/bin" "HOME=$out/home" "TMPDIR=$out/tmp"
    "CARGO_HOME=$out/cargo" "CARGO_TARGET_DIR=$out/target" "RUSTUP_HOME=$out/rustup"
    LC_ALL=C CARGO_NET_OFFLINE=true)
for name in cargo rustc; do
    version=$("${tool[@]}" "$root/rust/bin/$name" --version)
    [[ $version == "$name 1.95.0 "* ]] || fail "Stage Rust 1.95.0 with the Apple arm64 standard library"
done

tar --no-same-owner -xf "$root/source.tar" -C "$src"
[[ $(sha256sum < "$src/Cargo.lock") == '13879613b8b60d04ec7f3776062ab8529a9674b740cfbc88af019fafc82cec01  -' ]] ||
    fail "Check the libkrun 2.0.0 lock file"
patch -d "$src" -p1 --fuzz=0 < "$here/folder-server.patch"
patch -d "$src" -p1 --fuzz=0 < "$here/folder-server-mac.patch"

# A private module yields one static archive without asking Linux to link a Mac dylib.
mkdir "$bin"
cp "$here/launcher.rs" "$here/../../../../internal/libkrun/testdata/launch.json" "$bin/"
printf '\nextern crate self as krun;\n#[path = "bin/launcher.rs"] mod launcher;\n' >> "$src/src/libkrun/src/lib.rs"
# Escape the absolute vendor path inside Cargo's TOML string.
vendor=${root//\\/\\\\}
vendor=${vendor//\"/\\\"}
"${tool[@]}" "$root/rust/bin/cargo" rustc --color never --locked --offline --release \
    --manifest-path "$src/src/libkrun/Cargo.toml" --lib --crate-type staticlib --target "$target" \
    --no-default-features --features blk,ffi,serde/derive --config 'profile.release.lto="off"' \
    --config 'source.crates-io.replace-with="trial"' --config "source.trial.directory=\"$vendor/vendor\"" \
    -- --print native-static-libs 2>&1 | tee "$out/build.log"
sed -n 's/^note: native-static-libs: //p' "$out/build.log" > "$out/native-libs"
[[ $(wc -l < "$out/native-libs") -eq 1 ]] || fail "Check native link requirements in build.log"
cp "$out/target/$target/release/libkrun.a" "$src/hvf-entitlements.plist" "$out/"
for file in libkrun.a hvf-entitlements.plist native-libs; do
    sum=$(sha256sum < "$out/$file")
    printf '%s  %s\n' "${sum%% *}" "$file"
done > "$out/SHA256SUMS"
sha256sum < "$out/SHA256SUMS"
