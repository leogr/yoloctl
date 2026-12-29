package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"slices"
	"strings"
	"syscall"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentboximage"
	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/agentsession"
	"github.com/leogr/yoloctl/internal/boxrole"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/capabilities"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/imagename"
	"github.com/leogr/yoloctl/internal/logging"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/ocifeature"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"

	"github.com/leogr/yoloctl/internal/strictyaml"
	"github.com/leogr/yoloctl/internal/trigger"
)

// newAgentboxReconcileCmd wires `yoloctl box reconcile NAME`. It loads the box
// YAML (erroring if the box has no declaration), then runs Reconcile against the
// live VM state via LiveInspector + LiveApplier. Prints what changed.
//
// `--dry-run` runs Diff only, printing the strategy that would be
// taken and the port-forward delta.
func newAgentboxReconcileCmd() *cobra.Command {
	var (
		spaceName string
		dryRun    bool
		rebuild   bool
	)
	cmd := &cobra.Command{
		Use:   "reconcile BOX",
		Short: "Reconcile a box runtime with its manifest",
		Long: `Loads the box declaration through the running space controller,
diffs against the actual VM state, and applies the changes. A missing
declaration is an error; use box edit to change an existing declaration.

  - Create   — container doesn't exist (initial provisioning).
  - Recreate — an immutable field changed (image, resources, mounts).
  - Restart  — the computed policy changed; the saved policy is
               qualified, then the sandbox is stopped and started with
               only that policy (the previous one is never restored).
               A pre-native box is stopped and refused instead: the
               saved policy stays, and only box recreate applies it.
  - Live     — only port forwards changed; no container disturbance.

  yoloctl box reconcile coder
  yoloctl box reconcile coder --space prod-untrusted
  yoloctl box reconcile coder --dry-run    # see the plan; do nothing
  yoloctl box reconcile coder --rebuild    # force a fresh composed-image build

Idempotent: re-reconciling against already-reconciled state is a no-op.

--rebuild forces a fresh build of the box's feature-composed runtime image
(cache-busted, so ` + "`latest`" + `-pinned features like go/agy/claude/codex/opencode/pi refetch) and
then recreates the container — even though the content-addressed image ref is
unchanged. Use it to pull a newer ` + "`latest`" + ` into an existing box; an ordinary
reconcile reuses the cached image.

When reconcile creates or replaces an agent container, including with --rebuild, it also requests the agent session without attaching. The agent can use the account, consume quota and run session triggers.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := resolveSpaceFlag(cmd, &spaceName); err != nil {
				return err
			}
			if err := validateAgentboxName(args[0]); err != nil {
				return err
			}
			if dryRun && rebuild {
				return asUserError(errors.New("--dry-run and --rebuild are mutually exclusive"))
			}
			return runReconcile(cmd.Context(), cmd.OutOrStdout(), cmd.ErrOrStderr(),
				spaceName, args[0], dryRun, rebuild)
		},
	}
	cmd.Flags().StringVar(&spaceName, "space", defaultSpaceName, "Space hosting the box")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "Print the plan without applying it")
	cmd.Flags().BoolVar(&rebuild, "rebuild", false, "Force a fresh build of the feature-composed image (cache-busted) and recreate the box")
	return cmd
}

// newAgentboxDiffCmd is `yoloctl box diff NAME` — shorthand for
// `box reconcile NAME --dry-run`, kept as a first-class subcommand
// because "diff" is what users with kubectl muscle memory will reach
// for.
func newAgentboxDiffCmd() *cobra.Command {
	var spaceName string
	cmd := &cobra.Command{
		Use:   "diff BOX",
		Short: "Show the reconcile plan without applying it (like `reconcile --dry-run`)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := resolveSpaceFlag(cmd, &spaceName); err != nil {
				return err
			}
			if err := validateAgentboxName(args[0]); err != nil {
				return err
			}
			return runReconcile(cmd.Context(), cmd.OutOrStdout(), cmd.ErrOrStderr(),
				spaceName, args[0], true, false)
		},
	}
	cmd.Flags().StringVar(&spaceName, "space", defaultSpaceName, "Space hosting the box")
	return cmd
}

// runReconcile is the shared reconcile/diff entry point. dryRun true:
// only compute and print the DiffPlan. dryRun false: also call
// Reconcile and print the ReconcileResult. rebuild true forces a fresh
// composed-image build + recreate (see runRebuild); it is rejected with
// dryRun by the caller.
func runReconcile(ctx context.Context, out, errw io.Writer, spaceName, name string, dryRun, rebuild bool) error {
	lock, err := lockSessionBoxFn(spaceName, name)
	if err != nil {
		return fmt.Errorf("acquire reconcile lock: %w", err)
	}
	defer lock.Release()

	client := container.New(spaceName)
	cfg, err := loadBoxCommandManifest(ctx, spaceName, name)
	if err != nil {
		return err
	}

	if dryRun {
		// Compute the plan against actual state and print it; do
		// not call Reconcile. This is the diff path.
		inspector := agentbox.LiveInspector{Client: client}
		actual, err := inspector.Inspect(ctx, cfg)
		if err != nil {
			return fmt.Errorf("inspect actual state: %w", err)
		}
		return printDryRun(out, cfg, actual)
	}

	// apply may have to Create (container gone) or Recreate, so run the
	// same VM-side preflight as every other create/recreate path (strict
	// account existence included). The dry-run branch above returns before
	// here — diff is read-only.
	agentSession := newAgentAllocation(ctx, cfg)
	var result agentbox.ReconcileResult
	if rebuild {
		if err := preflightAgentboxRuntime(ctx, client, cfg, true); err != nil {
			return err
		}
		inspector := agentbox.LiveInspector{Client: client}
		applier := newManagedLiveApplier(client, errw)
		result, err = runRebuild(ctx, lock, errw, client, cfg, inspector, applier, agentSession.prepare)
	} else {
		result, err = reconcileManagedWithAllocation(ctx, lock, client, cfg, errw, agentSession.prepare)
		if err == nil {
			err = printReconcileResult(name, result)
		}
	}
	if err != nil {
		return err
	}
	return agentSession.finish(lock, result, errw)
}

// agentAllocation is the session step of a reconcile that creates or
// replaces an agent container: prepare runs as the allocation callback,
// after the plan's refusals and before teardown, and finish requests the
// detached agent session once after a successful apply. A deliberately
// stopped creation, an agentless box and an apply without allocation start
// nothing.
type agentAllocation struct {
	ctx context.Context
	cfg *agentbox.Config
}

func newAgentAllocation(ctx context.Context, cfg *agentbox.Config) *agentAllocation {
	return &agentAllocation{ctx: ctx, cfg: cfg}
}

func (a *agentAllocation) prepare() error {
	if !a.cfg.HasAgent() || agentbox.StoppedCreation(a.ctx) {
		return nil
	}
	if _, _, err := trackingForLaunch(a.cfg, sessionStartOptions{}); err != nil {
		return err
	}
	var err error
	a.ctx, err = prepareSessionLaunch(a.ctx, a.cfg.Space, a.cfg.Name, true)
	return err
}

// finish releases the caller's box lock so session tracking can take it,
// then starts the agent without attaching. The caller keeps its space guard.
func (a *agentAllocation) finish(lock *agentsession.BoxLock, result agentbox.ReconcileResult, errw io.Writer) error {
	if !a.cfg.HasAgent() || agentbox.StoppedCreation(a.ctx) {
		return nil
	}
	if !result.ContainerCreated && !result.ContainerRecreated {
		if result.ContainerRestarted {
			cliNotice(logging.Box, "box %s: the policy restart interrupted any running agent session. To start a session, run yoloctl box attach %s --space %s", a.cfg.Name, a.cfg.Name, a.cfg.Space)
		}
		return nil
	}
	lock.Release()
	return startDetachedAgent(a.ctx, a.cfg, errw, true, false, false, sessionStartOptions{})
}

// runRebuild forces a fresh build of the box's feature-composed runtime image
// and recreates the container. The composed ref is content-addressed by recipe,
// so a same-recipe `latest` refresh does NOT move the ref — an ordinary
// reconcile would see "in sync" and do nothing. So --rebuild carries its own
// explicit signal: the controller has already rebuilt the image (cache-busted);
// taking it over here publishes it under the same tag. Then we drive a recreate
// directly rather than reading a Diff verdict, and Create uses that image.
func runRebuild(ctx context.Context, lock *agentsession.BoxLock, errw io.Writer, client *container.Client, cfg *agentbox.Config, inspector agentbox.LiveInspector, applier agentbox.Applier, prepareAllocation func() error) (agentbox.ReconcileResult, error) {
	var result agentbox.ReconcileResult
	if err := cfg.Validate(); err != nil {
		return result, fmt.Errorf("validate config: %w", err)
	}
	applier = withSessionSettlement(ctx, applier, client, cfg, lock)
	if err := agentbox.ValidateChatDeclaration(cfg); err != nil {
		return result, err
	}
	policy, err := agentbox.ComposePolicy(cfg)
	if err != nil {
		return result, err
	}
	candidates, err := agentbox.RuntimeFeatures(cfg)
	if err != nil {
		return result, err
	}
	plan, err := cfg.FeaturePlan()
	if err != nil {
		return result, err
	}
	if prepareAllocation != nil {
		if err := prepareAllocation(); err != nil {
			return result, err
		}
	}
	if _, err := agentboximage.RequirePreparedRuntimeImage(ctx, cfg.Image, candidates,
		agentboximage.Options{Force: true, FeaturePlan: plan}); err != nil {
		return result, fmt.Errorf("rebuild composed image: %w", err)
	}
	// The preflight ran before the build, which can take minutes.
	spacecfg, err := effectiveSpaceConfig(cfg.Space)
	if err != nil {
		return result, err
	}
	if err := requireBoxFolders(ctx, cfg, spacecfg); err != nil {
		return result, err
	}
	actual, err := inspector.Inspect(ctx, cfg)
	if err != nil {
		return result, fmt.Errorf("inspect actual state: %w", err)
	}
	if actual.Exists {
		if err := applier.Recreate(ctx, cfg, policy); err != nil {
			return result, fmt.Errorf("recreate container: %w", err)
		}
		result.ContainerRecreated = true
		cliInfo(logging.Box, "Box %q: rebuilt composed image and recreated.", cfg.Name)
	} else {
		if err := applier.Create(ctx, cfg, policy); err != nil {
			return result, fmt.Errorf("create container: %w", err)
		}
		result.ContainerCreated = true
		cliInfo(logging.Box, "Box %q: built composed image and created.", cfg.Name)
	}
	if err := settlePreviousLaunch(ctx, client, cfg, lock, sessionEndedByRecreate); err != nil {
		return result, err
	}
	connectStartedChatParticipantFn(ctx, cfg, errw)
	return result, nil
}

// printDryRun assembles the diff plan and writes a human-readable
// summary. Calls the same policy composition and diff logic as Reconcile
// uses, then stops before any Applier call.
func printDryRun(out io.Writer, cfg *agentbox.Config, actual agentbox.ActualState) error {
	if err := printTeamChatDiff(out, cfg); err != nil {
		return err
	}
	if mounts, err := agentbox.ResolveDataMounts(cfg); err == nil {
		writeDataMountView(out, mounts)
	}
	desired, err := agentbox.ComposePolicyForContainer(cfg, actual)
	if err != nil {
		// Don't fail the dry-run on a missing policy — still useful
		// to see the container-level diff. Just note it.
		cliWarn(logging.Box, "cannot compute desired policy: %v\n(showing container-level diff only; policy diff skipped)", err)
		desired = actual.PolicyContent // forces "policy unchanged" branch
	}
	desiredImage, _, err := agentbox.ResolvedImage(cfg)
	if err != nil {
		cliWarn(logging.Box, "cannot resolve runtime image: %v\n(showing diff with the image axis skipped)", err)
		desiredImage = actual.Image // forces "image unchanged" branch
	}
	plan := agentbox.Diff(cfg, actual, desiredImage, desired)
	// A new container cannot be made on a damaged copy of the box programs:
	// the plan names the space recreation instead of a box recreate.
	var damage error
	if plan.NeedsCreate || plan.NeedsRecreate || plan.HelperRecreateReason != "" {
		damage = damagedProgramSetFn(cfg.Space)
	}
	sayDamage := func() {
		if damage != nil {
			_, _ = fmt.Fprintln(out, damage)
			damage = nil
		}
	}

	if plan.HelperRecreateReason != "" {
		if damage != nil {
			_, _ = fmt.Fprintf(out, "HELPER: %s.\n", strings.TrimSuffix(plan.HelperRecreateReason, "."))
		} else {
			_, _ = fmt.Fprintf(out, "HELPER: %s. Apply with yoloctl box recreate %s --space %s.\n", strings.TrimSuffix(plan.HelperRecreateReason, "."), cfg.Name, cfg.Space)
		}
		if !plan.HasChanges() {
			sayDamage()
			return nil
		}
	}

	switch {
	case plan.NeedsCreate:
		_, _ = fmt.Fprintf(out, "PLAN: create container (%s)\n", plan.CreateReason)
	case plan.NeedsRecreate:
		_, _ = fmt.Fprintf(out, "PLAN: recreate container (%s)\n", plan.RecreateReason)
	case plan.NeedsRestart:
		_, _ = fmt.Fprintf(out, "PLAN: restart container (%s)\n", plan.RestartReason)
	default:
		if plan.PolicyNote != "" {
			_, _ = fmt.Fprintf(out, "NOTE: %s\n", plan.PolicyNote)
		}
		if len(plan.PortForwardsToAdd) == 0 && len(plan.PortForwardsToRemove) == 0 {
			_, _ = fmt.Fprintln(out, "PLAN: no changes")
			return nil
		}
		_, _ = fmt.Fprintln(out, "PLAN: live port-forward updates only")
	}
	sayDamage()
	if len(plan.PortForwardsToRemove) > 0 {
		_, _ = fmt.Fprintln(out, "  Port forwards to remove:")
		for _, pf := range plan.PortForwardsToRemove {
			_, _ = fmt.Fprintf(out, "    - %d:%d\n", pf.Published, pf.Target)
		}
	}
	if len(plan.PortForwardsToAdd) > 0 {
		_, _ = fmt.Fprintln(out, "  Port forwards to add:")
		for _, pf := range plan.PortForwardsToAdd {
			_, _ = fmt.Fprintf(out, "    + %d:%d\n", pf.Published, pf.Target)
		}
	}
	return nil
}

// newAgentboxEditCmd wires `yoloctl box edit NAME`. It operates on the box
// manifest rather than the computed, bind-mounted policy.yaml: writes the
// current Config to a
// temp file, opens $EDITOR, parses + Saves the result, then
// reconciles. No-op when the user closes the editor without
// changes.
func newAgentboxEditCmd() *cobra.Command {
	var spaceName string
	cmd := &cobra.Command{
		Use:   "edit BOX",
		Short: "Edit the box YAML in $EDITOR and apply the requested changes",
		Long: `Fetches the box declaration from the running space controller and
opens a temporary copy in your local $EDITOR (default ` + "`vi`" + `). On save,
the controller rejects concurrent changes, validates and writes the result
atomically, then applies the changes requested by the edit. Existing drift
that requires recreation keeps its explicit recreation remedy.

  EDITOR=nano yoloctl box edit coder
  yoloctl box edit reviewer --space prod-untrusted

The box must already have a declaration; ` + "`box edit`" + ` never
creates one (a missing YAML is a clear error).

When this command creates or replaces an agent container, it also requests the agent session without attaching. The agent can use the account, consume quota and run session triggers.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := resolveSpaceFlag(cmd, &spaceName); err != nil {
				return err
			}
			if err := validateAgentboxName(args[0]); err != nil {
				return err
			}
			return runEdit(cmd.Context(), cmd.OutOrStdout(), spaceName, args[0])
		},
	}
	cmd.Flags().StringVar(&spaceName, "space", defaultSpaceName, "Space hosting the box")
	return cmd
}

