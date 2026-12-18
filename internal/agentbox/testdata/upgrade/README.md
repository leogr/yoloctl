# Stable text upgrade inputs

All data is synthetic. The original writers were executed in disposable detached
clones, with isolated configuration and native-data directories. No live room,
configuration, credential or account state was copied.

| Path | Provenance |
|---|---|
| `base/declarations/*.yaml` | `Config.Save` then `Load` at `df91933d70c1c43e769e7f112271a3415307ebf3`. Synthetic, fixed declaration identities, workdirs, mounts, triggers, role snapshot, OCI locks and named features. |
| `base/catalog/` | `features.SaveUser` and `agentprofile.Profile.Save` at the same revision. The custom profile selects chat via its profile requirements only. |
| `base/collision-catalog/` | `features.SaveUser` at the same revision for the formerly available custom name `yolo.team`. Use this catalog separately. |
| `release/released.yaml` | `Config.Save` then `Load` at tag `v0.5.0` (`cf438cae7e03d2ab30246241b487dfb4dfba0a23`). This release left ordinary declaration IDs absent. |
| `base/version.json` | The base revision's actual CLI `version --json`, with version `v0.5.0-608-gdf91933d7` and synthetic selected bundle `aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa`. |
| `release/version.json` | The release revision's actual CLI `version --json`, with version `v0.5.0` and synthetic selected bundle `bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb`. |
| `edited/` | Manually edited variants of the captured declarations. These are deliberately incompatible or contain current and obsolete fields together. They are never represented as saved output from an old build. |

The base and release CLIs were built with Go 1.27.5 on linux/amd64, using
`-X github.com/leogr/yoloctl/internal/buildinfo.Version=VERSION` and
`-X github.com/leogr/yoloctl/internal/controller.BuildID=BUNDLE` to stamp the
synthetic selections. Their JSON config and cache paths belong to isolated
disposable folders.

The two installed prompt fixtures came from the original installer at
`a95644f7856d929890704d80f6652933cad1ff4e` and
`df91933d70c1c43e769e7f112271a3415307ebf3`. The personal and verified
Codex files and receipts under `codex/` came from the base's real allocation
writer and a newly allocated explicitly mounted synthetic personal file.
They accompany the prompt foundation and are exercised there.

`TestRetainedUpgradeFrozenCodexParticipants` pairs the captured declarations
with a disposable old-room fixture. It generates fresh member credentials in
its temporary storage and never freezes credential files. The exact reserved
server declaration's identity is adjusted to the fixture room's reservation.
The old stopped run is observed through a fake nerdctl engine and the existing
inspection decoder. Both folder sentinels, original declaration bytes and
retirement evidence are checked against the real upgrade inventory and worker.

The hashes in `SHA256SUMS` cover captured declaration, catalog, version and
edited variant inputs. The earlier bind fixture remains
`../mounts-12fbbfb1a.yaml`.
