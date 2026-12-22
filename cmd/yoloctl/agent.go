package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os/exec"
	"sort"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/logging"
	"github.com/leogr/yoloctl/internal/termio"
	vmhost "github.com/leogr/yoloctl/internal/vm"
	"github.com/spf13/cobra"
)

// newAgentCmd is the parent for agent-tooling subcommands:
// `versions` (query distribution metadata) and `update` (in-place
// refresh inside running boxes of a given agent).
func newAgentCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "agent",
		Short: "Manage agents (catalog) and agent CLI tooling (Antigravity, Claude Code, Codex, OpenCode, Pi)",
	}
	// Catalog verbs (ls/show/copy/edit/destroy) over the
	// built-in + custom agent registry, alongside the existing tooling verbs.
	cmd.AddCommand(agentCatalogCommands()...)
	cmd.AddCommand(newAgentVersionsCmd(), newAgentStatusCmd(), newAgentUpdateCmd())
	return cmd
}

// newAgentUpdateCmd is `yoloctl agent update AGENT` — runs
// the configured distribution installer in a box with the matching
// `yoloctl.agent` label. Bulk updates skip boxes confirmed stopped.
//
// PROFILE is ALWAYS an agent profile name (claude, codex, ...), never
// an agentbox name. To restrict the update to a single agentbox, pass
// --agentbox AGENTBOX — that agentbox must still carry the PROFILE label.
// Self-consistent: the positional argument has one meaning regardless
// of how many matching agentboxes exist.
//
// Pre-flight defensive check: before each per-agentbox update, yoloctl
// verifies the agent process (profile.Command) is actually running
// inside the container. If it isn't, the user is prompted — they may
// have stopped the agent or be running something else in there.
// --force skips the check entirely; non-interactive shells without
// --force return an error rather than silently proceed.
//
// The update runs via `nerdctl exec` (npm as the agent maintenance user,
// native releases as sandbox), which lands in
// the outer container netns where eth0 has direct internet — bypasses
// openshell-sandbox's L7 proxy + the inner-netns iptables fence.
// Intentional for tool maintenance: the in-sandbox policy still
// applies to whatever the agent runs *after* the update, but the
// maintenance op itself is not subject to the egress allow-list.
// Agent workloads must still use the OpenShell launch path.
func newAgentUpdateCmd() *cobra.Command {
	var (
		spaceName    string
		agentboxName string
		force        bool
	)
	cmd := &cobra.Command{
		Use:   "update AGENT",
		Short: "Refresh a configured agent CLI inside matching boxes",
		Long: `Installs the latest configured npm package or verified native release inside each selected
box. An npm agent is installed in /opt/yoloctl/npm as the yoloctl-maint user,
which only yoloctl uses; the box user can run it but not change it. Your own
npm packages stay in /home/sandbox/.npm-global. A native release is installed
as the sandbox user. Use a running box for an in-place update. A bulk update
reports and skips boxes confirmed stopped. It still tries matching boxes with
an unknown status. The first update error ends the run. Use --agentbox BOX
to select one box explicitly.
Maintenance uses a fixed system PATH. For npm packages, install npm and Node.js
in system directories in custom base images.

  yoloctl agent update claude
  yoloctl agent update claude --agentbox tester
  yoloctl agent update codex --space prod-untrusted

Use an agent name such as agy, claude, codex, opencode or pi for AGENT.
The box must carry the matching yoloctl.agent label.

Pre-flight check: yoloctl verifies the agent process is actually
running inside each target box before updating. If it isn't, you
are prompted to confirm; --force skips the prompt. Useful when you've
killed the agent and are running something else in the box.

Run ` + "`yoloctl agent versions`" + ` first to see what's available, then
` + "`box exec BOX -- claude --version`" + ` after to confirm the new
version is in place. To refresh OS/runtime layers, run
` + "`yoloctl image refresh`" + `, then ` + "`yoloctl box reconcile BOX --rebuild`" + `
for each affected box; existing composed images keep the old base.

The update downloads from the configured distribution via the outer container netns
(which has direct internet), so it works regardless of the agent's
openshell-sandbox policy.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			profileName := args[0]
			profile, lookupErr := lookupAgentProfile(profileName)
			if lookupErr != nil {
				if IsUserError(lookupErr) {
					// Override the generic "unknown profile" wording with
					// agent-update-specific guidance (positional is always a
					// profile, not an agentbox).
					return asUserError(fmt.Errorf(
						"unknown agent %q; available: %v "+
							"(AGENT must be an agent name, not a box name — "+
							"use --agentbox BOX to restrict to a single box)",
						profileName, agentProfileNames()))
				}
				return lookupErr
			}
			if profile.Distribution() == "" {
				return asUserError(fmt.Errorf(
					"agent %q has no managed distribution configured",
					profileName))
			}
			pkg := profile.Distribution()
			if err := resolveSpaceFlag(cmd, &spaceName); err != nil {
				return err
			}
			if agentboxName != "" {
				if err := validateAgentboxName(agentboxName); err != nil {
					return err
				}
			}

			c := container.New(spaceName)
			targets, skipped, err := selectAgentUpdateTargets(cmd.Context(), c, profileName, agentboxName, spaceName)
			if err != nil {
				return err
			}

			for _, ctr := range skipped {
				cliInfo(logging.Box, "skipping %s (not running, %s)", ctr.Name, ctr.Status)
			}
			if len(targets) == 0 {
				cliInfo(logging.Box, "no running boxes with yoloctl.agent=%s in space %s", profileName, spaceName)
				return cmd.Context().Err()
			}

			cliInfo(logging.Box, "updating %s in %d box(es) (latest release)", pkg, len(targets))
			for i, name := range targets {
				cliInfo(logging.Box, "[%d/%d] %s", i+1, len(targets), name)
				id, err := c.ResolveContainerID(cmd.Context(), name)
				if err != nil {
					return err
				}
				if !force {
					proceed, err := preflightAgentRunning(cmd, spaceName, name, id, profile.Command)
					if err != nil {
						return err
					}
					if !proceed {
						cliInfo(logging.Box, "  skipped (agent not running, no confirmation)")
						continue
					}
				}
				cliInfo(logging.Box, "  updating %s...", pkg)
				if err := installAgentLatest(cmd.Context(), c, id, name, profile); err != nil {
					return fmt.Errorf("update %s in %s: %w", pkg, name, err)
				}
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&spaceName, "space", defaultSpaceName, "Space hosting the boxes")
	cmd.Flags().StringVar(&agentboxName, "agentbox", "", "Update only BOX, which must carry the matching agent label")
	cmd.Flags().BoolVar(&force, "force", false, "Skip the pre-flight check that verifies the agent process is running in each target")
	return cmd
}

// selectAgentUpdateTargets resolves the list of agentbox names the
// update will iterate over. Bulk mode (agentboxName == "") returns
// targets and confirmed stopped boxes with the matching agent label,
// each sorted by name. Single mode (agentboxName != "")
// returns just that one, but only after verifying the agentbox exists
// AND has the matching agent label — otherwise the user gets a clear
// error explaining the mismatch rather than a silent no-op.
func selectAgentUpdateTargets(ctx context.Context, c *container.Client, profileName, agentboxName, spaceName string) ([]string, []container.Container, error) {
	containers, err := c.List(ctx, agentbox.LabelAgentbox)
	if err != nil {
		return nil, nil, fmt.Errorf("list boxes: %w", err)
	}
	if agentboxName != "" {
		var found *container.Container
		for i, ctr := range containers {
			if ctr.Name == agentboxName {
				found = &containers[i]
				break
			}
		}
		if found == nil {
			return nil, nil, asUserError(fmt.Errorf(
				"box %q not found in space %s", agentboxName, spaceName))
		}
		actualAgent := parseLabels(found.Labels)[agentbox.LabelAgent]
		if actualAgent != profileName {
			if actualAgent == "" {
				if _, err := agentbox.Load(spaceName, agentboxName); missingBoxLeaf(spaceName, agentboxName, err) {
					return nil, nil, orphanedBox(spaceName, agentboxName)
				}
				return nil, nil, asUserError(fmt.Errorf("box %q was created before yoloctl noted a box's agent. Recreate it, then repeat this command: yoloctl box recreate %s --space %s. Files stored only in its container are lost.", agentboxName, agentboxName, spaceName)) //nolint:staticcheck // approved sentence
			}
			return nil, nil, asUserError(fmt.Errorf(
				"box %q has yoloctl.agent=%s, not %s — refusing to update with the %s package",
				agentboxName, actualAgent, profileName, profileName))
		}
		if inventoryConfirmsStopped(found.Status) {
			return nil, nil, asUserError(fmt.Errorf("box %q is stopped in space %q; start it with: yoloctl box start %s --space %s", agentboxName, spaceName, agentboxName, spaceName))
		}
		return []string{agentboxName}, nil, nil
	}
	var targets []string
	var skipped []container.Container
	for _, ctr := range containers {
		if parseLabels(ctr.Labels)[agentbox.LabelAgent] != profileName {
			continue
		}
		if inventoryConfirmsStopped(ctr.Status) {
			skipped = append(skipped, ctr)
			continue
		}
		targets = append(targets, ctr.Name)
	}
	if len(targets) == 0 && len(skipped) == 0 {
		return nil, nil, asUserError(fmt.Errorf(
			"no boxes with yoloctl.agent=%s in space %s "+
				"(create one with `yoloctl box create <name> --space %s --agent %s`)",
			profileName, spaceName, spaceName, profileName))
	}
	sort.Strings(targets)
	sort.Slice(skipped, func(i, j int) bool { return skipped[i].Name < skipped[j].Name })
	return targets, skipped, nil
}

// preflightAgentRunning is the defensive check that verifies the
// agent's process is currently running inside the named agentbox.
// Returns true when the update should proceed:
//   - agent running → true, no prompt
//   - agent not running, interactive shell, user says yes → true
//   - agent not running, interactive shell, user says no → false
//
// Returns an error (and the caller aborts) when:
//   - agent not running, non-interactive shell, --force not passed
//   - the pgrep check itself errored AND wasn't a plain "not found"
//     exit (handled as best-effort: we proceed without prompting).
//
// The check is best-effort: pgrep missing, exec exit codes >=2, or
// limactl errors all yield a warning + proceed, on the basis that a
// noisy half-broken check shouldn't block a maintenance operation
// the user explicitly asked for.
func preflightAgentRunning(cmd *cobra.Command, spaceName, agentboxName, containerID, agentCommand string) (bool, error) {
	errw := cmd.ErrOrStderr()
	running, err := agentProcessRunning(cmd.Context(), spaceName, containerID, agentCommand)
	if err != nil {
		cliWarn(logging.Box, "pre-flight check could not run (%v); proceeding", err)
		return true, nil
	}
	if running {
		return true, nil
	}
	in := cmd.InOrStdin()
	if !isInteractive(in) {
		return false, asUserError(fmt.Errorf(
			"no %q process running in box %q and stdin is non-interactive; "+
				"rerun with --force to skip the pre-flight check or to update anyway",
			agentCommand, agentboxName))
	}
	prompt := fmt.Sprintf(
		"  pre-flight: no %q process running in box %q; another binary may be in use here.\n"+
			"  update anyway? [y/N]: ",
		agentCommand, agentboxName)
	return promptYesNo(cmd.Context(), prompt, in, errw)
}

// agentProcessRunning returns true when `pgrep -f <agentCommand>`
// inside the agentbox container reports at least one match.
//
// Implementation uses os/exec directly rather than container.Client
// because we need access to the exit code (1 = nothing matched =
// answer is "no", which is a valid result, not an error). Output of
// pgrep is discarded — we only care about the exit code.
//
// agentCommand is the agent profile's Command (e.g., "claude" or
// "codex"). pgrep -f matches against /proc/<pid>/cmdline so it works
// for npm-shipped JS shims that show up as `node /path/to/claude`.
// False positives (vim editing claude-notes.txt) are possible; that's
// acceptable for a "skip the prompt" pre-flight.
func agentProcessRunning(ctx context.Context, spaceName, agentboxName, agentCommand string) (bool, error) {
	id, err := container.New(spaceName).ResolveContainerID(ctx, agentboxName)
	if err != nil {
		return false, err
	}
	shCmd := vmhost.ShellCommand(ctx, spaceName, agentMaintenanceExecArgs(id, "pgrep", "-f", agentCommand)...)
	shCmd.Stdout = io.Discard
	shCmd.Stderr = io.Discard
	err = shCmd.Run()
	return interpretPgrepExit(err)
}

// interpretPgrepExit maps the os/exec error from `pgrep -f` to our
// three-valued result:
//   - (true, nil)  → pgrep exited 0: at least one match.
//   - (false, nil) → pgrep exited 1: no match. NOT an error from the
//     caller's POV — the pre-flight question was answered.
//   - (false, err) → anything else: pgrep itself failed (missing
//     binary, bad args, exec couldn't run). Treated as inconclusive;
//     the caller proceeds with a warning.
func interpretPgrepExit(err error) (bool, error) {
	if err == nil {
		return true, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		if exitErr.ExitCode() == 1 {
			return false, nil
		}
		return false, fmt.Errorf("pgrep exit code %d", exitErr.ExitCode())
	}
	return false, err
}

// promptYesNo writes prompt to out, reads one line from in, returns
// true for "y"/"yes" (case-insensitive). Anything else (including
// empty input) returns false — matches the "[y/N]" convention where
// pressing Enter is "no". It ends with ctx: a question must not keep a
// command that Ctrl+C or a signal has cancelled. The caller is responsible
// for deciding whether the input is interactive enough to prompt at all
// (see isInteractive + preflightAgentRunning).
func promptYesNo(ctx context.Context, prompt string, in io.Reader, out io.Writer) (bool, error) {
	resumeSteps := suspendCLISteps()
	defer resumeSteps()
	_, _ = fmt.Fprint(out, prompt)
	if err := setSetupInput(ctx, termio.InputRead); err != nil {
		return false, err
	}
	line, err := awaitLine(ctx, func() (string, error) {
		scanner := bufio.NewScanner(in)
		scanner.Scan()
		return scanner.Text(), scanner.Err()
	})
	if holdErr := setSetupInput(ctx, termio.InputHold); holdErr != nil {
		return false, errors.Join(err, holdErr)
	}
	if err != nil {
		return false, err
	}
	answer := strings.ToLower(strings.TrimSpace(line))
	return answer == "y" || answer == "yes", nil
}

// awaitLine waits for read and ends with ctx. The read itself cannot be
// interrupted for every kind of input; a cancelled command leaves it behind.
func awaitLine(ctx context.Context, read func() (string, error)) (string, error) {
	type result struct {
		line string
		err  error
	}
	done := make(chan result, 1)
	go func() {
		line, err := read()
		done <- result{line, err}
	}()
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case result := <-done:
		if err := ctx.Err(); err != nil {
			return "", err // a late answer allows nothing
		}
		return result.line, result.err
	}
}

// readAnswer reads precisely one answer without consuming input meant for a
// later question or the inherited terminal of a child command. An input that
// ends before the line does returns io.EOF.
func readAnswer(ctx context.Context, in io.Reader) (string, error) {
	return awaitLine(ctx, func() (string, error) {
		var answer strings.Builder
		one := []byte{0}
		for {
			n, err := in.Read(one)
			if n > 0 {
				if one[0] == '\n' {
					return strings.ToLower(strings.TrimSpace(answer.String())), nil
				}
				if answer.Len() < 128 {
					answer.WriteByte(one[0])
				}
			}
			if err != nil {
				return "", err
			}
		}
	})
}

// isInteractive reports whether r is a terminal, so that prompting the user
// is meaningful. A character device is not enough: /dev/null and /dev/zero
// are not terminals. Returns false for io.Pipe, bytes.Reader,
// strings.Reader, and any non-*os.File: those are tests / CI / shell
// redirection.
func isInteractive(r io.Reader) bool { return stdinIsTerminal(r) }

func newAgentVersionsCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "versions",
		Short: "Print the latest available version of each managed agent CLI",
		Long: `Queries npm or the configured native release manifest for each registered
agent and prints the latest version and publish date (when available).

The version inside any given built box image is whatever was
` + "`latest`" + ` when its feature-composed image was built or rebuilt.
Compare via:

  yoloctl box exec <name> -- claude --version

When they drift, run ` + "`yoloctl agent update <agent>`" + ` to refresh
in place across every matching running box, or
` + "`yoloctl box reconcile <name> --rebuild`" + ` to rebuild that box's
feature-composed image and recreate it.

Each package lookup allows up to one minute. Failed lookups are reported
on stderr and responding packages still appear in the result.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runAgentVersions(cmd.Context(), cmd.OutOrStdout())
		},
	}
}

