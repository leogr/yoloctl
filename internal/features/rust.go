package features

import (
	_ "embed"
	"encoding/base64"
	"fmt"
)

// The rust feature keeps rustup's manager and proxies in the image and runs
// them from the per-box cache: the cache bind over /home/sandbox/.cache hides
// whatever the image put there, so the launcher publishes rustup into it at
// first use. network.rust names the cache paths these programs resolve to.
const (
	// rustImageBin holds the image's rustup and proxy names, read-only.
	rustImageBin = "/usr/local/lib/yoloctl/rust/bin"
	// rustCacheBin is the box's retained Cargo bin directory (~/.cargo/bin).
	rustCacheBin = "/home/sandbox/.cache/cargo/bin"
	// rustupHome is the box's retained RUSTUP_HOME (~/.rustup).
	rustupHome = "/home/sandbox/.cache/rustup"
)

//go:embed rust-launcher.sh
var rustLauncherScript string

// cargoCacheLinksDockerfile links Cargo's git and registry caches into the
// box cache. The cargo and rust features share it; an image emits it once.
const cargoCacheLinksDockerfile = `RUN install -d -m 0700 -o sandbox -g sandbox /home/sandbox/.cargo /home/sandbox/.cache/cargo/git /home/sandbox/.cache/cargo/registry \
    && ln -sT /home/sandbox/.cache/cargo/git /home/sandbox/.cargo/git \
    && ln -sT /home/sandbox/.cache/cargo/registry /home/sandbox/.cargo/registry \
    && chown -h sandbox:sandbox /home/sandbox/.cargo/git /home/sandbox/.cargo/registry`

// rustInstallDockerfile installs the official rustup-init after checking its
// published SHA-256, with no toolchain: rustup installs the one a project
// selects at first use, or stable through /etc/rustup/settings.toml. When
// the cargo feature is in the same image, it emits the shared cache links.
func rustInstallDockerfile(has func(string) bool) string {
	install := fmt.Sprintf(`RUN case "$(dpkg --print-architecture)" in \
        amd64) rust_target=x86_64-unknown-linux-gnu ;; \
        arm64) rust_target=aarch64-unknown-linux-gnu ;; \
        *) echo 'yoloctl rust feature: supported architectures are amd64 and arm64' >&2; exit 1 ;; \
    esac \
    && rust_tmp="$(mktemp -d)" \
    && trap 'rm -rf -- "$rust_tmp"' EXIT \
    && curl -fsSL --proto '=https' --tlsv1.2 -o "$rust_tmp/rustup-init" "https://static.rust-lang.org/rustup/dist/${rust_target}/rustup-init" \
    && curl -fsSL --proto '=https' --tlsv1.2 -o "$rust_tmp/rustup-init.sha256" "https://static.rust-lang.org/rustup/dist/${rust_target}/rustup-init.sha256" \
    && printf '%%s  %%s\n' "$(cut -d ' ' -f 1 "$rust_tmp/rustup-init.sha256")" "$rust_tmp/rustup-init" | sha256sum -c --quiet - \
    && chmod 0755 "$rust_tmp/rustup-init" \
    && CARGO_HOME="$rust_tmp/cargo" RUSTUP_HOME="$rust_tmp/rustup" "$rust_tmp/rustup-init" -y --no-modify-path --default-toolchain none \
    && install -d -m 0755 %[1]s \
    && mv "$rust_tmp/cargo/bin" %[2]s \
    && chmod -R a+rX %[1]s \
    && test -x %[2]s/rustup \
    && printf '%%s' '%[3]s' | base64 -d > %[1]s/launcher \
    && chmod 0755 %[1]s/launcher \
    && for rust_name in %[2]s/*; do ln -sf %[1]s/launcher "/usr/local/bin/${rust_name##*/}"; done \
    && install -d -m 0755 /etc/rustup \
    && printf '%%s\n' 'default_toolchain = "stable"' > /etc/rustup/settings.toml`,
		"/usr/local/lib/yoloctl/rust", rustImageBin, base64.StdEncoding.EncodeToString([]byte(rustLauncherScript)))
	links := fmt.Sprintf(`RUN install -d -m 0700 -o sandbox -g sandbox /home/sandbox/.cargo %[1]s %[2]s \
    && ln -sT %[1]s /home/sandbox/.cargo/bin \
    && ln -sT %[2]s /home/sandbox/.rustup \
    && chown -h sandbox:sandbox /home/sandbox/.cargo/bin /home/sandbox/.rustup
ENV RUSTUP_HOME=%[2]s
ENV PATH=$PATH:/home/sandbox/.cargo/bin`, rustCacheBin, rustupHome)
	shared := cargoCacheLinksDockerfile
	if has("cargo") {
		shared = ""
	}
	return joinDockerfileFragments(install, shared, links)
}
