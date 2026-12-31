package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"sort"
	"time"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentplan"
	"github.com/leogr/yoloctl/internal/agentsession"
	"github.com/leogr/yoloctl/internal/agentsession/observe"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/filelink"
	"github.com/leogr/yoloctl/internal/imagename"
	"github.com/leogr/yoloctl/internal/logging"
	"github.com/leogr/yoloctl/internal/resources"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	vmhost "github.com/leogr/yoloctl/internal/vm"
	"github.com/spf13/cobra"
)

// The internal view retains the resolver's richer state so aggregation uses
// the same formatters as a single-space command.
type controllerBoxView struct {
	State        boxstate.Box         `json:"state"`
	Config       *agentbox.Config     `json:"config,omitempty"`
	Container    *container.Container `json:"container,omitempty"`
	ChatDeclared *bool                `json:"chat_declared,omitempty"`
	// Report is the box's agent-reported values and read health for member
	// display. The conversation record remains available for exact actions.
	Report *boxReportView `json:"report,omitempty"`
	// Plan is the plan reading shared by the boxes of this space, creating
	// account and agent (sharedPlans); the box's own reading and session
	// values stay in State.Conversation.Observed.
	Plan           *agentplan.Shared       `json:"plan,omitempty"`
	PiFailure      *agentsession.StateView `json:"pi_failure,omitempty"`
	PiSnapshotRead bool                    `json:"pi_snapshot_read,omitempty"`
	// These are populated only for a named recipe conversation refresh.
	RecipeReadAt     time.Time                 `json:"recipe_read_at,omitzero"`
	RecipeSelector   string                    `json:"recipe_selector,omitempty"`
	RecipeForeground *observe.RecipeForeground `json:"recipe_foreground,omitempty"`
	PiRecipe         *observe.PiRecipeEvidence `json:"pi_recipe,omitempty"`
	OpenCodeAIRC     *observe.OpenCodeAIRC     `json:"opencode_airc,omitempty"`
}

type boxReportView struct {
	Live     string                          `json:"live,omitempty"`
	Health   string                          `json:"health,omitempty"`
	Model    *agentsession.ObservedValueView `json:"model,omitempty"`
	Effort   *agentsession.ObservedValueView `json:"effort,omitempty"`
	Version  *agentsession.ObservedValueView `json:"version,omitempty"`
	LastTurn *agentsession.ObservedValueView `json:"last_turn,omitempty"`
	Context  *agentsession.ContextView       `json:"context,omitempty"`
	State    *agentsession.StateView         `json:"state,omitempty"`
	Session  *agentsession.SessionView       `json:"session,omitempty"`
}

func boxReportedValues(st *agentsession.Status) *boxReportView {
	if st == nil || st.Observed == nil {
		return nil
	}
	o := st.Observed.Current()
	return &boxReportView{Live: o.Live, Health: o.Health, Model: o.Model, Effort: o.Effort,
		Version: o.Version, LastTurn: o.LastTurn, Context: o.Context, State: o.State, Session: o.Session}
}

var callControllerView = callHostController

func controllerJSON(ctx context.Context, boot *spaceconfig.Bootstrap, method string, args []string, flags map[string][]string, dst any, errw io.Writer) error {
	raw := boundedBuffer{Limit: 64 << 20}
	req := controller.Request{ID: rand.Text(), Method: method, Space: boot.Name, Args: args, Flags: flags, Dash: -1}
	if err := callControllerView(ctx, boot, req, controller.ClientIO{Out: &raw, Err: errw}); err != nil {
		return spaceUpgradeRequestError(ctx, boot, req, err)
	}
	return decodeBoundedJSON(&raw.Buffer, dst, raw.Limit)
}

type boundedBuffer struct {
	bytes.Buffer
	Limit int64
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	if int64(b.Len()+len(p)) > b.Limit {
		return 0, errors.New("controller view exceeds size limit; select a narrower view")
	}
	return b.Buffer.Write(p)
}

// eachControllerSpace visits every configured space through its running
// controller, two minutes each at most, and starts no VM. It warns about each
// space that cannot be read or does not answer and returns their names.
func eachControllerSpace(ctx context.Context, visit func(context.Context, *spaceconfig.Bootstrap) error) (unavailable []string, err error) {
	names, err := spaceconfig.ListUncertain()
	if err != nil {
		return nil, err
	}
	for _, name := range names {
		readCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		boot, err := checkControllerSpace(readCtx, name)
		if err == nil {
			err = visit(readCtx, boot)
		}
		cancel()
		if cause := ctx.Err(); cause != nil {
			return nil, cause
		}
		if err != nil {
			unavailable = append(unavailable, name)
			cliWarn(logging.Host, "space %s unavailable: %v", name, err)
		}
	}
	return unavailable, nil
}

