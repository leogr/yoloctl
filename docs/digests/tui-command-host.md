# Host commands and other spaces in command cards

Verification: `1f405f25f7f4748ba0c1d6401a63ab9161cd5b92` and accompanying changes.

[FACT] Four host commands get a **⚠ Confirm** chip, always asked first and
never one click ([Confirm chips](tui-command-confirm.md)). Each names its effect:
- `space list` (`--json`) and `box list --all-spaces` (`--json`, `--running`,
  `--state`): `host-wide-read`, "Reads every space on this host". They name
  no space, bind nothing and read no controller, so they keep their chip
  while the pane's space is stopped (the source-pane checks stay).
- `space stop` (no flag): `space-stop`, every box and session of the space
  ends. A card writes the pane's space in as its argument, so `space stop` in
  a VM Follow of `trial` shows, copies and runs `space stop trial`. Its
  host handler checks the target's locked bootstrap against the disk the
  chip showed before VM lookup, drain, shutdown or disk-grow settlement.
  When the disk differs, the command refuses and gives the ordinary host
  command for stopping the space currently using that name. An ordinary
  host stop carries no card claim. [3](#source-3) [8](#source-8) [9](#source-9)
- `box cp BOX:PATH DEST` (`--space`, `--overwrite`): `host-file`; with DEST
  `-`, `host-stdout`, a tar stream in the tab.

A line classed by its flags alone (these, and `box list`) must carry exactly
the class and words they give. A host command's chip attaches no claim to
controller requests, except `box cp`'s export. [1](#source-1) [2](#source-2)

[FACT] On a `box cp` click the host TUI resolves DEST with the exporter's own
read-only steps (`boxexport.Resolve`: it opens the parent as Copy does, so a
missing parent folder refuses, and for a named source into an existing
directory it looks at the entry Copy will publish). It works from the working
directory the tab runs in. The popup names the effect on the path that is
published:
- creates it;
- merges into an existing directory (a `PATH/.` merge), saying whether
  existing regular files may be replaced (`--overwrite`) or stop the copy;
- for a named source, whose kind is known only once it is read, the effect
  that depends on it: "If the source is a directory, merges into …; a file
  is refused", or "If the source is a file, replaces the regular file …
  (--overwrite); a directory is refused".

A copy the CLI would refuse shows its reason instead of a popup. The resolved path and
effect stay in the host-side claim (`YOLOCTL_PRESENT`); `Request.Present`
carries none. Once the archive is staged and right before publication
(`Options.BeforePublish`, given the staged root's name, which a linked
source can make differ from the typed one), the copy resolves again and
publishes nothing if the effect or the entry changed. Before that, the
folders it publishes through (the parent, and an existing target folder)
must still be the ones those paths name, so a folder moved during the
transfer, with another in its place, receives nothing. The export request carries the chip's claim. The worker
reads the declaration once it has selected the full container ID, so a
same-name replacement copies nothing. [4](#source-4) [5](#source-5)

[FACT] A line naming another space than the one its view shows asks first
(`other-space`) on top of its own words, whatever its class. Its card reads
`box.run-target` from that space's own controller: one observation per space,
made at its first card. A stopped space is never started, and its chip stays
Copy ("space prod is not running"). A space-level line binds that space's
disk alone, so an empty running space still has its target. Named reads
(`box logs`, `show`, `inspect`, `session`, `diff`) resolve the box by name.
Start, stop and restart also resolve a box by name when it has no declaration
ID. Other named effects bind the shown ID. The claim names the line's space
and the view's as its source. The TUI compares the chip's disk with the line's space's host
record, and, apart from it, the disk of what the view shows
(`PresentSourceDisk`) with the view's own space's record; the card checks
the latter as well. The controller and the check under the lock compare the line's own
words, without `other-space`. [6](#source-6) [7](#source-7)

## Sources

1. <a id="source-1"></a> [Host lines](../../cmd/yoloctl/presenter_run.go#L171-L196) — `runLines` (`space.list`, `space.stop`, `box.cp`, `box.list`'s `all-spaces`), `hostWide`, `flagClassed`, `lineWarning`, `lineClassFits`, `presentWarning` and `presentRequest`; `TestHostLines` and `TestHostChips` in presenter_host_test.go.
2. <a id="source-2"></a> [space stop pinning](../../cmd/yoloctl/presenter_commands.go#L136) — `pinCommand`, `positionalCount`.
3. <a id="source-3"></a> [Host stop](../../cmd/yoloctl/controller_lifecycle.go#L215-L231) — `hostControllerLifecycle` checks the bootstrap it loaded under the lock at lines 138–149.
4. <a id="source-4"></a> [Destination](../../internal/boxexport/resolve.go#L30) — `Resolve`; `resolveCPDestination`, `cpEffectWords`, `checkPresentedCPDestination` in presenter_run.go; `BeforePublish` in export.go, set in agentbox_cp.go; tests in presenter_cp_test.go and resolve_test.go.
5. <a id="source-5"></a> [Export binding](../../cmd/yoloctl/agentbox_cp_worker.go#L67) — `exportRetainedBox`; `admitPresentedRequest`'s `box.files.export` branch in presenter_run.go (one copy word, plus other-space for another space).
6. <a id="source-6"></a> [Other spaces](../../cmd/yoloctl/presenter_observe.go#L391) — `presenterRun.observation`, `otherWatchKey`, `shown`, `card`; `presentArgv`, `withoutOther`, `classFits` in presenter_run.go; tests in presenter_other_test.go.
7. <a id="source-7"></a> [TUI disk](../../internal/tui/present.go#L52) — `handlePresentRequest`, `PresentDecision.Space`; test in present_test.go.
8. <a id="source-8"></a> [Disk comparison](../../cmd/yoloctl/presenter_run.go#L995-L1000) — `checkPresentedStopDisk`.
9. <a id="source-9"></a> [Host regression](../../cmd/yoloctl/presenter_host_test.go#L97-L219) — `TestPresentedSpaceStopChecksTheDisk`.
