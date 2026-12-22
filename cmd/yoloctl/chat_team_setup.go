package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"github.com/spf13/cobra"
)

const teamRoomBindingFlag = "team-room-binding"

type teamBoxPreviewKey struct{}
type teamBoxBindingKey struct{}

type teamBoxReview struct {
	Box         string             `json:"box,omitempty"`
	NeedsRoom   bool               `json:"needs_room"`
	Declaration string             `json:"declaration,omitempty"`
	Previous    string             `json:"previous,omitempty"`
	Runtime     *teamReviewRuntime `json:"runtime,omitempty"`
}

type teamRoomBinding struct {
	Disk, Room, Declaration string
	Generation              uint64
	Previous                string
	Runtime                 *teamReviewRuntime
}

func teamBoxPreview(ctx context.Context) bool {
	preview, _ := ctx.Value(teamBoxPreviewKey{}).(bool)
	return preview
}

func writeTeamBoxPreview(ctx context.Context, cfg *agentbox.Config, needsRoom bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	review := teamBoxReview{NeedsRoom: needsRoom, Box: cfg.Name}
	if needsRoom {
		var err error
		review.Declaration, err = enrollmentDeclarationHash(cfg)
		if err != nil {
			return err
		}
	}
	return json.NewEncoder(os.Stdout).Encode(review)
}

func teamBinding(ctx context.Context) *teamRoomBinding {
	binding, _ := ctx.Value(teamBoxBindingKey{}).(*teamRoomBinding)
	return binding
}

func checkTeamBoxBinding(ctx context.Context, cfg *agentbox.Config, plan teamMembershipPlan) error {
	binding := teamBinding(ctx)
	if binding == nil {
		return nil
	}
	room := plan.Room
	hash, err := enrollmentDeclarationHash(cfg)
	if err != nil {
		return err
	}
	if room == nil || !plan.Enroll || room.DiskID != binding.Disk || room.ID != binding.Room || room.Generation != binding.Generation || hash != binding.Declaration {
		return errors.New("the box or chat room changed after setup was approved; check chat status and review the command again")
	}
	return nil
}

func teamPreviewMethod(method string) string {
	switch method {
	case "box.create":
		return "box.create-team-preview"
	case "box.copy":
		return "box.copy-team-preview"
	case "box.set":
		return "box.set-team-preview"
	case "box.edit.apply":
		return "box.edit-team-preview"
	default:
		return ""
	}
}

func teamPreviewTarget(method string) string {
	switch method {
	case "box.create-team-preview":
		return "box.create"
	case "box.copy-team-preview":
		return "box.copy"
	case "box.set-team-preview":
		return "box.set"
	case "box.edit-team-preview":
		return "box.edit.apply"
	default:
		return ""
	}
}

// A read-only native command validates the same resolved request before the
// host opens a room question. Existing rooms go through the ordinary mutation
// and its locked membership preflight. This request grants no authority.
func prepareTeamBoxWorker(ctx context.Context, req *controller.Request) (context.Context, bool, error) {
	if method := teamPreviewTarget(req.Method); method != "" {
		if !currentControllerPrincipal(ctx).Admin() || req.Terminal || req.View || req.Session != nil || req.Present != nil || len(req.Flags[teamRoomBindingFlag]) != 0 {
			return ctx, true, errors.New("invalid host box chat preview")
		}
		store, err := nativeChatStoreFn()
		if err != nil {
			return ctx, true, err
		}
		room, err := store.Load()
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return ctx, true, err
		}
		if room != nil {
			return ctx, true, json.NewEncoder(os.Stdout).Encode(teamBoxReview{})
		}
		req.Method = method
		return context.WithValue(ctx, teamBoxPreviewKey{}, true), false, nil
	}
	if values, ok := req.Flags[teamRoomBindingFlag]; ok {
		var binding teamRoomBinding
		if !currentControllerPrincipal(ctx).Admin() || teamPreviewMethod(req.Method) == "" || len(values) != 1 || json.Unmarshal([]byte(values[0]), &binding) != nil || binding.Disk != spaceenv.Current().DiskID || binding.Room == "" || binding.Generation == 0 || binding.Declaration == "" {
			return ctx, true, errors.New("invalid box chat room binding")
		}
		delete(req.Flags, teamRoomBindingFlag)
		return context.WithValue(ctx, teamBoxBindingKey{}, &binding), false, nil
	}
	return ctx, false, nil
}

