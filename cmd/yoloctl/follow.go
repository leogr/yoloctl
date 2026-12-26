package main

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/chatui"
	"github.com/leogr/yoloctl/internal/config"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/filelink"
	"github.com/leogr/yoloctl/internal/followview"
	"github.com/leogr/yoloctl/internal/hostintegration"
	"github.com/leogr/yoloctl/internal/linkview"
	"github.com/leogr/yoloctl/internal/markdownview"
	"github.com/leogr/yoloctl/internal/mermaid"
	"github.com/leogr/yoloctl/internal/session"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"github.com/leogr/yoloctl/internal/termio"
	vmhost "github.com/leogr/yoloctl/internal/vm"
	"github.com/leogr/yoloctl/internal/vmapi"
	"github.com/spf13/cobra"
	"golang.org/x/term"
)

var (
	followGetwd          = os.Getwd
	followRun            = followview.Run
	followResolveInitial = linkview.ResolveInitial
	followHostAllowed    = func() error {
		if spaceenv.Native() || os.Getenv(spaceenv.ContextEnv) != "" {
			return errors.New("follow is a host-only view")
		}
		if _, present := os.LookupEnv("OPENSHELL_SANDBOX"); present {
			return errors.New("follow is unavailable inside an agent box")
		}
		op, err := loadOperatorClient()
		if err != nil {
			return err
		}
		if op != nil {
			return errors.New("box operator cannot open follow")
		}
		if installContainerSignal() != "" {
			return errors.New("follow is a host-only view")
		}
		return nil
	}
	followInteractive = func(cmd *cobra.Command) bool {
		return term.IsTerminal(int(os.Stdout.Fd())) && stdinIsTerminal(cmd.InOrStdin())
	}
	followGrants  = currentFollowGrants
	followCommand = vmhost.ShellCommand
	followDefault = func(ctx context.Context, space string) (string, error) {
		boot, err := checkControllerSpace(ctx, space)
		if err != nil {
			return "", err
		}
		var settings spaceconfig.Config
		if err := controllerJSON(ctx, boot, "space.settings", nil, nil, &settings, io.Discard); err != nil {
			return "", err
		}
		return settings.DefaultWorkdir, nil
	}
)