// runAgentVersions iterates every installed agent profile, fetches
// each one's latest distribution version, and prints a table.
// Profiles without a managed distribution are skipped (the table just doesn't
// list them). Goes through agentprofile.All so user-added profiles
// participate identically to the built-ins.
func runAgentVersions(ctx context.Context, out io.Writer) error {
	profiles, err := agentprofile.All()
	if err != nil {
		return err
	}
	// Stable order so the table doesn't shuffle between runs.
	names := make([]string, 0, len(profiles))
	for n, p := range profiles {
		if p.Distribution() == "" {
			continue
		}
		names = append(names, n)
	}
	sort.Strings(names)

	tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(tw, "AGENT\tPACKAGE\tLATEST\tPUBLISHED")
	for _, n := range names {
		profile := profiles[n]
		pkg := profile.Distribution()
		lookupCtx, cancel := context.WithTimeout(ctx, time.Minute)
		info, err := fetchAgentLatest(lookupCtx, &profile)
		cancel()
		if cause := ctx.Err(); cause != nil {
			return cause
		}
		if err != nil {
			cliWarn(logging.Box, "query %s: %v", pkg, err)
			_, _ = fmt.Fprintf(tw, "%s\t%s\t(error)\t-\n", n, pkg)
			continue
		}
		published := "-"
		if !info.Published.IsZero() {
			published = info.Published.Format("2006-01-02")
		}
		_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", n, pkg, info.Latest, published)
	}
	return tw.Flush()
}