func controllerAllSpaces(cmd *cobra.Command, method string) error {
	if flagChanged(cmd, "space") {
		return asUserError(errors.New("--space and --all-spaces are mutually exclusive"))
	}
	if operator, err := loadOperatorClient(); err != nil {
		return err
	} else if operator != nil {
		return asUserError(errors.New("box operator cannot access all spaces"))
	}
	var boxes []boxstate.Box
	var images []imageRow
	var agents []agentStatusRow
	asJSON, _ := cmd.Flags().GetBool("json")
	warnedDisk := false
	workdir := ""
	if method == "box.list" {
		if workdir, _ = cmd.Flags().GetString("workdir"); workdir != "" {
			if _, _, err := canonicalizeMountArg(workdir); err != nil {
				return err
			}
		}
	}
	unavailable, err := eachControllerSpace(cmd.Context(), func(ctx context.Context, boot *spaceconfig.Bootstrap) error {
		switch method {
		case "box.list":
			var view []controllerBoxView
			err := controllerJSON(ctx, boot, "box.inventory", nil, nil, &view, cmd.ErrOrStderr())
			found := make([]boxstate.Box, 0, len(view))
			for _, b := range view {
				b.State.Config, b.State.Container = b.Config, b.Container
				found = append(found, b.State)
			}
			if workdir != "" && err == nil {
				var path string
				if path, _, err = canonicalizeTypedPath(workdir, boot.Mounts...); err != nil {
					return err
				}
				found = filterBoxStatesByWorkdir(found, path)
			}
			boxes = append(boxes, found...)
			if err == nil && !asJSON && !warnedDisk {
				warnedDisk = warnHostDisk(ctx, boot)
			}
			return err
		case "image.list":
			all, _ := cmd.Flags().GetBool("all")
			flags := map[string][]string{"all": {fmt.Sprint(all)}}
			var view []container.Image
			err := controllerJSON(ctx, boot, "image.inventory", nil, flags, &view, cmd.ErrOrStderr())
			images = append(images, tagImageRows(boot.Name, view)...)
			return err
		case "agent.status":
			noLatest, _ := cmd.Flags().GetBool("no-check-latest")
			flags := map[string][]string{"json": {"true"}, "no-check-latest": {fmt.Sprint(noLatest)}}
			var view []agentStatusRow
			err := controllerJSON(ctx, boot, method, nil, flags, &view, cmd.ErrOrStderr())
			for i := range view {
				view[i].Space = boot.Name
			}
			agents = append(agents, view...)
			return err
		}
		return errors.New("this command cannot aggregate spaces")
	})
	if err != nil {
		return err
	}
	switch method {
	case "box.list":
		if value, _ := cmd.Flags().GetBool("running"); value {
			boxes = filterBoxStatesRunning(boxes)
		}
		if value, _ := cmd.Flags().GetBool("runtime"); value {
			boxes = filterBoxStatesRuntime(boxes)
		}
		if value, _ := cmd.Flags().GetString("state"); value != "" {
			boxes = filterBoxStatesByState(boxes, value)
		}
		if asJSON {
			err = writeBoxStatesJSON(cmd.OutOrStdout(), boxes)
		} else {
			err = printBoxStates(cmd.OutOrStdout(), boxes, true)
		}
	case "image.list":
		if asJSON {
			err = writeImagesJSON(cmd.OutOrStdout(), images)
		} else {
			err = writeImagesTable(cmd.OutOrStdout(), images)
		}
	case "agent.status":
		if asJSON {
			err = writeAgentStatusJSON(cmd.OutOrStdout(), agents)
		} else {
			err = printAgentStatus(cmd.OutOrStdout(), agents, true)
		}
	}
	if err != nil {
		return err
	}
	if len(unavailable) > 0 {
		return fmt.Errorf("partial results: %d space(s) unavailable; start them or select one running space", len(unavailable))
	}
	return nil
}