func newFollowCmd() *cobra.Command {
	var host bool
	var format string
	var linkRoot, navigationRoot string
	cmd := &cobra.Command{Use: "follow PATH", Short: "Watch a granted file in a live text or Markdown view", Long: `Read a file inside the selected running VM, below its current space grants.
Relative paths search the space’s default workdir, shared folders and the host workdirs of boxes in the space. If several files match, choose one by its full path. Completion offers relative paths and absolute grant roots. No VM is started and grants are never
changed. Symlink components in VM paths are refused: use a direct
path inside a grant. --host explicitly reads a host file instead, relative
to the launch directory, without contacting a VM; it cannot use --space.

Files open at the top. If new text keeps arriving at the end just after the
file opens, or while the end is in view, Follow moves there and follows it.
The view checks the file once per second; press r to refresh at once. Scroll,
select text or focus a control to pause. Home goes to the start. Press f or
End to follow even a slow log. Follow loads files through 2 MiB in full. Larger
files use a 1 MiB plain text window even with --format markdown. Page up/down
browses the windows. Ctrl+S toggles Markdown source. Drag to copy selected text
or press y to copy it again. Both use the host clipboard policy. Press q to
close the view. In the TUI, Markdown file links open a Follow tab. In a VM, links also search from the document’s folder. Each tab keeps its selected path and navigation root. Standalone local
file opening requires a tab channel. HTTP(S) links use host seams.browser
on/ask/off, including standalone. In ask mode, Ctrl+O opens and Esc cancels.
Fragments open the file only. A failed read marks the last display stale.

  yoloctl follow notes.md --space dev
  yoloctl follow --host --format text /tmp/service.log`, Args: func(cmd *cobra.Command, args []string) error {
		if err := cobra.ExactArgs(1)(cmd, args); err != nil {
			return err
		}
		if args[0] == "" {
			return errors.New("select a file path")
		}
		if _, err := followview.ParseFormat(format); err != nil {
			return err
		}
		if linkRoot != "" && navigationRoot != "" {
			return errors.New("local navigation roots are mutually exclusive")
		}
		if host && cmd.Flags().Changed("space") {
			return errors.New("--host and --space are mutually exclusive")
		}
		return nil
	}, RunE: func(cmd *cobra.Command, args []string) error {
		if err := followHostAllowed(); err != nil {
			return asUserError(err)
		}
		if !followInteractive(cmd) {
			return asUserError(errors.New("follow needs an interactive terminal"))
		}
		// This view owns its local terminal. Keep private channels out of VM children.
		view, err := termio.InheritedView()
		if err != nil {
			return err
		}
		defer runtime.KeepAlive(view)
		// The image channel too, before anything can start a helper that
		// would inherit it.
		pictures := claimFollowPictures()
		defer pictures.close()
		// Inside the TUI a followed file's links ask for follow tabs on the
		// channel main claimed at start, as chat and space view do.
		requests := tabRequests(cmd.Context())
		if requests != nil {
			defer func() { _ = requests.Close() }()
		}
		var path, space, workdir string
		var reader followview.Reader
		if host {
			// A title base is optional for an already absolute host target.
			workdir, _ = followGetwd()
			path, err = absoluteFollowPath(args[0], workdir)
			reader = followview.HostReader{Path: path}
		} else {
			space, err = selectedSpace(cmd)
			if err != nil {
				return asUserError(err)
			}
			// Resolve the absolute name once. Polls use only that pinned name and space.
			// The same pinned default workdir also supplies the title base for
			// absolute paths; it never changes the path used by the reader.
			workdir, err = resolveFollowWorkdir(cmd.Context(), space)
			if cmd.Context().Err() != nil {
				return cmd.Context().Err()
			}
			if err != nil {
				var absent absentSpaceError
				if followRelativePath(args[0]) || errors.As(err, &absent) {
					return err
				}
				// Absolute/home targets do not need settings to resolve; retain
				// their existing reader path when the title base is unavailable.
				workdir = ""
			}
			if followRelativePath(args[0]) && linkRoot == "" && navigationRoot == "" {
				base := filelink.Context{Mode: "vm", Space: space, Root: workdir, Base: workdir}
				search := vmFileSearch(base, nil)
				target, selected, resolveErr := followResolveInitial(cmd.Context(), search, filelink.Input{Value: args[0], Literal: true})
				if resolveErr != nil {
					return asUserError(resolveErr)
				}
				if !selected {
					return nil
				}
				path, linkRoot = target.Path, target.Root
			} else {
				path, err = absoluteFollowPath(args[0], workdir)
				if err == nil && linkRoot == "" && navigationRoot == "" {
					base := filelink.Context{Mode: "vm", Space: space, Root: workdir, Base: workdir}
					if target, e := vmFileSearch(base, nil).ExactTarget(cmd.Context(), path); e == nil {
						navigationRoot = target.Root
					}
				}
			}
			reader = followVMReader(space, path).ForView()
		}
		if err != nil {
			return asUserError(err)
		}
		selectedFormat, _ := followview.ParseFormat(format)
		if selectedFormat == followview.Auto {
			selectedFormat = followview.Text
			ext := strings.ToLower(filepath.Ext(path))
			if ext == ".md" || ext == ".markdown" {
				selectedFormat = followview.Markdown
			}
		}
		prefs, err := config.LoadTUI()
		if err != nil {
			return err
		}

		mode := "vm"
		if host {
			mode = "host"
		}
		originalRoot := linkRoot
		if originalRoot == "" {
			originalRoot = navigationRoot
		}
		navigation, navErr := filelink.ForFile(mode, space, path, workdir, originalRoot)
		if navErr != nil {
			return asUserError(navErr)
		}
		if !host && workdir != navigation.Root {
			navigation.SpaceDefault = workdir
		}
		if linkRoot != "" {
			if host {
				reader = followview.HostReader{Path: path, Root: linkRoot}
			} else {
				r := followVMReader(space, path)
				r.Root = linkRoot
				reader = r.ForView()
			}
		}
		opts := followview.Options{Reader: reader, Path: path, Workdir: workdir, Space: space, Format: selectedFormat}
		var search *filelink.Search
		var nav *filelink.Navigator
		var open func(filelink.Target) error
		if host {
			nav, open, err = fileNavigation(cmd.Context(), navigation, requests, fileNavigationSource{Path: path, Bounded: linkRoot != ""})
		} else {
			base := filelink.Context{Mode: "vm", Space: space, Base: workdir, Root: workdir}
			search = vmFileSearch(base, &navigation)
			nav, open, err = registerFileNavigation(cmd.Context(), navigation, requests, func(t filelink.Target) bool {
				return search.Verify(cmd.Context(), t) == nil
			}, fileNavigationSource{Path: path, Bounded: linkRoot != ""})
		}
		if err != nil {
			return err
		}
		presenter := followPresenter(cmd.Root(), host, space, workdir, navigation, requests != nil)
		presenter.searchFiles = !host
		changed := make(chan struct{}, 1)
		presenter.run = newPresenterRun(cmd.Context(), presenter.space, requests, func() {
			select {
			case changed <- struct{}{}:
			default:
			}
		})
		opts.Commands = presenter.commands()
		if presenter.run != nil {
			run := presenter.run
			opts.CommandsAt = func(disk string) func(markdownview.CommandFence) (markdownview.CommandCard, bool) {
				if host {
					disk = run.windowDisk // a host file's commands mean the window's space
				}
				return presenter.commandsAt(disk)
			}
			opts.CommandsChanged = changed
			opts.CommandsShown = run.shown
			opts.Run = func(chip markdownview.Action) tea.Cmd {
				wait := run.claim(chip) // numbered now, written in claim order
				return func() tea.Msg {
					if err := wait(); err != nil {
						return followview.ActionResultMsg{Err: err}
					}
					return nil
				}
			}
			opts.Withdraw = func(n int) tea.Cmd {
				wait := run.claimWithdraw(n) // bound to its click now
				return func() tea.Msg { _ = wait(); return nil }
			}
		}
		// Inside the TUI its image channel shows pictures; on its own,
		// Follow owns the host terminal and is its own image host, as chat
		// is. A seams.image_previews the TUI refuses turns them off, and
		// Follow says why once, as chat does.
		var standalone *standaloneImages
		limit, limitErr := prefs.ImagePreviews()
		if ownsTerminalImages(&chatPreviews{conn: pictures.conn}, os.Getenv("YOLOCTL_TUI"), prefs.ImagesEnabled()) {
			standalone = newFollowImages(cmd.Context(), nav.Context, limit)
			standalone.configureFollow(&opts)
		} else {
			pictures.configure(&opts)
		}
		opts.PictureLimit = limit
		if limitErr != nil {
			opts.PreviewImage, opts.PicturesRefused = nil, limitErr.Error()
		}
		opts.Navigation = nav
		opts.FileSearch = search
		if requests != nil {
			opts.OpenFile = func(t filelink.Target) tea.Cmd {
				return func() tea.Msg { return followview.ActionResultMsg{Err: open(t), Text: "Opened file in follow"} }
			}
		}
		var browser chatui.Options
		configureChatBrowser(cmd.Context(), &browser, prefs.BrowserPolicy(), hostintegration.OpenURL)
		opts.ConfirmLinks = browser.ConfirmLinks
		if browser.OpenLink != nil {
			opts.OpenLink = func(url string) tea.Cmd {
				return func() tea.Msg {
					result := browser.OpenLink(url)()
					if r, ok := result.(chatui.ActionResultMsg); ok {
						return followview.ActionResultMsg{Err: r.Err, Text: r.Text}
					}
					return result
				}
			}
		}

		if prefs.ClipboardEnabled() {
			opts.Copy = func(text string) tea.Cmd {
				sequence, notice := termio.EvaluateOSC52(termio.OSC52{Selection: "c", Payload: base64.StdEncoding.EncodeToString([]byte(text))}, true)
				if sequence == "" {
					return func() tea.Msg { return followview.CopyResultMsg{Err: errors.New(notice)} }
				}
				return tea.Raw(sequence)
			}
		}
		if prefs.MermaidEnabled() {
			client := mermaid.Default()
			defer client.Close()
			opts.Mermaid = client
		}
		err = followRun(cmd.Context(), opts)
		if standalone != nil {
			standalone.close(os.Stdout) // free this view's pictures on the host terminal
		}
		return err
	}}
	cmd.Flags().String("space", "", "Space whose grants and VM contain the file")
	cmd.Flags().BoolVar(&host, "host", false, "Read an explicitly selected host file instead of the VM")
	cmd.Flags().StringVar(&linkRoot, "link-root", "", "Pinned local navigation boundary")
	_ = cmd.Flags().MarkHidden("link-root")
	cmd.Flags().StringVar(&navigationRoot, "navigation-root", "", "Pinned manual navigation context")
	_ = cmd.Flags().MarkHidden("navigation-root")
	cmd.Flags().StringVar(&format, "format", "auto", "Display format: auto, text or markdown")
	_ = cmd.RegisterFlagCompletionFunc("space", completeSpaces)
	_ = cmd.RegisterFlagCompletionFunc("format", func(*cobra.Command, []string, string) ([]cobra.Completion, cobra.ShellCompDirective) {
		return []cobra.Completion{"auto", "text", "markdown"}, cobra.ShellCompDirectiveNoFileComp
	})
	cmd.ValidArgsFunction = completeFollowPaths
	return cmd
}
func resolveFollowWorkdir(ctx context.Context, space string) (string, error) {
	workdir, err := followDefault(ctx, space)
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(workdir) {
		return "", fmt.Errorf("space %s has no absolute default workdir", space)
	}
	return workdir, nil
}