func runEdit(ctx context.Context, out io.Writer, spaceName, name string) error {
	var box *agentsession.BoxLock
	lock := func() (func(), error) {
		return lockManifestEdit(ctx, spaceName, func() (func(), error) {
			l, err := lockSessionBoxFn(spaceName, name)
			if err != nil {
				return nil, err
			}
			box = l
			return l.Release, nil
		})
	}
	release, err := lock()
	if err != nil {
		return fmt.Errorf("acquire reconcile lock: %w", err)
	}
	defer func() {
		if release != nil {
			release()
		}
	}()

	client := container.New(spaceName)
	cfg, err := loadBoxCommandManifest(ctx, spaceName, name)
	if err != nil {
		return err
	}

	ctx = withPreviousBoxPermissions(ctx, cfg)
	manifestSnapshot, err := snapshotEditFile(cfg.Path())
	if err != nil {
		return err
	}
	spaceSnapshot, err := snapshotEditSpace(spaceName)
	if err != nil {
		return err
	}
	pre, err := strictyaml.Marshal(cfg)
	if err != nil {
		return fmt.Errorf("marshal current config: %w", err)
	}
	tmp, err := os.CreateTemp("", "yoloctl-agentbox-"+name+"-*.yaml")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	removeTemp := true
	defer func() {
		if removeTemp {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := tmp.Write(pre); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	release()
	release = nil
	if err := runEditor(ctx, tmpPath); err != nil {
		return err
	}
	post, err := os.ReadFile(tmpPath)
	if err != nil {
		return err
	}
	if bytes.Equal(pre, post) {
		cliInfo(logging.Box, "no changes")
		return nil
	}

	edited, err := agentbox.ParseEditedManifest(post)
	if errors.As(err, new(agentbox.EphemeralSourceError)) {
		return asUserError(err)
	}
	if err != nil {
		return fmt.Errorf("parse edited YAML: parse %s: %w", tmpPath, err)
	}
	if edited.Name != name || edited.Space != spaceName {
		return asUserError(errors.New("box edit cannot change the box name or space; use box copy"))
	}
	release, err = lock()
	if err != nil {
		removeTemp = false
		return fmt.Errorf("reacquire edit lock (edits kept at %s): %w", tmpPath, err)
	}
	// The reacquired space guard is the witness the session step after a
	// replacement needs, as the command wrapper's is for box set; it ends
	// with the guard.
	held, unlock := true, release
	release = func() { held = false; unlock() }
	ctx = container.WithExpectedRuns(context.WithValue(ctx, spaceHeldKey{}, func() bool { return held }))
	spaceUnchanged := spaceSnapshot.unchanged()
	if !spaceUnchanged || !manifestSnapshot.unchanged() {
		removeTemp = false
		if spaceUnchanged {
			_, loadErr := agentbox.Load(spaceName, name)
			if missingBoxAfterLookup(ctx, spaceName, name, loadErr) {
				cliNotice(logging.Host, "edits kept at %s", tmpPath)
				return missingBox(spaceName, name)
			}
		}
		return asUserError(fmt.Errorf("box or space changed while editing; retry against current state (edits kept at %s)", tmpPath))
	}
	// We want Save to land at the canonical config path. Construct a fresh
	// Config with the edited content but no path so Save resolves it.
	edited = withCanonicalPath(edited)
	if err := validateSessionSettings(edited, false, true); err != nil {
		return err
	}
	previous, _ := agentbox.ParseManifest(pre)
	if err := settleEditedBinds(previous, edited, "", nil); err != nil {
		return err
	}
	if err := checkEditedPorts(previous, edited); err != nil {
		return err
	}
	if err := agentbox.SelectEditedRole(previous, edited); err != nil {
		return asUserError(err)
	}
	plan, err := prepareTeamBoxChange(ctx, previous, edited, previous.Role != edited.Role)
	if err != nil {
		return err
	}
	after, err := strictyaml.Marshal(edited)
	if err != nil {
		return err
	}
	if err := warmBoxChange(ctx, client, edited, plan); err != nil {
		return err
	}
	return applyBoxChange(ctx, box, out, client, edited, plan, !bytes.Equal(pre, after), func() error { return saveRepointableBoxManifest(edited) })
}

// checkEditedPorts adds the way to correct the entry: the box exists.
func checkEditedPorts(saved, edited *agentbox.Config) error {
	if err := agentbox.CheckPortBindings(saved, edited); err != nil {
		return asUserError(fmt.Errorf("%w with yoloctl box edit %s --space %s", err, edited.Name, edited.Space))
	}
	return nil
}

// runEditor opens path in the user's $EDITOR (or `vi` when unset) and
// waits for the editor to exit. Editor stdio is wired to the user's
// terminal so curses-based editors work.
func runEditor(ctx context.Context, path string) error {
	resumeSteps := suspendCLISteps()
	defer resumeSteps()
	editor := os.Getenv("EDITOR")
	if editor == "" {
		editor = "vi"
	}
	cmd := exec.CommandContext(ctx, editor, path)
	if strings.ContainsAny(editor, "|&;<>()$`\\\"' \t\n*?[#~=%") {
		_, err := exec.LookPath(editor)
		if errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist) ||
			errors.Is(err, syscall.ENAMETOOLONG) {
			cmd = exec.CommandContext(ctx, "/bin/sh", "-c", editor+` "$@"`, "sh", path)
		}
	}
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

// withCanonicalPath returns a Config that will Save to the
// canonical BoxPath(name) on the next Save call. agentbox.Open
// sets the path field to the input path, but for `edit` that input
// is a tmp file we don't want to overwrite our config from.
func withCanonicalPath(c *agentbox.Config) *agentbox.Config {
	// Re-marshal + Open from the canonical path's directory: easier
	// to round-trip than to expose a setter. Performance is not an
	// issue at agentbox-edit cadence.
	raw, err := strictyaml.Marshal(c)
	if err != nil {
		// Should not happen — c just came from Open. Fall through
		// and let Save's Validate catch any latent issue.
		return c
	}
	// Use a path-less copy: Save will resolve BoxPath(c.Name).
	fresh := &agentbox.Config{}
	_ = yaml.Unmarshal(raw, fresh)
	// SchemaVersion is filled in by Open; preserve.
	fresh.SchemaVersion = c.SchemaVersion
	return fresh
}

// newAgentboxSetCmd wires `yoloctl box set NAME [flags]`.
// Mutates one or more scalar Config fields, then reconciles. Each
// flag is optional; only the ones the user explicitly passes are
// applied (Cobra's Changed() check distinguishes "user said
// --read-only=false" from "user didn't say anything").
//
// Scalar fields + ad-hoc --allow appends (which carry list semantics
// but compose additively rather than replacing). Ports need their own
// surface on `set` (`port forward`); --mount adds a target or resizes a tmpfs,
// and box edit changes or removes the rest.
func newAgentboxSetCmd() *cobra.Command {
	var (
		role              string
		spaceName         string
		image             string
		cpus              string
		memory            string
		readOnly          bool
		unconfinedNetwork bool
		privileged        bool
		sessionCommand    []string
		triggerList       string
		model             string
		effort            string
		agentExtraArgs    []string
		sessionDefault    string
		featureNames      []string
		extraFeatures     []string
		featureOptions    []string
		capabilities      []string
		secrets           []string
		mountSpecs        []string
	)
	cmd := &cobra.Command{
		Use:   "set BOX [flags]",
		Short: "Change box settings and apply the requested changes",
		Long: `Updates one or more fields in the box declaration through the running
space controller and applies the changes requested by the supplied flags.

  yoloctl box set coder --image localhost/yoloctl/agentbox:ubuntu-24.04
  yoloctl box set coder --read-only=false --cpus 4 --memory 4g
  yoloctl box set coder --capability network.github
  yoloctl box set coder --features go,github
  yoloctl box set coder --model opus
  yoloctl box set demo --agent-session-default=new
  yoloctl box set publisher --secret GITHUB_TOKEN_WORK:GH_TOKEN
  yoloctl box set builder --mount tmpfs:/tmp/yolo-ci:size=8g

--secret adds an account mapping. Use box edit to remove or remap a rule.
--mount adds a mount at a new target or resizes a tmpfs; a tmpfs is emptied
whenever its container stops. Use box edit to change or remove a mount.
Applying a mapping change to an existing container requires box recreate.

` + "`--read-only`" + ` toggles the fs.workdir.write capability (true removes it →
/workdir read-only, false adds it → read-write). ` + "`--capability`" + ` appends
positive grants to the YAML's ` + "`capabilities:`" + ` list (additive — duplicates
are skipped). Remove a capability by editing the YAML with ` + "`box edit`" + `;
inspect the resulting policy with ` + "`box inspect`" + `.

A capability or feature name no catalog defines is rejected before anything
is saved. Repeating an unchanged value does nothing. If earlier drift already
requires recreation, the command saves the requested settings and names the
recreation remedy. A team switch that would enroll or revoke a member is
refused before saving until that recreation succeeds. Change privilege or
secret mappings separately and recreate before switching team mode.
An explicit role selection also checks the installed text.
If the running box already matches its saved settings, changing the installed
role text restarts the box. Its agent session default applies at launch.
A stopped box gets the text and stays stopped.

When this command creates or replaces an agent container, it also requests the agent session without attaching. The agent can use the account, consume quota and run session triggers.

` + "`--agent-extra-args`" + ` replaces the entire list for the next managed launch.
A running session stays unchanged. For other list-shaped fields (port forwards) use the
dedicated commands (` + "`port forward`" + `) or ` + "`box edit`" + `.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := resolveSpaceFlag(cmd, &spaceName); err != nil {
				return err
			}
			if err := validateAgentboxName(args[0]); err != nil {
				return err
			}
			rules, err := parseSecretFlags(secrets)
			if err != nil {
				return err
			}
			mounts, err := parseMountFlags(mountSpecs)
			if err != nil {
				return err
			}
			var triggers *trigger.List
			if cmd.Flags().Changed("triggers") {
				list, err := trigger.Parse(triggerList)
				if err != nil {
					return asUserError(err)
				}
				triggers = &list
			}
			return runSet(cmd.Context(), cmd.OutOrStdout(), spaceName, args[0], setOptions{
				Triggers:          triggers,
				Image:             stringFlag(cmd, "image", image),
				CPUs:              stringFlag(cmd, "cpus", cpus),
				Memory:            stringFlag(cmd, "memory", memory),
				ReadOnly:          boolFlag(cmd, "read-only", readOnly),
				UnconfinedNetwork: boolFlag(cmd, "unconfined-network", unconfinedNetwork),
				Privileged:        boolFlag(cmd, "privileged", privileged),
				Model:             stringFlag(cmd, "model", model),
				Effort:            stringFlag(cmd, "effort", effort),
				AgentExtraArgs:    stringSliceFlag(cmd, "agent-extra-args", agentExtraArgs),
				Role:              stringFlag(cmd, "role", role),
				SessionDefault:    stringFlag(cmd, "agent-session-default", sessionDefault),
				SessionCommand:    stringSliceFlag(cmd, "session-command", sessionCommand),
				Features:          selectedFeatureFlag(cmd, featureNames, extraFeatures),
				FeatureOptions:    featureOptions,
				Capabilities:      capabilities,
				SecretInjection:   rules,
				Mounts:            mounts,
				MountSpecs:        mountSpecs,
			})
		},
	}
	cmd.Flags().StringVar(&spaceName, "space", defaultSpaceName, "Space hosting the box")
	cmd.Flags().StringVar(&image, "image", "", "Container image (triggers a recreate)")
	cmd.Flags().StringVar(&cpus, "cpus", "", "CPU limit (passed to nerdctl --cpus; triggers a recreate)")
	cmd.Flags().StringVar(&memory, "memory", "", "Memory limit (shared removes the box cap; e.g. 2g sets one; triggers a recreate)")
	cmd.Flags().BoolVar(&readOnly, "read-only", false, "Toggle the fs.workdir.write capability (true → /workdir read-only; triggers a recreate)")
	cmd.Flags().BoolVar(&unconfinedNetwork, "unconfined-network", false, "Toggle the network confinement layer (true → open internet access, no allow-list/L7 proxy; private networks stay restricted, via openshell --mode=process; false → re-confine). Other layers stay on. Triggers a recreate.")
	cmd.Flags().BoolVar(&privileged, "privileged", false, privilegedFlagHelp+" Switching to privileged clears the saved OpenShell helper choice. Apply the saved mode with box recreate.")
	cmd.Flags().StringVar(&triggerList, "triggers", "", "Replace the saved lifecycle trigger list as YAML or JSON; [] clears it")
	cmd.Flags().StringArrayVar(&sessionCommand, "session-command", nil, "Replace agentless session_command argv (repeat for each argument; --session-command= clears it). Applied on next session start; non-secret only.")
	cmd.Flags().StringVar(&model, "model", "", modelFlagHelp)
	cmd.Flags().StringVar(&effort, "effort", "", effortFlagHelp)
	cmd.Flags().StringSliceVar(&agentExtraArgs, "agent-extra-args", nil, "Replace the entire list of non-secret extra arguments for the next managed launch. Repeat the flag or separate arguments with commas. yoloctl passes them unchanged after all managed arguments. "+clearExtraArgsHelp)
	cmd.Flags().StringVar(&role, "role", "", "Role folder as a built-in name or absolute box path (--role= clears it). Custom instructions are copied when selected.")
	registerSessionFlags(cmd, &sessionDefault, false)
	cmd.Flags().StringArrayVar(&extraFeatures, "feature", nil, "Replace explicit features with these names or OCI references (repeatable)")
	cmd.Flags().StringArrayVar(&featureOptions, "feature-option", nil, "Set OCI Feature option FEATURE.OPTION=VALUE (repeatable; non-secret)")
	cmd.Flags().StringSliceVar(&featureNames, "features", nil, "Replace the box's explicit features (repeatable / comma-separated). Changing the effective feature set re-composes the runtime image and triggers a recreate.")
	cmd.Flags().StringArrayVar(&secrets, "secret", nil, "Add an account secret mapping KEY or KEY:ENV (repeatable; apply with box recreate)")
	cmd.Flags().StringArrayVar(&mountSpecs, "mount", nil, mountFlagHelp)
	cmd.Flags().StringSliceVar(&capabilities, "capability", nil, "Append a positive capability grant (repeatable; triggers a restart), e.g. network.github or fs.pty.allocate")
	return cmd
}

// setOptions wraps the optional set fields. nil pointers mean "the
// user didn't pass this flag"; non-nil means "apply this value".
// Capabilities is a slice (additive append) rather than a pointer —
// empty slice = no append.
type setOptions struct {
	Triggers          *trigger.List
	Image             *string
	CPUs              *string
	Memory            *string
	ReadOnly          *bool
	UnconfinedNetwork *bool
	Privileged        *bool
	Model             *string
	Effort            *string
	AgentExtraArgs    *[]string
	Role              *string
	SessionDefault    *string
	SessionCommand    *[]string
	Features          *[]string
	FeatureOptions    []string
	Capabilities      []string
	SecretInjection   []agentprofile.SecretInjection
	// Mounts are parsed --mount values; MountSpecs keeps their spelling for
	// refusals.
	Mounts     []agentbox.Mount
	MountSpecs []string
}

// empty reports whether no field flag was passed at all.
func (o setOptions) empty() bool {
	return o.Triggers == nil && o.Image == nil && o.CPUs == nil && o.Memory == nil && o.ReadOnly == nil &&
		o.UnconfinedNetwork == nil && o.Privileged == nil && o.AgentExtraArgs == nil && o.SessionDefault == nil && o.SessionCommand == nil && o.Features == nil &&
		o.Model == nil && o.Effort == nil && o.Role == nil &&
		len(o.Capabilities) == 0 && len(o.FeatureOptions) == 0 && len(o.SecretInjection) == 0 && len(o.Mounts) == 0
}

func selectedFeatureFlag(cmd *cobra.Command, plural, singular []string) *[]string {
	if !cmd.Flags().Changed("features") && !cmd.Flags().Changed("feature") {
		return nil
	}
	values := append(append([]string(nil), plural...), singular...)
	return &values
}

func stringFlag(cmd *cobra.Command, name, val string) *string {
	if !cmd.Flags().Changed(name) {
		return nil
	}
	return &val
}

func boolFlag(cmd *cobra.Command, name string, val bool) *bool {
	if !cmd.Flags().Changed(name) {
		return nil
	}
	return &val
}

func stringSliceFlag(cmd *cobra.Command, name string, val []string) *[]string {
	if !cmd.Flags().Changed(name) {
		return nil
	}
	return &val
}

func runSet(ctx context.Context, out io.Writer, spaceName, name string, opts setOptions) error {
	lock, err := lockSessionBoxFn(spaceName, name)
	if err != nil {
		return fmt.Errorf("acquire reconcile lock: %w", err)
	}
	defer lock.Release()

	client := container.New(spaceName)
	cfg, err := loadBoxCommandManifest(ctx, spaceName, name)
	if err != nil {
		return err
	}

	if opts.empty() {
		if teamBoxPreview(ctx) {
			return writeTeamBoxPreview(ctx, cfg, false)
		}
		cliInfo(logging.Box, "no fields specified; nothing to do (use `box set --help` to list available fields)")
		return nil
	}

	ctx = container.WithExpectedRuns(withPreviousBoxPermissions(ctx, cfg))
	raw, err := strictyaml.Marshal(cfg)
	if err != nil {
		return err
	}
	previous, err := agentbox.ParseManifest(raw)
	if err != nil {
		return err
	}
	mutated, err := applySetOptions(cfg, opts)
	if err != nil {
		return err
	}
	if err := agentbox.ValidateCodexRequirementsDeclaration(cfg); err != nil {
		return asUserError(err)
	}
	if opts.Role != nil {
		before := cfg.RoleText
		if err := agentbox.SelectRole(cfg); err != nil {
			return asUserError(err)
		}
		mutated = mutated || !agentbox.SameRoleText(before, cfg.RoleText)
	}
	if !mutated && opts.Role == nil {
		if teamBinding(ctx) != nil {
			return checkTeamBoxBinding(ctx, cfg, teamMembershipPlan{})
		}
		if teamBoxPreview(ctx) {
			return writeTeamBoxPreview(ctx, cfg, false)
		}
		cliInfo(logging.Box, "box %s: manifest already holds the requested values", name)
		return nil
	}
	plan, err := prepareTeamBoxChange(ctx, previous, cfg, opts.Role != nil)
	if err != nil {
		return err
	}
	if teamBoxPreview(ctx) {
		return writeTeamChangePreview(ctx, previous, cfg, plan)
	}
	if err := warmBoxChange(ctx, client, cfg, plan); err != nil {
		return err
	}
	return applyBoxChange(ctx, lock, out, client, cfg, plan, mutated, func() error {
		if err := cfg.Save(); err != nil {
			return fmt.Errorf("save config: %w", err)
		}
		warnBoxAuthority(cfg)
		return nil
	})
}

// A change plan is computed while the old declaration is still authoritative.
// A mode switch's enrollment preflight and replacement hook use this plan too.
type boxChangePlan struct {
	requested     agentbox.RequestedChange
	runtime       boxstate.RuntimeState
	blocked       error
	retainedTmpfs []agentbox.Mount
	roleSelected  bool
	modelChanged  bool
	membership    teamMembershipPlan
}

func (p boxChangePlan) allocating() bool {
	if p.blocked != nil {
		return false
	}
	if p.runtime == boxstate.RuntimeMissing {
		if p.requested.Mode != agentbox.ModeUnchanged {
			return false
		}
		if len(p.requested.Replacement) != 0 {
			return true
		}
		return !p.requested.Role && (p.requested.Restart || p.requested.Ports)
	}
	return len(p.requested.Replacement) != 0
}

var resolveBoxChangeState = func(ctx context.Context, cfg *agentbox.Config) (boxstate.Box, agentbox.ActualState, error) {
	resolver := newBoxStateResolver()
	// The change planner checks program damage at the point where it needs
	// a replacement remedy. The view must not make that check a second time.
	resolver.ProgramSetDamage = nil
	inspect := resolver.InspectActual
	launcher := resolver.Launcher
	var launcherErr error
	if launcher != nil {
		resolver.Launcher = func(ctx context.Context, space, name string) (agentbox.LauncherSupport, error) {
			var support agentbox.LauncherSupport
			support, launcherErr = launcher(ctx, space, name)
			return support, launcherErr
		}
	}
	var actual agentbox.ActualState
	resolver.InspectActual = func(ctx context.Context, c *agentbox.Config) (agentbox.ActualState, error) {
		var err error
		actual, err = inspect(ctx, c)
		return actual, err
	}
	live, err := resolver.ResolveOne(ctx, cfg.Space, cfg.Name, boxstate.FullDiff)
	if err == nil {
		runs := container.ExpectedRunsFrom(ctx)
		if runs.Has(cfg.Name) {
			if live.Runtime != boxstate.RuntimeRunning {
				err = runs.Check(cfg.Name, nil, "the requested change")
			}
			if err == nil {
				_, err = container.New(cfg.Space).CheckExpectedRun(ctx, cfg.Name, "the requested change")
			}
		} else if live.Runtime == boxstate.RuntimeRunning {
			err = fmt.Errorf("box %s stopped while its change was being planned; repeat this command", cfg.Name)
		}
	}
	if err == nil && launcherErr != nil && live.DiffPlan != nil && !live.DiffPlan.NeedsRecreate {
		err = launcherErr
	}
	return live, actual, err
}

func prepareBoxChange(ctx context.Context, previous, cfg *agentbox.Config, roleRequested bool) (boxChangePlan, error) {
	var p boxChangePlan
	p.retainedTmpfs = slices.Clone(previous.Mounts)
	p.roleSelected = roleRequested
	p.modelChanged = previous.Model != cfg.Model || previous.Effort != cfg.Effort
	if !roleRequested && onlyTriggerChanges(previous, cfg) {
		if err := validateTriggerActions(cfg, triggerRecipeCatalog, nil); err != nil {
			return p, asUserError(err)
		}
		p.requested.Triggers = true
		return p, nil
	}
	if err := requireResolvableManifest(ctx, cfg); err != nil {
		return p, err
	}
	if _, err := canonicalizeUserMountSources(cfg); err != nil {
		return p, err
	}
	if err := rejectAccountRootBinds(cfg); err != nil {
		return p, err
	}
	if previous.Account != cfg.Account {
		if err := requireAccountForLifecycle(cfg); err != nil {
			return p, err
		}
	}
	var installed agentbox.PromptRecord
	var recordErr error
	if roleRequested {
		installed, recordErr = readRoleChangeRecord(previous)
	}
	rc, err := agentbox.PlanChange(previous, cfg, installed)
	if err != nil {
		return p, asUserError(err)
	}
	rc.Role = rc.Role && roleRequested
	p.requested = rc
	if err := rc.TeamSwitchRecreateError(cfg); err != nil {
		return p, asUserError(err)
	}
	if !rc.RuntimeChange() {
		return p, nil
	}
	live, actual, err := resolveBoxChangeState(ctx, previous)
	if err != nil {
		var damage agentbox.ProgramSetDamage
		if !errors.As(err, &damage) {
			return p, err
		}
		p.blocked = err
	}
	p.runtime = live.Runtime
	switch live.Runtime {
	case boxstate.RuntimeRunning, boxstate.RuntimeStopped:
		if live.DriftError != "" {
			return p, errors.New(live.DriftError)
		}
		if live.DiffPlan == nil || !actual.Exists {
			return p, fmt.Errorf("runtime changed while inspecting box %s; retry against current state", cfg.Name)
		}
		p.requested.ObserveRuntime(actual, *live.DiffPlan)
		if live.DiffPlan.NeedsRecreate && p.blocked == nil {
			p.blocked = agentbox.RequestedRecreateError(cfg, live.DiffPlan.RecreateReason)
		}
		legacyPolicy := live.LegacyRuntime && rc.Restart && !rc.Role && len(rc.Replacement) == 0
		for _, reason := range live.Reasons {
			if p.blocked == nil && (reason.Code == boxstate.ReasonLauncherRecreate || reason.Code == boxstate.ReasonHelperRecreate) && !legacyPolicy {
				p.blocked = agentbox.RequestedRecreateError(cfg, reason.Message)
			}
		}
	case boxstate.RuntimeMissing:
		p.requested.ObserveRuntime(actual, agentbox.DiffPlan{NeedsCreate: true})
	default:
		return p, fmt.Errorf("runtime state for box %s is unavailable", cfg.Name)
	}
	if p.blocked == nil {
		p.blocked = rc.ExplicitRecreateError(cfg)
	}
	if rc.Role && len(rc.Replacement) == 0 && p.blocked == nil && p.runtime != boxstate.RuntimeMissing && recordErr == nil && installed.Version != "" {
		// Use the same installed-version evidence as prompt launch before
		// staging a role. A mismatched text digest remains repairable by the
		// explicit selection, but a different frozen installation cannot be.
		mode, version, ok := agentbox.ParsePromptLabel(actual.Labels[agentbox.LabelPromptText])
		if !ok || mode != installed.Mode || version != installed.Version {
			if err := agentbox.DamagedProgramSet(cfg.Space); err != nil {
				return p, err
			}
			return p, &agentbox.PromptTextDamage{Box: cfg.Name, Space: cfg.Space}
		}
	}
	if recordErr != nil && p.blocked == nil && p.runtime != boxstate.RuntimeMissing {
		return p, roleChangeError(cfg, recordErr)
	}
	if p.allocating() {
		p.blocked = agentbox.DamagedProgramSet(cfg.Space)
	}
	return p, nil
}

func warmBoxChange(ctx context.Context, client *container.Client, cfg *agentbox.Config, p boxChangePlan) error {
	if p.allocating() || (p.blocked == nil && p.runtime != boxstate.RuntimeMissing && !p.requested.Role && p.requested.RuntimeChange()) {
		if p.membership.Revoke != "" {
			ctx = context.WithValue(ctx, teamRevocationPreviewKey{}, p.membership.Revoke)
		}
		return warmBoxBeforeEffects(defaultCreationContext(ctx, cfg), client, cfg, true)
	}
	if state, ok := ctx.Value(warmKey{}).(*imageWarmState); ok {
		state.desired = cfg
	}
	return nil
}

func applyBoxChange(ctx context.Context, lock *agentsession.BoxLock, out io.Writer, client *container.Client, cfg *agentbox.Config, p boxChangePlan, mutated bool, save func() error) error {
	ctx, effects := withTeamBoxOutcome(ctx, cfg.Name, spaceenv.Native() && p.requested.Mode != agentbox.ModeUnchanged)
	defer effects.publish()
	if p.membership.FolderMoves != (managedchat.ParticipantFolderMoves{}) {
		ctx = agentbox.WithChatFolderPreservation(ctx, spaceenv.Current().DiskID, cfg.Name, p.membership.FolderMoves)
	}
	enrollmentAttempted := false
	var enrollmentFailure error
	rc := p.requested
	if !mutated && !rc.Role {
		cliInfo(logging.Box, "box %s: manifest already holds the requested values", cfg.Name)
		return nil
	}
	if gate, ok := ctx.Value(warmGateKey{}).(func() error); ok {
		if err := gate(); err != nil {
			return err
		}
	}
	var staged rolePublication
	if rc.Role && len(rc.Replacement) == 0 && p.blocked == nil && p.runtime != boxstate.RuntimeMissing {
		var err error
		staged, err = stageRoleChange(cfg)
		if err != nil {
			return roleChangeError(cfg, err)
		}
		defer staged.Discard()
		if p.runtime == boxstate.RuntimeRunning {
			cliNotice(logging.Box, "box %s: changing the role restarts the box now. Its session, running commands and port forwards are interrupted%s.", cfg.Name, tmpfsLoss(cfg.Mounts))
		}
	}
	if p.allocating() && p.runtime != boxstate.RuntimeMissing {
		cliNotice(logging.Box, "box %s: replacing the container removes files stored only in the container%s.", cfg.Name, tmpfsLoss(p.retainedTmpfs))
	}
	if mutated {
		if p.membership.membershipChanged() {
			if err := checkMembershipChangeRun(ctx, client, cfg, p); err != nil {
				return err
			}
		}
		if p.membership.Revoke != "" {
			if err := p.membership.revokeBeforeSave(ctx, cfg); err != nil {
				return err
			}
		}
		if p.membership.Enroll && cfg.ID == "" {
			cfg.ID = agentbox.NewIdentity()
		}
		err := save()
		effects.declaration(err)
		if p.modelChanged && (err == nil || effects != nil && effects.Declaration == teamDone) {
			cliNotice(logging.Box, "%s", savedModelNotice(cfg))
		}
		if err != nil {
			if effects != nil && effects.Declaration == teamDone {
				// The YAML was committed, but releasing the old Codex projection failed.
				// Enrollment still needs an explicit action for a new member.
				if p.membership.Enroll {
					var damage agentbox.ProgramSetDamage
					if p.runtime == boxstate.RuntimeMissing && !errors.As(err, &damage) {
						err = fmt.Errorf("%w; before applying that remedy, run yoloctl chat enroll %s --space %s", err, cfg.Name, cfg.Space)
					} else {
						err = fmt.Errorf("%w; after recovering the projection and compatible runtime, run yoloctl chat enroll %s --space %s", err, cfg.Name, cfg.Space)
					}
				}
				return warnRetainedTeamPermissions(ctx, cfg, err, p.runtime == boxstate.RuntimeRunning)
			}
			if p.membership.Revoke != "" {
				if teamEffectStatus(err) == teamUnknown {
					return &controller.EffectsUncertain{Cause: fmt.Errorf("box %s was revoked, but its declaration save is unconfirmed: %w. Inspect yoloctl box show %s --space %s and yoloctl chat status --space %s --json", cfg.Name, err, cfg.Name, cfg.Space, cfg.Space)}
				}
				return fmt.Errorf("team box %s was revoked, but saving the solo declaration failed: %w. Correct the error and repeat this command", cfg.Name, err)
			}
			if effects != nil && effects.Declaration == teamUnknown {
				return &controller.EffectsUncertain{Cause: fmt.Errorf("box %s declaration save is unconfirmed: %w; %s", cfg.Name, err, teamInspection(cfg))}
			}
			return err
		}
		if p.membership.Enroll || p.membership.RevokedOnly {
			enroll := func(ctx context.Context, saved *agentbox.Config) error {
				enrollmentAttempted = true
				outcome, err := p.membership.enrollSaved(ctx, saved, out)
				if p.membership.Enroll {
					effects.enrollment(outcome, err)
				}
				if err != nil {
					enrollmentFailure = teamEnrollmentFailure(saved, outcome, err, p.runtime != boxstate.RuntimeMissing)
					return enrollmentFailure
				}
				if outcome.Target.MemberID != "" {
					cliNotice(logging.Chat, "enrolled %s as member %s and invited it to #space", saved.Name, outcome.Target.MemberID)
				}
				return nil
			}
			if p.runtime == boxstate.RuntimeMissing || !p.membership.Enroll {
				if err := enroll(ctx, cfg); err != nil {
					return err
				}
			} else {
				ctx = withReplacementHook(ctx, enroll)
			}
		}
		if agentbox.Mode(cfg) == agentbox.ModeTeam {
			noticeEphemeralWorkdir(cfg)
		}
	}
	if p.blocked != nil {
		if rc.Role {
			var damage agentbox.ProgramSetDamage
			if errors.As(p.blocked, &damage) {
				return savedDeclarationError(ctx, cfg, p.blocked)
			}
			cliInfo(logging.Box, "role %s is saved; it is installed when the box is recreated: yoloctl box recreate %s --space %s", agentbox.RoleArgument(cfg.Role), cfg.Name, cfg.Space)
		}
		return savedDeclarationError(ctx, cfg, p.blocked)
	}
	if staged != nil {
		return installChangedRole(ctx, lock, out, cfg, p.runtime, staged)
	}
	if !rc.RuntimeChange() {
		if rc.NextSession {
			cliInfo(logging.Box, "box %s: saved settings for the next managed session", cfg.Name)
		}
		if p.roleSelected {
			cliInfo(logging.Box, "role %s is saved", agentbox.RoleArgument(cfg.Role))
		}
		return nil
	}
	if p.runtime == boxstate.RuntimeMissing && (!p.allocating() || rc.Mode != agentbox.ModeUnchanged) {
		if rc.Role {
			cliInfo(logging.Box, "role %s is saved; it is installed at first creation", agentbox.RoleArgument(cfg.Role))
		}
		return nil
	}
	err := setReconcile(agentbox.WithRequestedChange(ctx, rc), lock, out, client, cfg, cfg.Name)
	if enrollmentFailure != nil {
		return enrollmentFailure
	}
	if p.allocating() && effects != nil && effects.Container == teamSkipped {
		effects.container(err)
	}
	if err != nil {
		if p.allocating() && effects != nil {
			// A completed enrollment hook proves the old container is gone.
			// A successful allocation likewise rules out the previous run.
			previousMayRun := p.runtime == boxstate.RuntimeRunning && (!p.membership.Enroll || !enrollmentAttempted) && effects.Container != teamDone
			return teamAllocationFailure(ctx, cfg, err, p.membership.Enroll && !enrollmentAttempted, previousMayRun)
		}
		return err
	}
	if rc.Role {
		cliInfo(logging.Box, "role %s is saved and installed; box %s started", agentbox.RoleArgument(cfg.Role), cfg.Name)
	}
	return nil
}

func tmpfsLoss(mounts []agentbox.Mount) string {
	var targets []string
	for _, m := range mounts {
		if m.IsTmpfs() {
			targets = append(targets, m.Target)
		}
	}
	if len(targets) == 0 {
		return ""
	}
	return "; its tmpfs mounts (" + strings.Join(targets, ", ") + ") are emptied"
}

type rolePublication interface {
	Publish() error
	Discard()
}

var readRoleChangeRecord = agentbox.ReadPromptRecord
var stageRoleChange = func(cfg *agentbox.Config) (rolePublication, error) { return agentbox.StagePromptRole(cfg) }
var restartForRoleChange = restartManaged

// A prompt that needs recreation keeps the VM program-set remedy if the
// installer has found a damaged copy of those programs.
func roleChangeError(cfg *agentbox.Config, err error) error {
	var promptDamage *agentbox.PromptTextDamage
	if errors.As(err, &promptDamage) {
		if damage := agentbox.DamagedProgramSet(cfg.Space); damage != nil {
			return damage
		}
	}
	return err
}

func installChangedRole(ctx context.Context, lock *agentsession.BoxLock, out io.Writer, cfg *agentbox.Config, state boxstate.RuntimeState, staged rolePublication) error {
	role := agentbox.RoleArgument(cfg.Role)
	retry := fmt.Sprintf("role %s is saved but not installed; install it with: yoloctl box set %s --role %s --space %s", role, cfg.Name, role, cfg.Space)
	if state == boxstate.RuntimeStopped {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("%w; %s", err, retry)
		}
		if err := staged.Publish(); err != nil {
			return fmt.Errorf("%w; %s", err, retry)
		}
		cliInfo(logging.Box, "role %s is saved and installed; box %s is stopped", role, cfg.Name)
		return nil
	}
	lock.Release()
	cmd := &cobra.Command{}
	cmd.SetContext(ctx)
	cmd.SetOut(out)
	cmd.SetErr(out)
	outcome, err := restartForRoleChange(cmd, cfg.Space, cfg.Name, restartOptions{noAttach: true, noAutoupdate: true, between: func(context.Context) error { return staged.Publish() }})
	if err != nil {
		err = roleChangeError(cfg, err)
		var damage agentbox.ProgramSetDamage
		if errors.As(err, &damage) {
			if outcome.published {
				return fmt.Errorf("role %s is saved and installed: %w", role, err)
			}
			return fmt.Errorf("role %s is saved but not installed: %w", role, err)
		}
		switch {
		case !outcome.published:
			return fmt.Errorf("%w; %s", err, retry)
		case !outcome.started:
			return fmt.Errorf("role %s is saved and installed: %w; start it with: yoloctl box start %s --space %s", role, err, cfg.Name, cfg.Space)
		default:
			return fmt.Errorf("role %s is saved and installed; box %s started: %w", role, cfg.Name, err)
		}
	}
	cliInfo(logging.Box, "role %s is saved and installed; box %s started", role, cfg.Name)
	return nil
}

// applySetOptions resolves the desired settings without saving or applying.
// Warm preparation and locked apply use this same flag semantics.
func applySetOptions(cfg *agentbox.Config, opts setOptions) (bool, error) {
	// mutated tracks whether the manifest really changes: every field is
	// compared, so a flag repeating the stored value is not a rewrite.
	model, effort := cfg.Model, cfg.Effort
	if opts.Model != nil {
		model = *opts.Model
	}
	if opts.Effort != nil {
		effort = *opts.Effort
	}
	if err := agentbox.ValidateModelRequest(cfg.Agent, model, effort); err != nil {
		return false, asUserError(err)
	}
	if opts.Role != nil {
		if err := boxrole.Validate(*opts.Role); err != nil {
			return false, asUserError(err)
		}
	}
	if err := agentbox.ValidateBindTarget(opts.Mounts, cfg.Mounts, managedStateDest(cfg)); err != nil {
		return false, asUserError(err)
	}
	mutated := cfg.AddSecretInjection(opts.SecretInjection)
	if changed, err := setMounts(cfg, opts.Mounts, opts.MountSpecs); err != nil {
		return false, err
	} else if changed {
		mutated = true
	}
	if opts.Triggers != nil && !equalTriggers(cfg.Triggers, *opts.Triggers) {
		cfg.Triggers = *opts.Triggers
		mutated = true
	}
	if model != cfg.Model || effort != cfg.Effort {
		cfg.Model, cfg.Effort = model, effort
		mutated = true
	}
	if opts.Role != nil && cfg.Role != *opts.Role {
		cfg.Role, cfg.RoleText = *opts.Role, nil
		mutated = true
	}
	if opts.Image != nil {
		if image := imagename.Current(*opts.Image); cfg.Image != image {
			cfg.Image = image
			mutated = true
		}
	}
	if opts.CPUs != nil && cfg.Resources.CPUs != *opts.CPUs {
		cfg.Resources.CPUs = *opts.CPUs
		mutated = true
	}
	if opts.Memory != nil && cfg.Resources.Memory != *opts.Memory {
		cfg.Resources.Memory = *opts.Memory
		mutated = true
	}
	if opts.ReadOnly != nil {
		// --read-only toggles the fs.workdir.write capability: true removes
		// it (/workdir read-only), false adds it (read-write).
		wd := capabilities.WorkdirWriteCapability
		had := slices.Contains(cfg.Capabilities, wd)
		if *opts.ReadOnly && had {
			cfg.Capabilities = slices.DeleteFunc(cfg.Capabilities, func(c string) bool { return c == wd })
			mutated = true
		} else if !*opts.ReadOnly && !had {
			cfg.Capabilities = append(cfg.Capabilities, wd)
			mutated = true
		}
	}
	if opts.UnconfinedNetwork != nil && cfg.UnconfinedNetwork != *opts.UnconfinedNetwork {
		// Toggle the network confinement layer (openshell --mode). The change
		// flips the yoloctl.network_unconfined label, which the reconcile diff
		// treats as create-only → recreate.
		cfg.UnconfinedNetwork = *opts.UnconfinedNetwork
		mutated = true
	}
	if opts.Privileged != nil && cfg.Privileged != *opts.Privileged {
		// A privileged box has no OpenShell helper. Changing back uses the
		// ordinary default. Applying either mode change requires recreation.
		cfg.Privileged, cfg.OpenShellHelper = *opts.Privileged, nil
		mutated = true
	}
	if opts.AgentExtraArgs != nil && !slices.Equal(cfg.AgentExtraArgs, *opts.AgentExtraArgs) {
		cfg.AgentExtraArgs = append([]string(nil), (*opts.AgentExtraArgs)...)
		mutated = true
	}
	if opts.SessionDefault != nil && cfg.SessionDefault() != *opts.SessionDefault {
		cfg.AgentSession = nil
		if *opts.SessionDefault != "" {
			cfg.AgentSession = &agentbox.AgentSession{Default: *opts.SessionDefault}
		}
		mutated = true
	}
	if opts.SessionCommand != nil {
		command := *opts.SessionCommand
		if slices.Equal(command, []string{""}) {
			command = nil
		}
		if !slices.Equal(cfg.SessionCommand, command) {
			cfg.SessionCommand = slices.Clone(command)
			mutated = true
		}
	}
	if opts.Features != nil && !slices.Equal(cfg.Features, *opts.Features) {
		// Replace the box's explicit features. The reconcile recomputes the
		// effective set → composes a new runtime image → recreates.
		cfg.Features = append([]string(nil), (*opts.Features)...)
		mutated = true
	}
	if opts.Features != nil || len(opts.FeatureOptions) > 0 {
		options, err := ocifeature.ApplyOptions(cfg.Features, cfg.FeatureOptions, opts.FeatureOptions)
		if err != nil {
			return false, err
		}
		if !maps.EqualFunc(cfg.FeatureOptions, options, func(a, b map[string]string) bool { return maps.Equal(a, b) }) {
			cfg.FeatureOptions = options
			mutated = true
		}
	}
	for _, capName := range opts.Capabilities {
		// Dedupe against existing capabilities — additive append, like the
		// old --allow behavior. Remove via `box edit`.
		if slices.Contains(cfg.Capabilities, capName) {
			continue
		}
		cfg.Capabilities = append(cfg.Capabilities, capName)
		mutated = true
	}
	if err := validateSessionSettings(cfg, true, true); err != nil {
		return false, err
	}
	return mutated, nil
}

// setMounts keys mounts by target, like template variants: a new target is
// appended and an existing tmpfs takes the new size in place. The same mount
// again, or the same tmpfs size spelled differently, changes nothing. Other
// mounts, including the managed account-state slot, are kept. Changing a
// bind, switching the kind at a target or removing a mount is box edit's.
func setMounts(cfg *agentbox.Config, mounts []agentbox.Mount, specs []string) (bool, error) {
	spec := func(i int) string {
		if i < len(specs) {
			return specs[i]
		}
		return mounts[i].Target
	}
	for i, m := range mounts {
		for j := range i {
			if mounts[j].Target == m.Target && !agentbox.SameMount(mounts[j], m) {
				return false, asUserError(fmt.Errorf("--mount %q: %s is also given as %q in this request; pass one mount per target", spec(i), m.Target, spec(j)))
			}
		}
	}
	mutated := false
	for i, m := range mounts {
		at := slices.IndexFunc(cfg.Mounts, func(existing agentbox.Mount) bool { return existing.Target == m.Target })
		switch {
		case at < 0:
			cfg.Mounts = append(cfg.Mounts, m)
			mutated = true
		case agentbox.SameMount(cfg.Mounts[at], m):
		case cfg.Mounts[at].IsTmpfs() && m.IsTmpfs():
			cfg.Mounts[at].Size = m.Size
			mutated = true
		default:
			return false, asUserError(fmt.Errorf("--mount %q: the box already declares a different mount at %s; use yoloctl box edit %s --space %s to change or remove it", spec(i), m.Target, cfg.Name, cfg.Space))
		}
	}
	return mutated, nil
}

// setReconcile is `box set`'s reconcile tail; a variable so tests can drive
// runSet without a live VM.
var setReconcile = reconcileAndPrint

// managedReconcileRuntime builds a managed reconcile's inspector and
// session-aware applier, and preflightManagedReconcile is its VM-side
// preflight; tests substitute the VM.
var (
	managedReconcileRuntime = func(c *container.Client, notice io.Writer) (agentbox.StateInspector, agentbox.Applier) {
		return agentbox.LiveInspector{Client: c}, newManagedLiveApplier(c, notice)
	}
	preflightManagedReconcile = func(ctx context.Context, c *container.Client, cfg *agentbox.Config) (func(bool) error, error) {
		base := agentbox.LiveApplier{Client: c, VerifyStorage: controller.VerifyRuntimeStorage}
		return prepareReconcileRuntime(ctx, c, cfg, base.CheckNativeStorage)
	}
)

// reconcileAndPrint runs Reconcile against the live VM via
// LiveInspector + LiveApplier and prints the result. Pulled out so
// edit / set / future set-shape commands share the same finalize
// step, including the agent session after a created or replaced
// container. The caller holds the space guard and the box lock; the
// session step releases the box lock.
func reconcileAndPrint(ctx context.Context, lock *agentsession.BoxLock, out io.Writer, client *container.Client, cfg *agentbox.Config, name string) error {
	agentSession := newAgentAllocation(ctx, cfg)
	result, err := reconcileManagedWithAllocation(ctx, lock, client, cfg, out, agentSession.prepare)
	if err != nil {
		if teamOutcome(ctx) != nil {
			return err
		}
		return savedDeclarationError(ctx, cfg, err)
	}
	if err := printReconcileResult(name, result); err != nil {
		return err
	}
	// A session failure leaves the applied container and saved declaration.
	return agentSession.finish(lock, result, out)
}

// reconcileManaged preflights and reconciles a managed box whose box lock
// the caller holds, inside its native space lock. A container this call
// created or recreated is the same proof explicit box recreate records: the
// managed applier stopped the old holder and the old container is gone, so a
// known launched conversation closes and the next start resumes it. A failed
// or absent replacement proves nothing; the next start judges the record.
func reconcileManaged(ctx context.Context, lock *agentsession.BoxLock, client *container.Client, cfg *agentbox.Config, notice io.Writer) (agentbox.ReconcileResult, error) {
	return reconcileManagedWithAllocation(ctx, lock, client, cfg, notice, nil)
}

func reconcileManagedWithAllocation(ctx context.Context, lock *agentsession.BoxLock, client *container.Client, cfg *agentbox.Config, notice io.Writer, prepareAllocation func() error) (agentbox.ReconcileResult, error) {
	if _, requested := agentbox.RequestedChangeFrom(ctx); requested {
		if _, err := client.CheckExpectedRun(ctx, cfg.Name, "the requested change"); err != nil {
			return agentbox.ReconcileResult{}, err
		}
	}
	prepare, err := preflightManagedReconcile(ctx, client, cfg)
	if err != nil {
		return agentbox.ReconcileResult{}, err
	}
	inspector, applier := managedReconcileRuntime(client, notice)
	applier = withSessionSettlement(ctx, applier, client, cfg, lock)
	result, err := agentbox.ReconcileWithPreflight(ctx, cfg, inspector, applier, func(allocating bool) error {
		if prepare != nil {
			if err := prepare(allocating); err != nil {
				return err
			}
		}
		if allocating && prepareAllocation != nil {
			return prepareAllocation()
		}
		return nil
	})
	if err != nil {
		return result, err
	}
	return result, settleManagedReconcile(ctx, client, cfg, lock, result, notice)
}

// Mark the completed runtime effect before recording the end of the
// previous run. A chat command connects after membership publication.
func settleManagedReconcile(ctx context.Context, client *container.Client, cfg *agentbox.Config, lock *agentsession.BoxLock, result agentbox.ReconcileResult, notice io.Writer) error {
	started := result.ContainerCreated || result.ContainerRecreated || result.ContainerRestarted
	if started {
		teamOutcome(ctx).container(nil)
		if err := settlePreviousLaunch(ctx, client, cfg, lock, "the previous box run ended during reconcile"); err != nil {
			return fmt.Errorf("container of box %s changed, but recording that for its conversation failed: %w", cfg.Name, err)
		}
	}
	if started && !agentbox.StoppedCreation(ctx) && !agentbox.ChatRecreateAllowed(ctx) {
		connectStartedChatParticipantFn(ctx, cfg, notice)
	}
	return nil
}

// mutateAndReconcile is the standard YAML-driven mutation flow used
// by every CLI command that conceptually means "change one field in
// the agentbox YAML, then apply": port forward / unforward today.
//
// Sequence: box lock → loadManagedAgentbox → caller's mutate
// callback → requireResolvableManifest → Save (which Validates) →
// preflight → Reconcile → report → the agent session after a created or
// replaced agent container (startup diagnostics go to errw). report renders
// the caller's result before that session step; the ReconcileResult is
// also returned. A port change cannot introduce a
// capability or feature name, but the manifest it edits may already
// fail to resolve; the guard keeps every manifest write under one rule.
// Caller is responsible for translating known agentbox errors (e.g.
// port.ErrPortInUse propagated from LiveApplier) into user errors.
func mutateAndReconcile(
	ctx context.Context,
	errw io.Writer,
	spaceName, name string,
	mutate func(*agentbox.Config) error,
	report func(agentbox.ReconcileResult),
) (agentbox.ReconcileResult, error) {
	lock, err := lockSessionBoxFn(spaceName, name)
	if err != nil {
		return agentbox.ReconcileResult{}, fmt.Errorf("acquire reconcile lock: %w", err)
	}
	defer lock.Release()

	client := container.New(spaceName)
	cfg, err := loadManagedAgentbox(spaceName, name)
	if err != nil {
		return agentbox.ReconcileResult{}, err
	}
	ctx = withPreviousBoxPermissions(ctx, cfg)
	if err := mutate(cfg); err != nil {
		return agentbox.ReconcileResult{}, err
	}
	if err := requireResolvableManifest(ctx, cfg); err != nil {
		return agentbox.ReconcileResult{}, err
	}
	if _, err := canonicalizeUserMountSources(cfg); err != nil {
		return agentbox.ReconcileResult{}, err
	}
	if err := rejectAccountRootBinds(cfg); err != nil {
		return agentbox.ReconcileResult{}, err
	}
	if err := warmBoxBeforeEffects(defaultCreationContext(ctx, cfg), client, cfg, true); err != nil {
		return agentbox.ReconcileResult{}, err
	}
	noticeIgnoredWorkdirSource(ctx, cfg)
	if err := cfg.Save(); err != nil {
		return agentbox.ReconcileResult{}, fmt.Errorf("save config: %w", err)
	}
	agentSession := newAgentAllocation(ctx, cfg)
	result, err := reconcileManagedWithAllocation(ctx, lock, client, cfg, errw, agentSession.prepare)
	if err != nil {
		return result, savedDeclarationError(ctx, cfg, err)
	}
	if report != nil {
		report(result)
	}
	return result, agentSession.finish(lock, result, errw)
}

// allocatedContainer reports a reconcile that created or replaced the
// container, which also requests an agent box's session.
func allocatedContainer(r agentbox.ReconcileResult) bool {
	return r.ContainerCreated || r.ContainerRecreated
}

// printReconcileResult writes the apply summary in the same shape
// as the dry-run plan, but with verbs that reflect what actually
// happened.
func printReconcileResult(name string, r agentbox.ReconcileResult) error {
	switch {
	case r.ContainerCreated:
		cliInfo(logging.Box, "box %s: container created", name)
	case r.ContainerRecreated:
		cliInfo(logging.Box, "box %s: container recreated", name)
	case r.ContainerRestarted:
		cliInfo(logging.Box, "box %s: container restarted (policy reloaded)", name)
	default:
		if !r.HasChanges() {
			cliInfo(logging.Box, "box %s: already in sync", name)
			return nil
		}
	}
	for _, pf := range r.PortForwardsRemoved {
		cliInfo(logging.Box, "  - port forward %d:%d removed", pf.Published, pf.Target)
	}
	for _, pf := range r.PortForwardsAdded {
		cliInfo(logging.Box, "  + port forward %d:%d added", pf.Published, pf.Target)
	}
	return nil
}
