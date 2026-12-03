# Sandbox policy DNS and mapping refresh

Verification: `10a95c539a5085045420c7d56d25eeca7b53c4cf` and accompanying changes; v0.1.10 at `f357061bf0f425f6d0a007d6fb31f575f038c827` and accompanying changes, upstream `152c59d3178039e3fbb4a5595f9fff7216a6be92` (v0.1.10, which contains #5650); re-read cited sources when changing behavior.
Patch stack checked at `5d86629a` and accompanying changes.

[FACT] A box resolves a policy-granted host name to a synthetic address that
the network supervisor maps back to the name and its authorized endpoints. A
mapping lives for the DNS answer's TTL, clamped to 1–30 seconds. A synthetic
address is never handed to another name, even after its mapping expires.
[1](#source-1) [2](#source-2)

[FACT] Before #5650 (OpenShell 0.1.6 without the `dns-mapping-refresh.patch`
backport), a TCP connect to an expired synthetic address was denied
with `transparent_tcp_mapping_denied` and returned `EACCES` to the process. A
client that keeps its own DNS answers longer than the mapping hit this on every
later connection. npm 10.9.9 caches lookups for 5 minutes, so `npm install -g`
in a box with the `npm` feature failed on package downloads after the first
requests. [3](#source-3) [4](#source-4)

[FACT] OpenShell v0.1.10 includes upstream #5650. Boxes created by yoloctl
v0.4.x used its 0.1.6 backport, `dns-mapping-refresh.patch`.
A connect to an expired, policy-backed
mapping refreshes it through the same trusted resolver and destination
validation as a box DNS query, then looks it up again
(`PolicyDnsService::lookup_for_connect`). Concurrent connects to one address
share one refresh. A failed refresh backs off for `MIN_MAPPING_TTL` (1 s) and
never authorizes expired upstream addresses. Observation-only mappings, other
ports and mappings from an older policy generation are not refreshed. The
transparent proxy uses this lookup when it stages a connection and again when
it dispatches it, rebuilding the upstream connector from the current pins.
[5](#source-5) [6](#source-6)

[FACT] New boxes select v0.1.10 with the upstream fix and ten yoloctl
patches. The ninth is `0009-readiness-ssh-logs.patch`. A box created
with the 0.1.6 backport keeps that release until recreated, and its
recorded release stays readable.
[7](#source-7) [8](#source-8)

[FACT] The supervisor's denial event carries its reason, for example
`NET:OPEN DENIED /usr/bin/node(0) -> 198.18.0.2:443 [reason:transparent_tcp_mapping_denied]`
as shown by `yoloctl box logs` on 0.1.6; v0.1.10 names the real process ID instead of 0 (#5251). [3](#source-3)

## Sources

1. <a id="source-1"></a> [Upstream policy_dns/mod.rs](https://github.com/ai-openshell/openshell/blob/152c59d3178039e3fbb4a5595f9fff7216a6be92/crates/openshell-supervisor-network/src/policy_dns/mod.rs#L57-L58) — `MIN_MAPPING_TTL`, `MAX_MAPPING_TTL`; `clamp_mapping_ttl`.
2. <a id="source-2"></a> [Upstream policy_dns/store.rs](https://github.com/ai-openshell/openshell/blob/152c59d3178039e3fbb4a5595f9fff7216a6be92/crates/openshell-supervisor-network/src/policy_dns/store.rs#L20-L22) — allocations never reused; `live_record` returns `Expired` (L583-L602).
3. <a id="source-3"></a> [Upstream proxy.rs](https://github.com/ai-openshell/openshell/blob/152c59d3178039e3fbb4a5595f9fff7216a6be92/crates/openshell-supervisor-network/src/proxy.rs#L809) — `transparent_tcp_mapping_denied`; `network_broker.rs` `tcp_denial_errno` (L1316) maps `InvalidDestination` to `EACCES`.
4. <a id="source-4"></a> [@npmcli/agent v3.0.0 lib/dns.js](https://github.com/npm/agent/blob/v3.0.0/lib/dns.js#L8-L15) — LRU of 50 lookups, `ttl = 5 * 60 * 1000`; the version bundled with npm 10.9.9 in the box image.
5. <a id="source-5"></a> [Upstream policy_dns/mod.rs](https://github.com/ai-openshell/openshell/blob/152c59d3178039e3fbb4a5595f9fff7216a6be92/crates/openshell-supervisor-network/src/policy_dns/mod.rs#L107-L160) — `ConnectLookupError`, `lookup_for_connect` with shared refresh lock and backoff; tests `expired_mapping_refresh_validates_backs_off_and_recovers` (L888), `connect_lookup_rejects_ineligible_refresh_without_dns` (L991).
6. <a id="source-6"></a> [Upstream proxy.rs](https://github.com/ai-openshell/openshell/blob/152c59d3178039e3fbb4a5595f9fff7216a6be92/crates/openshell-supervisor-network/src/proxy.rs#L1210) — `resolve_transparent_target` and dispatch reauthorization.
7. <a id="source-7"></a> [OpenShell pins](../../third_party/openshell/pins.json#L11-L65) — the ten-patch v0.1.10 stack, including the readiness and signal logging patches.
8. <a id="source-8"></a> [Recorded releases](../../internal/openshell/release.go#L141-L170) — `currentRelease` and `recordedReleases` distinguish the v0.1.10 stack from the 0.1.6 DNS backport. The `TestRecordedOpenShell016ManifestsStayReadableForExistingBoxes` fixture checks the older release.