// agentLatestInfo is the common version view of npm/native manifests. Native
// manifests currently publish no timestamp.
type agentLatestInfo struct {
	Latest    string
	Published time.Time
}

// fetchNpmLatest hits registry.npmjs.org for a single package. Uses
// the full packument endpoint (/<pkg>) rather than /<pkg>/latest
// because /latest doesn't return the per-version `time` map needed
// for the published date.
func fetchNpmLatest(ctx context.Context, pkg string) (*agentLatestInfo, error) {
	var packument struct {
		DistTags map[string]string    `json:"dist-tags"`
		Time     map[string]time.Time `json:"time"`
	}
	if err := fetchNpmRegistryJSON(ctx, pkg, &packument); err != nil {
		return nil, err
	}
	latest := packument.DistTags["latest"]
	if latest == "" {
		return nil, fmt.Errorf("registry response missing `latest` dist-tag")
	}
	info := &agentLatestInfo{Latest: latest}
	if t, ok := packument.Time[latest]; ok {
		info.Published = t
	}
	return info, nil
}

// fetchNpmLatestVersion reads only the version of the latest tagged release
// for lifecycle autoupdate, which has no use for publication times.
func fetchNpmLatestVersion(ctx context.Context, pkg string) (*agentLatestInfo, error) {
	var manifest struct {
		Version string `json:"version"`
	}
	if err := fetchNpmRegistryJSON(ctx, pkg+"/latest", &manifest); err != nil {
		return nil, err
	}
	if manifest.Version == "" {
		return nil, fmt.Errorf("registry response missing latest version")
	}
	return &agentLatestInfo{Latest: manifest.Version}, nil
}

func fetchNpmRegistryJSON(ctx context.Context, path string, result any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://registry.npmjs.org/"+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := doAgentRegistryRequest(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("registry status %s", resp.Status)
	}
	if err := json.NewDecoder(resp.Body).Decode(result); err != nil {
		return fmt.Errorf("parse registry response: %w", err)
	}
	return nil
}
