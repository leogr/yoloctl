#!/bin/bash
# Link and ad hoc sign only. Never run the launcher or install tools.
set -euo pipefail
unset CDPATH
umask 077
export PATH=/usr/bin:/bin:/usr/sbin:/sbin
fail() { echo "$1" >&2; exit 1; }

usage="Run bash link-mac.sh [INPUT] MANIFEST-SHA256 [NEW-OUTPUT] with absolute paths"
case $# in
    1) input="$HOME/yoloctl-libkrun-mac/archive"; expected=$1 ;;
    2|3) input=$1; expected=$2 ;;
    *) fail "$usage" ;;
esac
out=${3-"$input/linked"}
[[ $input == /* && $out == /* ]] || fail "$usage"
[[ $EUID != 0 && $(uname -s) == Darwin && $(uname -m) == arm64 ]] ||
    fail "Use a regular account in a native Apple silicon shell. Check uname -sm for Darwin arm64"

# Query the selected tools without invoking a compiler shim or an installer.
tools="Check xcode-select -p. If Command Line Tools are missing, run xcode-select --install separately"
dev=$(env -i "PATH=$PATH" xcode-select -p) || fail "No active developer directory. $tools"
case "$dev" in
    */CommandLineTools)
        clang="$dev/usr/bin/clang"
        sdk="$dev/SDKs/MacOSX.sdk" ;;
    */Contents/Developer)
        clang="$dev/Toolchains/XcodeDefault.xctoolchain/usr/bin/clang"
        sdk="$dev/Platforms/MacOSX.platform/Developer/SDKs/MacOSX.sdk" ;;
    *) fail "Select Command Line Tools or Xcode. Check xcode-select -p" ;;
esac
bin=${clang%/*}
[[ -x $clang ]] || fail "Cannot find $clang. $tools"
[[ -x $bin/ld ]] || fail "Cannot find $bin/ld. $tools"
[[ -d $sdk ]] || fail "Cannot find $sdk. $tools"
for name in shasum codesign plutil; do
    command -v "$name" >/dev/null || fail "Cannot find $name. Use a Mac where command -v $name succeeds"
done

cd -P -- "$input" || fail "Copy the four files from bash build-mac.sh to $input"
root=$PWD
for file in SHA256SUMS libkrun.a hvf-entitlements.plist native-libs; do
    [[ -f $file && ! -L $file ]] || fail "Copy $file from the output of bash build-mac.sh directly into $root"
done
sum=$(shasum -a 256 < "$root/SHA256SUMS")
[[ ${sum%% *} == "$expected" ]] || fail "Supply SHA256SUMS and its matching digest printed by bash build-mac.sh"

records=()
for file in libkrun.a hvf-entitlements.plist native-libs; do
    sum=$(shasum -a 256 < "$root/$file")
    records+=("${sum%% *}  $file")
done
printf '%s\n' "${records[@]}" | cmp - "$root/SHA256SUMS" ||
    fail "Restore the matching Mac build inputs from bash build-mac.sh"
read -r -a libs < "$root/native-libs" && [[ ${#libs[@]} -gt 0 ]] ||
    fail "Supply native-libs from bash build-mac.sh"
symbol='^(-l|[[:alpha:]])[[:alnum:]_]+$'
for word in "${libs[@]}"; do
    [[ $word =~ $symbol || $word == -framework ]] ||
        fail "Restore the native library list from bash build-mac.sh"
done

mkdir "$out" || fail "Choose a new absolute output directory with a writable parent"
cd -P -- "$out"
out=$PWD
printf '%s\n' "${records[@]}" > "$out/inputs.sha256"
mkdir "$out/home" "$out/tmp" "$out/cache"
export HOME="$out/home" TMPDIR="$out/tmp" CFFIXED_USER_HOME="$out/home"
export CLANG_MODULE_CACHE_PATH="$out/cache"
tool=(env -i "PATH=$PATH" "HOME=$HOME" "TMPDIR=$TMPDIR" "CFFIXED_USER_HOME=$HOME"
    "CLANG_MODULE_CACHE_PATH=$CLANG_MODULE_CACHE_PATH")
"${tool[@]}" "$clang" -arch arm64 -B"$bin/" -isysroot "$sdk" -Wl,-u,_main -Wl,-dead_strip \
    -o "$out/launcher" "$root/libkrun.a" "${libs[@]}"
sum=$(shasum -a 256 < "$out/launcher")
printf '%s  launcher\n' "${sum%% *}" > "$out/unsigned.sha256"
"${tool[@]}" codesign --force --sign - --timestamp=none --entitlements "$root/hvf-entitlements.plist" "$out/launcher"
"${tool[@]}" codesign --verify --strict "$out/launcher"
"${tool[@]}" codesign --display --entitlements - --xml "$out/launcher" > "$out/signed.plist"
"${tool[@]}" plutil -convert xml1 -o "$out/expected.xml" "$root/hvf-entitlements.plist"
"${tool[@]}" plutil -convert xml1 -o "$out/actual.xml" "$out/signed.plist"
cmp "$out/expected.xml" "$out/actual.xml" || fail "Check the launcher's hypervisor entitlement"
sum=$(shasum -a 256 < "$out/launcher")
printf '%s  launcher\n' "${sum%% *}" > "$out/SHA256SUMS"
cat "$out/SHA256SUMS"
