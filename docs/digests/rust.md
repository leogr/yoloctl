# Rust environment

Verification: `c5d2a96b433a6ee233a9647f625ae3239781038b` and accompanying changes.

[FACT] The opt-in `rust` feature installs rustup and requires `network.rust`.
At image build it downloads the official `rustup-init` and its published
SHA-256 from `static.rust-lang.org/rustup/dist/<target>/` for amd64 or arm64,
checks the digest before running it, and installs no toolchain
(`--default-toolchain none`, build-local homes). The manager and its proxy
names stay read-only in `/usr/local/lib/yoloctl/rust/bin`. Each name in
`/usr/local/bin` links one launcher, ahead of distro programs.
`/etc/rustup/settings.toml` sets rustup's Unix fallback toolchain to `stable`.
Nothing exports `RUSTUP_TOOLCHAIN`. [1](#source-1) [2](#source-2) [3](#source-3)
[12](#source-12)

[FACT] Rustup reads the project's `rust-toolchain.toml` and installs the
selected toolchain and components at first use. Toolchains live in
`RUSTUP_HOME=/home/sandbox/.cache/rustup`, Cargo's proxies and `cargo install`
programs in `/home/sandbox/.cache/cargo/bin`. `~/.rustup` and `~/.cargo/bin`
link there for processes without the image environment, and `PATH` ends with
`/home/sandbox/.cargo/bin`. Cargo's home stays `~/.cargo`, so configuration,
credentials and install records stay in the container layer. The feature
declares the cache directories `cargo/bin`, `cargo/git`, `cargo/registry` and
`rustup`. [1](#source-1) [2](#source-2) [4](#source-4) [13](#source-13)

[FACT] The box cache bind hides the image's `.cache`, so the launcher, run as
the box user, copies the image's rustup into the cache bin when it is missing
and links each missing proxy to it. It publishes the copy with a link from a
complete temporary file and keeps existing entries. A missing directory is
recreated mode 0700. It then runs the cached name with the same arguments,
working directory and status. As root, during a later image build, it runs
the image copy and writes nothing to the cache. [2](#source-2) [5](#source-5)
[14](#source-14)

[FACT] With `cargo` in the same image, `cargo` keeps its distro install and
emits the shared `git`/`registry` links once, in either order. The standalone
`cargo` recipe is unchanged. [1](#source-1) [6](#source-6)

[FACT] `network.rust` has two HTTPS (443) grants. `rustup` allows
`static.rust-lang.org` for `/home/sandbox/.cache/cargo/bin/rustup`, the file a
cold proxy also resolves to. `rust-crates` allows `crates.io`,
`static.crates.io` and `index.crates.io` for
`/home/sandbox/.cache/rustup/toolchains/*/bin/cargo` and `.../rustc`; `*` is
one path segment. OpenShell also matches recorded ancestors, so a granted
program's child inherits its access. The box user can write these paths, so
the grant cannot certify who supplied the bytes. `network.cargo` is unchanged.
[7](#source-7) [8](#source-8) [9](#source-9) [10](#source-10)

[FACT] The OCI Feature alias check omits these box-cache programs, as it does
the managed npm prefix: `linkGuard` already refuses `/home`, and composed
images with writable OCI folders keep their names. [11](#source-11)

[FACT] Ordinary recreate keeps the box cache, so toolchains, registry and
manager need no new download. Explicit cache clear, box destroy, VM
replacement and privileged boxes (no cache bind) start cold.
[13](#source-13) [15](#source-15)

[FACT] Tests run the launcher offline against a fixture manager and check
policy scope with OPA when installed. No live toolchain download or recreate
is covered by them; the smoke guide holds the manual recipe.
[9](#source-9) [14](#source-14)

## Sources

1. <a id="source-1"></a> [Feature registry](../../internal/features/features.go#L262-L285) — `cargo` and `rust` entries; `renderDockerfile` collects the composed features at L449–L456 and `renderInstall` passes them to `withFeatures` at L550–L562.
2. <a id="source-2"></a> [Rust recipe](../../internal/features/rust.go#L1) — paths, `cargoCacheLinksDockerfile`, `rustInstallDockerfile`.
3. <a id="source-3"></a> [rustup manual installation](https://rust-lang.github.io/rustup/installation/other.html#manual-installation) — `rustup-init` and its `.sha256` per target.
4. <a id="source-4"></a> [Cache directories](../../internal/features/cache.go#L1) — `RequiredCacheDirectories`.
5. <a id="source-5"></a> [Launcher](../../internal/features/rust-launcher.sh#L1) — name check, root path, publication and dispatch.
6. <a id="source-6"></a> [Shared links test](../../internal/features/rust_test.go#L115) — `TestRustAndCargoShareTheCargoCacheLinksOnce`.
7. <a id="source-7"></a> [Capability](../../internal/capabilities/capabilities.go#L331-L354) — `network.rust`.
8. <a id="source-8"></a> [Policy golden](../../internal/agentbox/testdata/policy_golden/rust.yaml#L31) — rendered `rust-crates` and `rustup`.
9. <a id="source-9"></a> [Egress tests](../../internal/agentbox/rust_egress_test.go#L25) — composition, glob scope and decisions.
10. <a id="source-10"></a> [Pinned binary attribution](../../third_party/openshell/sandbox-policy-0.1.10.rego#L144-L172) — exact, ancestor and one-segment glob matching.
11. <a id="source-11"></a> [OCI alias check](../../internal/ocifeature/runtime_env.go#L318-L344) — `networkToolPrefixes`; regression `TestAliasGuardPrefixesKeepTheirImageIdentity`.
12. <a id="source-12"></a> [rustup fallback settings](https://rust-lang.github.io/rustup/configuration.html) — Unix `/etc/rustup/settings.toml` `default_toolchain`.
13. <a id="source-13"></a> [Rust cache test](../../internal/boxcache/directories_test.go#L99) — `TestRustCacheDirectoriesRetainToolchainsUntilClear`.
14. <a id="source-14"></a> [Launcher tests](../../internal/features/rust_test.go#L259-L387) — cold, retained, cleared, root, unknown-name and concurrent calls; live recipe "Rust feature acceptance" in scripts/smoke/README.md.
15. <a id="source-15"></a> [Cache lifecycle](../../internal/agentbox/cache.go#L1) — single bind, retained start and privileged exclusion.