func controllerSpaceShow(cmd *cobra.Command, args []string) error {
	space, err := resolveSpacePositional(args)
	if err != nil {
		return err
	}
	boot, err := loadRequiredSpaceBootstrap(space)
	if err != nil {
		return err
	}
	view := spaceShowData{AccountDiskID: boot.DiskID, AccountDiskUUID: boot.DiskUUID, MetadataOnly: true}
	view.Instance, _, err = findSpaceInstance(cmd.Context(), space)
	if err != nil {
		return err
	}
	if view.Instance.Name == "" {
		dir, err := vmhost.InstanceDir(space)
		if err != nil {
			return err
		}
		view.Instance = vmhost.Instance{Name: space, Status: "Absent", CPUs: boot.VM.CPUs, Memory: savedMemoryBytes(boot.VM.Memory), Dir: dir}
	}
	readCtx, cancel := context.WithTimeout(cmd.Context(), time.Minute)
	defer cancel()
	selected, selectedErr := checkControllerSpace(readCtx, space)
	if selectedErr == nil {
		var native spaceShowData
		if err := controllerJSON(readCtx, selected, "space.inventory", nil, nil, &native, cmd.ErrOrStderr()); err == nil {
			native.Instance = view.Instance
			view = native
		} else {
			selectedErr = err
		}
	}
	if cause := cmd.Context().Err(); cause != nil {
		return cause
	}
	if selectedErr != nil {
		view.RuntimeStatus, view.RuntimeError = "unavailable", selectedErr.Error()
	}
	view.ConfigPath, err = vmhost.InstanceConfigPath(space)
	if err != nil {
		return err
	}
	view.HostAgentLogPath, err = vmhost.LogPath(space)
	if err != nil {
		return err
	}
	view.SavedDisk = boot.VM.Disk
	fillNestedSpaceShow(&view, boot)
	supported := false
	if g, ok := dataDiskGrower(boot.VM.Backend); ok {
		supported, _ = g.DataDiskGrowSupported(boot.Name, boot.VM.Image)
	}
	view.DataDisk = dataDiskShown(boot, supported)
	view.DataDiskBytes, _ = spaceconfig.DataDiskBytes(boot.VM.DataDisk)
	if boot.DataDiskGrow != nil {
		view.DataDiskGrow = boot.DataDiskGrow.Phase
	}
	if asJSON, _ := cmd.Flags().GetBool("json"); asJSON {
		return writeSpaceShowJSON(cmd.OutOrStdout(), &view)
	}
	return writeSpaceShow(cmd.OutOrStdout(), &view)
}

// savedMemoryBytes is a saved VM memory size in bytes, or 0 when unset or
// unreadable.
func savedMemoryBytes(saved string) uint64 {
	n, _ := resources.VMBytes(saved)
	return n
}

func controllerSpaceList(cmd *cobra.Command, _ []string) error {
	instances, err := vmhost.New().ListForDisplay(cmd.Context())
	if err != nil {
		return err
	}
	present := map[string]bool{}
	for _, inst := range instances {
		present[inst.Name] = true
	}
	names, err := spaceconfig.List()
	if err != nil {
		return err
	}
	disks := map[string]spaceListDisks{}
	for _, name := range names {
		boot, err := spaceconfig.LoadBootstrap(name)
		if err != nil {
			if !present[name] {
				cliWarn(logging.Host, "space %s: %v", name, err)
				instances = append(instances, vmhost.Instance{Name: name, Status: "Unconfigured"})
			}
			continue
		}
		dataBytes, _ := spaceconfig.DataDiskBytes(boot.VM.DataDisk)
		disks[name] = spaceListDisks{savedSystem: boot.VM.Disk, dataBytes: dataBytes}
		if present[name] {
			continue
		}
		d, err := vmhost.Driver(boot.VM.Backend)
		if err != nil {
			instances = append(instances, vmhost.Instance{Name: name, VMType: boot.VM.Backend,
				Status: "Unavailable", StatusDetail: err.Error()})
			continue
		}
		dir, err := d.InstanceDir(name)
		if err != nil {
			return err
		}
		// A space without a VM shows the sizes saved for its next one.
		instances = append(instances, vmhost.Instance{Name: name, Status: "Absent", CPUs: boot.VM.CPUs,
			Memory: savedMemoryBytes(boot.VM.Memory), Disk: savedDiskBytes(boot.VM.Disk), Dir: dir})
	}
	sort.Slice(instances, func(i, j int) bool { return instances[i].Name < instances[j].Name })
	if asJSON, _ := cmd.Flags().GetBool("json"); asJSON {
		return writeInstancesJSON(cmd.OutOrStdout(), instances, disks)
	}
	return printInstances(cmd.OutOrStdout(), instances, disks)
}