func followRelativePath(value string) bool {
	return !filepath.IsAbs(value) && value != "~" && !strings.HasPrefix(value, "~/")
}

func absoluteFollowPath(value, base string) (string, error) {
	if followRelativePath(value) && base != "" {
		value = filepath.Join(base, value)
	}
	return expandUserPath(value)
}

// An unstamped executable needs a full hash. Resolve it once, on demand.
var followExecutableIdentity = sync.OnceValues(controller.ExecutableIdentity)

// currentFollowGrants is the space's granted roots and the disk of the
// same host record, the one each read is routed by.
func currentFollowGrants(ctx context.Context, space string) (followview.VMAccess, error) {
	boot, err := loadRequiredSpaceBootstrap(space)
	if err != nil {
		return followview.VMAccess{}, err
	}
	inst, found, err := vmhost.New().Lookup(ctx, space)
	if err != nil {
		return followview.VMAccess{}, err
	}
	if err := ctx.Err(); err != nil {
		return followview.VMAccess{}, err
	}
	if found && inst.Status == "Stopped" && boot.ImageUpdate == nil {
		return followview.VMAccess{}, vmapi.SpaceStoppedError(boot.Name)
	}
	if !found {
		return followview.VMAccess{}, fmt.Errorf("space %s is not running; start it explicitly", space)
	}
	if inst.Status != "Running" {
		return followview.VMAccess{}, fmt.Errorf("space %s is not running", space)
	}
	roots := make([]string, 0, len(boot.Mounts))
	for _, mount := range boot.Mounts {
		roots = append(roots, mount.Source)
	}
	access := followview.VMAccess{Roots: roots, Disk: boot.DiskID, Backend: boot.VM.Backend}
	if boot.Bundle == "" {
		return access, nil
	}
	// Use the bundle from this grant lookup if the reader fails to reply.
	access.Remedy = func() string {
		identity, err := followExecutableIdentity()
		if err != nil || identity == "" || boot.Bundle == identity {
			return ""
		}
		return selectedBuildRemedy(boot.Name, boot.Bundle, identity)
	}
	return access, nil
}

