# Data disk usage by account and agent

Verification: `e6d57fc8a32e3af8e4393963960c35be223994d8` and accompanying changes. The Go account-state action re-read at `6833ceb7d1d75e0cf136d598f0cbbb32eb8e3679` and accompanying changes.

[FACT] `space storage [SPACE] --disk data [--json]` sends `space.storage`
with the single flag `disk=data`. The controller accepts no flag (the system
disk report, unchanged) or exactly that one; any other selection fails before
anything is measured. The data path calls neither the system collector nor
any container or BuildKit inventory. `--disk system` is the default.
`space.storage` stays a host-only read, so box operators are refused.
[1](#source-1) [2](#source-2) [3](#source-3) [4](#source-4)

[FACT] The collector reads the verified native context's disk mount. Its
rows are each `account-state/ACCOUNT/AGENT` directory there with valid
names, whether or not a box uses it, so boxes sharing a leaf share one row.
Other entries stay in the remainder. An entry that cannot be read is
reported and the rest are still listed. Declarations are `space.yaml`,
`boxes/` and `accounts/` under the config directory, derived from the layout
paths. Controller records, enclosing directories and ext4 overhead are
"other data and filesystem reserve". The bind at
`/var/lib/yoloctl/account-state` is outside the walked tree. A missing
`account-state` means no rows. [5](#source-5) [6](#source-6) [7](#source-7)
[8](#source-8)

[FACT] Every directory is opened relative to its parent with
`O_NOFOLLOW|O_DIRECTORY`. Entries are read with `getdents` and visited in
name order. `statx` uses `AT_SYMLINK_NOFOLLOW|AT_NO_AUTOMOUNT` and requires
type, inode, blocks and mount ID. Bytes are allocated blocks times 512,
directories included. Mount identity is anchored at the disk mount, so a
nested mount is skipped. A leaf whose root is on another mount, at the
lookup or once opened, is unknown. A name
replaced by a symlink after listing is counted unfollowed. A name removed
mid-walk holds nothing. Every `statx` and `openat`, and each `getdents`
batch, first checks the context, so no read starts once a share or the
request has ended. More than 2^20 entries per row is an error. Errors
carry an errno or a fixed text, never a name below a leaf.
[9](#source-9)

[FACT] Each row's walk keeps its own inode map. Only a completed walk
commits it to the report's claimed set, so a shared inode is credited once,
to the first row in name order whose walk finished. A failed walk claims
nothing. The listing runs first, under the whole minute; on expiry it keeps
the rows listed so far. Each row, then the declarations, gets the remaining
budget divided by pending items plus one; a row stopped by its share is
"not measured within its share of the one-minute budget". Caller
cancellation ends the request. [10](#source-10) [11](#source-11)

[FACT] Other is statfs used (total minus `Bavail`) minus every row and the
declarations. It is null with `other_reason` when the disk size, the account
listing, any row or the declarations failed, or when the parts exceed used
bytes. Unmeasured rows have null bytes and a reason; a measured zero is 0.
The native `box-data` tree is outside the account and declaration rows, so
its allocations contribute to Other when that total can be measured.
JSON carries `measured_at`, `data`, `accounts` (account, agent, bytes,
reason), `declarations`, `other`, `other_reason` and `errors`. Text and JSON
give the same rows, ranked by size, unknown last, ties by displayed name.
[10](#source-10) [12](#source-12)

[FACT] The `data disk & accounts` popup runs
`space storage SPACE --disk data --json` once when it opens. It keeps live
usage first, then **What fills it** with the measured time (dated when from
another day), rows by size in spelled-out binary units, a size bar at 60 or
more columns and an owner label that wraps under its size when narrow. An
unknown row shows a dash and its reason. The explanation, Accounts and plan
usage follow from telemetry in every state; loading, error and stale-reply
handling are the shared popup's. [13](#source-13) [14](#source-14)
[15](#source-15)

[FACT] Tests cover owners with an idle leaf, stray entries, declarations and
the residual against the existing `diskUsage` walk; hard links with a failed
first owner; sparse files; symlinks, mounts at either look and a directory
swapped for a symlink; private names; a slow owner, a flat one and a slow
listing; a failed entry beside healthy agents; no read after cancellation;
selection, operator refusal and the CLI; and the popup at several widths.
No live VM measurement is established by them. [16](#source-16)
[17](#source-17) [18](#source-18)

## Sources

1. <a id="source-1"></a> [Selection](../../cmd/yoloctl/space_storage_data.go#L54-L67) — `dataStorageView`, `parseSpaceStorageFlags`; dispatch in `controller_views.go` at L289–L297.
2. <a id="source-2"></a> [CLI](../../cmd/yoloctl/space_storage.go#L482-L524) — `--disk` validation, data request and rendering; help at L436–L443; completion in `completion.go` at L242.
3. <a id="source-3"></a> [Host-only entry](../../cmd/yoloctl/controller_internal.go#L141) — `space.storage` has no box scope.
4. <a id="source-4"></a> [Non-Linux stub](../../cmd/yoloctl/space_storage_data_other.go#L12) — `runDataStorageView`.
5. <a id="source-5"></a> [Source](../../cmd/yoloctl/space_storage_data_linux.go#L22-L72) — `accountStateDir`, `nativeDataStorageSource` from `spaceenv.Current`.
6. <a id="source-6"></a> [Physical tree](../../internal/accountstate/guest_linux.go#L124-L176) — `account-state` on the disk and its bind (`openGuestAccountState`, `bindAccountState`); `AccountStateRoot` in `layout.go` at L417.
7. <a id="source-7"></a> [Declaration paths](../../internal/layout/layout.go#L324-L391) — `SpaceConfigPath`, `BoxesDir`, `AccountsDir`; `ConfigDir` checked in `spaceenv/trusted.go` at L64–L65.
8. <a id="source-8"></a> [Enumeration](../../cmd/yoloctl/space_storage_data_linux.go#L273-L400) — `subdirs`, `leaves`, `leaf`, `declarationTrees`.
9. <a id="source-9"></a> [Walker](../../cmd/yoloctl/space_storage_data_linux.go#L82-L271) — `dataStatAt`, `dataOpenAt`, errors, the checked `stat`/`open`, `dirNames`, `entry`.
10. <a id="source-10"></a> [Collector](../../cmd/yoloctl/space_storage_data_linux.go#L402-L554) — `sortDataLeaves`; `collectDataStorage` at L421: claims, budget, remainder.
11. <a id="source-11"></a> [Reply](../../cmd/yoloctl/space_storage_data_linux.go#L74-L80) — `runDataStorageView` returns `ctx.Err()`.
12. <a id="source-12"></a> [Report](../../cmd/yoloctl/space_storage_data.go#L24-L52) — JSON fields and labels; text in `writeDataStorage` at L73–L140.
13. <a id="source-13"></a> [Popup](../../internal/tui/spaceview/popup.go#L357-L370) — `openDisk` command and decode.
14. <a id="source-14"></a> [Rows](../../internal/tui/spaceview/disk_usage.go#L14-L159) — `dataFillLines`, `binaryBytes`.
15. <a id="source-15"></a> [Composition](../../internal/tui/spaceview/disk_accounts.go#L21-L40) — `diskLines` order.
16. <a id="source-16"></a> [Collector tests](../../cmd/yoloctl/space_storage_data_linux_test.go#L88-L565) — fixture disk, boundaries, partial listings, mounts, shares and cancellation.
17. <a id="source-17"></a> [Selection tests](../../cmd/yoloctl/space_storage_data_test.go#L17-L141) — dispatch, authorization and CLI.
18. <a id="source-18"></a> [Popup tests](../../internal/tui/spaceview/disk_usage_test.go#L29-L166) — ranking, widths, unknown rows, stale reply, units and ties; `TestDiskAccountComparisonWidths` in `disk_plan_test.go` for loading and read errors.