// spaceWorkdirsProjection returns all workdirs or identifies an unreadable
// declaration, so the caller can retain the specific remedy across the RPC.
type spaceWorkdirsProjection struct {
	Groups        []spaceShowWorkdir `json:"groups,omitempty"`
	UnreadableBox string             `json:"unreadable_box,omitempty"`
}

// Native output is serialized as a typed internal view, never a host pathname
// to read or write. This helper is shared by host and completion queries.
func runControllerView(ctx context.Context, req controller.Request, out io.Writer) (bool, error) {
	switch req.Method {
	case "space.workdirs":
		groups, err := workdirsForSpaceShowMode(req.Space, true)
		projection := spaceWorkdirsProjection{Groups: groups}
		if err != nil {
			var unreadable filelink.WorkdirReadError
			if !errors.As(err, &unreadable) {
				return true, err
			}
			projection.UnreadableBox = unreadable.Box
		}
		return true, json.NewEncoder(out).Encode(projection)
	case "space.inventory":
		view, err := collectSpaceShow(ctx, req.Space)
		if err != nil {
			return true, err
		}
		return true, json.NewEncoder(out).Encode(view)
	case spaceTelemetryMethod:
		interval, err := parseTelemetryInterval(req.Flags["interval"])
		if err != nil {
			return true, err
		}
		return true, streamTelemetry(ctx, out, nativeTelemetrySource(req.Space), interval)
	case spaceStorageMethod:
		data, err := parseSpaceStorageFlags(req.Flags)
		if err != nil {
			return true, err
		}
		if data {
			return true, dataStorageView(ctx, req.Space, out)
		}
		return true, runSpaceStorageView(ctx, req.Space, out)
	case boxDriftMethod:
		var view []boxDriftView
		var err error
		if len(req.Flags) == 0 {
			view, err = collectBoxDrift(ctx, req.Space, req.Args)
		} else if len(req.Flags) == 1 && slices.Equal(req.Flags[upgradeDriftFlag], []string{"true"}) {
			view, err = collectBoxDriftView(ctx, req.Space, req.Args, true)
		} else {
			return true, errors.New("invalid box drift view flags")
		}
		if err != nil {
			return true, err
		}
		return true, json.NewEncoder(out).Encode(view)
	case "box.inventory":
		// One named box, or the whole space.
		recipeConversation := slices.Equal(req.Flags["recipe-conversation"], []string{"true"})
		if recipeConversation && len(req.Args) != 1 {
			return true, errors.New("a recipe conversation refresh requires one box")
		}
		var recipeReadAt time.Time
		if recipeConversation {
			recipeReadAt = time.Now()
		}
		var boxes []boxstate.Box
		switch len(req.Args) {
		case 0:
			all, err := newBoxStateResolver().ResolveSpaceSummary(ctx, req.Space)
			if err != nil {
				return true, err
			}
			boxes = all
		case 1:
			if err := validateAgentboxName(req.Args[0]); err != nil {
				return true, err
			}
			box, err := newBoxStateResolver().ResolveOneView(ctx, req.Space, req.Args[0], boxstate.RuntimeSummary)
			if err != nil {
				return true, err
			}
			boxes = []boxstate.Box{box}
		default:
			return true, errors.New("box inventory names at most one box")
		}
		view := boxInventoryView(ctx, boxes)
		if recipeConversation {
			view[0].RecipeReadAt = recipeReadAt
			view[0].RecipeSelector = untrackedRecipeSelector(boxes[0])
			view[0].RecipeForeground = untrackedRecipeForeground(boxes[0])
			view[0].PiRecipe = piRecipeView(boxes[0])
			view[0].OpenCodeAIRC = openCodeAIRCView(boxes[0], view[0])
		}
		return true, json.NewEncoder(out).Encode(view)
	case "image.inventory":
		filter := imagename.ListFilter
		if values := req.Flags["all"]; len(values) > 0 && values[0] == "true" {
			filter = ""
		}
		images, err := container.New(req.Space).ImagesList(ctx, filter)
		if err != nil {
			return true, err
		}
		return true, json.NewEncoder(out).Encode(images)
	}
	return false, nil
}