func reviewTeamBoxSetup(cmd *cobra.Command, target controllerTarget, req *controller.Request) error {
	previewMethod := teamPreviewMethod(req.Method)
	// A set can enter team mode only by changing its effective features.
	if req.Method == "box.set" {
		_, plural := req.Flags["features"]
		_, singular := req.Flags["feature"]
		if !plural && !singular {
			return nil
		}
	}
	if previewMethod == "" || target.Operator || req.Present != nil || !stdinIsTerminal(cmd.InOrStdin()) || !writerIsTerminal(cmd.OutOrStdout()) {
		return nil
	}
	if jsonOutput, _ := cmd.Flags().GetBool("json"); jsonOutput {
		return nil
	}
	preview := *req
	preview.ID, preview.Method = rand.Text(), previewMethod
	var raw bytes.Buffer
	if err := target.Call(cmd.Context(), preview, controller.ClientIO{Out: &raw, Err: cmd.ErrOrStderr()}); err != nil {
		return err
	}
	var review teamBoxReview
	if err := decodeBoundedJSON(&raw, &review, controller.MaxDocument); err != nil {
		return err
	}
	if !review.NeedsRoom {
		return nil
	}
	if review.Declaration == "" {
		return errors.New("box chat review did not identify its declaration")
	}
	human := defaultChatHuman()
	if layout.ValidateName("chat human", human) != nil || human == managedchat.DefaultBox || human == review.Box {
		return fmt.Errorf("first room creation needs a usable human name; run yoloctl chat ensure --human NAME --space %s", target.Space)
	}
	if review.Box == managedchat.DefaultBox {
		return fmt.Errorf("the first chat room reserves this box name; run yoloctl chat ensure --box NAME --space %s with a different server name", target.Space)
	}
	approved, err := confirmInstall(cmd.Context(), "Start managed chat for this space? [y/N] ", cmd.InOrStdin(), cmd.ErrOrStderr())
	if err != nil {
		return err
	}
	if !approved {
		return teamRoomRequired(cmd.Context(), target.Space)
	}
	var status managedchat.Status
	if err := callChatTargetInto(cmd.Context(), target, "chat.ensure", chatEnsurePayload{chatRuntimeRequest: chatRuntimeRequest{DefaultHuman: human}, ExpectAbsent: true}, &status, cmd.ErrOrStderr()); err != nil {
		return err
	}
	if status.Room == nil || status.Room.DiskID != target.DiskID || status.Room.ID == "" || status.Room.Generation == 0 || !status.RuntimeApplied || !status.ServerReady {
		return fmt.Errorf("chat setup was not confirmed; inspect yoloctl chat status --space %s --json", target.Space)
	}
	binding, err := json.Marshal(teamRoomBinding{Disk: target.DiskID, Room: status.Room.ID, Generation: status.Room.Generation, Declaration: review.Declaration, Previous: review.Previous, Runtime: review.Runtime})
	if err != nil {
		return err
	}
	if req.Flags == nil {
		req.Flags = map[string][]string{}
	}
	req.Flags[teamRoomBindingFlag] = []string{string(binding)}
	return nil
}

type teamReviewRuntime struct {
	State boxstate.RuntimeState
	Run   container.Run
}

func observeTeamReviewRuntime(ctx context.Context, cfg *agentbox.Config, plan boxChangePlan) (*teamReviewRuntime, error) {
	target := &teamReviewRuntime{State: plan.runtime}
	if plan.runtime == boxstate.RuntimeMissing {
		return target, nil
	}
	details, err := container.New(cfg.Space).Inspect(ctx, cfg.Name)
	if err != nil {
		return nil, err
	}
	if details == nil || details.Name != cfg.Name || details.Labels[agentbox.LabelSpace] != cfg.Space || details.Labels[agentbox.LabelAgentbox] != cfg.Name || details.AmbiguousTaskStateObserved || details.Running != (plan.runtime == boxstate.RuntimeRunning) || container.ValidateContainerID(details.ID) != nil {
		return nil, errors.New("cannot confirm the runtime of the reviewed team switch")
	}
	target.Run = container.RunOf(details)
	if details.Running && !validChatConnectRun(target.Run) {
		return nil, &container.RunUnknown{Box: cfg.Name, Next: "reviewing the team switch"}
	}
	if err := container.ExpectedRunsFrom(ctx).Check(cfg.Name, details, "reviewing the team switch"); err != nil {
		return nil, err
	}
	return target, nil
}

func writeTeamChangePreview(ctx context.Context, previous, cfg *agentbox.Config, plan boxChangePlan) error {
	if !plan.membership.NeedsRoom {
		return writeTeamBoxPreview(ctx, cfg, false)
	}
	hash, err := enrollmentDeclarationHash(cfg)
	if err != nil {
		return err
	}
	before, err := enrollmentDeclarationHash(previous)
	if err != nil {
		return err
	}
	runtime, err := observeTeamReviewRuntime(ctx, cfg, plan)
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(teamBoxReview{NeedsRoom: true, Box: cfg.Name, Declaration: hash, Previous: before, Runtime: runtime})
}

func checkTeamChangeBinding(ctx context.Context, previous, cfg *agentbox.Config, plan boxChangePlan) error {
	binding := teamBinding(ctx)
	if binding == nil {
		return nil
	}
	before, err := enrollmentDeclarationHash(previous)
	if err != nil {
		return err
	}
	runtime, err := observeTeamReviewRuntime(ctx, cfg, plan)
	if err != nil {
		return err
	}
	if binding.Runtime == nil || *binding.Runtime != *runtime || binding.Previous != before {
		return errors.New("the declaration or container changed after chat setup was approved; review the requested change again")
	}
	return nil
}