// followVMReader reads through the reader of the yoloctl companion
// installed in the VM, run as the ordinary VM user.
func followVMReader(space, path string) followview.VMReader {
	return followview.VMReader{
		Space:     space,
		Path:      path,
		Authority: func(ctx context.Context) (followview.VMAccess, error) { return followGrants(ctx, space) },
		Command: func(ctx context.Context, args ...string) *exec.Cmd {
			return followCommand(ctx, space, append([]string{session.VMBinaryPath}, args...)...)
		},
	}
}

// followCompletionBudget bounds Tab completion, which fails nothing and must
// never block the user. Tests that start local guest readers raise it.
var followCompletionBudget = 2 * time.Second

func completeFollowPaths(cmd *cobra.Command, args []string, token string) ([]cobra.Completion, cobra.ShellCompDirective) {
	directive := cobra.ShellCompDirectiveNoFileComp
	if len(args) > 0 || followHostAllowed() != nil {
		return nil, directive
	}
	host, _ := cmd.Flags().GetBool("host")
	if host {
		if cmd.Flags().Changed("space") {
			return nil, directive
		}
		return listPathCandidates(token, false, nil)
	}
	space, err := selectedSpace(cmd)
	if err != nil {
		return nil, directive
	}
	ctx, cancel := context.WithTimeout(cmd.Context(), followCompletionBudget)
	defer cancel()
	access, err := followGrants(ctx, space)
	roots := access.Roots
	if err != nil || len(roots) == 0 {
		return nil, directive
	}
	var grantCandidates []cobra.Completion
	selectedRoot := false
	for _, root := range roots {
		candidate := strings.TrimRight(root, string(filepath.Separator)) + string(filepath.Separator)
		if candidate == token {
			selectedRoot = true
		} else if strings.HasPrefix(candidate, token) {
			grantCandidates = append(grantCandidates, cobra.CompletionWithDesc(candidate, "space grant"))
		}
	}
	// A fully selected grant is a directory to list, including when another
	// grant is nested below it. Prefix suggestions must not intercept it.
	if selectedRoot {
		grantCandidates = nil
	}
	if len(grantCandidates) > 0 {
		sort.Strings(grantCandidates)
		directive |= cobra.ShellCompDirectiveNoSpace
		if token != "" {
			return grantCandidates, directive
		}
	}
	literalParent, base := splitCompletionToken(token)
	lookup := literalParent
	if lookup == "" {
		lookup = "."
	}
	workdir := ""
	if followRelativePath(lookup) {
		workdir, err = resolveFollowWorkdir(ctx, space)
		if err != nil {
			return grantCandidates, directive
		}
	}
	var parents []string
	if workdir != "" && filepath.IsLocal(lookup) {
		search := vmFileSearch(filelink.Context{Mode: "vm", Space: space, Base: workdir, Root: workdir}, nil)
		if origins, err := search.Origins(ctx, false, true); err == nil {
			for _, origin := range origins {
				parents = append(parents, origin.Base)
			}
		}
	} else {
		parents = append(parents, workdir)
	}
	var out []cobra.Completion
	seen := map[string]bool{}
	for _, parent := range parents {
		path, err := absoluteFollowPath(lookup, parent)
		if err != nil || ctx.Err() != nil {
			continue
		}
		entries, err := followVMReader(space, path).List(ctx, path, base)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			value := literalParent + entry
			if !completable(value) {
				continue
			}
			if !seen[value] {
				seen[value] = true
				out = append(out, value)
			}
			if strings.HasSuffix(entry, "/") {
				directive |= cobra.ShellCompDirectiveNoSpace
			}
		}
	}
	return append(out, grantCandidates...), directive
}

// followPresenter is what a Follow view knows for its command cards. A VM
// file's commands mean its own space; a host file's mean the space of the TUI
// window showing it, and none outside a TUI. Show needs the TUI's request
// channel (outside a TUI the card says where it would work), and a relative
// path uses the shared VM space search.
func followPresenter(root *cobra.Command, host bool, space, workdir string, navigation filelink.Context, inTUI bool) presenterView {
	v := presenterView{root: root, space: space}
	if host {
		v.space = ""
		if os.Getenv("YOLOCTL_TUI") == "1" {
			v.space = os.Getenv(config.SpaceEnv)
		}
	} else {
		v.workdir = workdir
	}
	v.navigation, v.standalone = &navigation, !inTUI
	return v
}
