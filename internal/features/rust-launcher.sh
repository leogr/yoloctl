#!/bin/sh
# yoloctl rust feature: /usr/local/bin/rustup and each rustup proxy name link
# here. Run the box's own rustup from its retained cache, publishing it there
# from the image copy on first use. rustup selects and installs toolchains.
set -u
name=${0##*/}
image=/usr/local/lib/yoloctl/rust/bin
bin=/home/sandbox/.cache/cargo/bin
if [ ! -f "$image/$name" ]; then
	echo "yoloctl rust feature: $name is not a rustup command" >&2
	exit 127
fi
: "${RUSTUP_HOME:=/home/sandbox/.cache/rustup}"
export RUSTUP_HOME
if [ "$(id -u)" -eq 0 ]; then
	# A root image build step never writes through the box cache.
	exec "$image/$name" "$@"
fi
if [ ! -x "$bin/$name" ]; then
	# Publish a complete copy under its final name only through a link, so
	# a concurrent first call never runs a partial file. Keep existing entries.
	(umask 077 && mkdir -p "$bin") || exit
	if [ ! -e "$bin/rustup" ] && [ ! -L "$bin/rustup" ]; then
		tmp=$(mktemp "$bin/.rustup.XXXXXX") || exit
		cp "$image/rustup" "$tmp" && chmod 0755 "$tmp" &&
			{ ln "$tmp" "$bin/rustup" 2>/dev/null || [ -e "$bin/rustup" ] || ln "$tmp" "$bin/rustup"; }
		status=$?
		rm -f "$tmp"
		[ "$status" -eq 0 ] || exit "$status"
	fi
	for proxy in "$image"/*; do
		proxy=${proxy##*/}
		if [ "$proxy" != rustup ] && [ ! -e "$bin/$proxy" ] && [ ! -L "$bin/$proxy" ]; then
			ln -s rustup "$bin/$proxy" 2>/dev/null || [ -L "$bin/$proxy" ] || ln -s rustup "$bin/$proxy" || exit
		fi
	done
fi
exec "$bin/$name" "$@"
