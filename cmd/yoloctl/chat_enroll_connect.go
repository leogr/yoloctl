package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/logging"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"github.com/spf13/cobra"
)

type chatControllerCaller func(context.Context, *cobra.Command, string, any, any) error

type chatEnrollmentRequest struct {
	chatRuntimeRequest
	ExplicitConnect bool `json:"explicit_connect,omitempty"`
}

type chatEnrollmentResponse struct {
	managedchat.Status
	SessionTarget *chatEnrollmentSessionTarget `json:"session_target,omitempty"`
}

// The target limits the later requests to the allocation this enrollment
// made. Each request still needs its ordinary controller authorization.
type chatEnrollmentSessionTarget struct {
	Space    string        `json:"space"`
	DiskID   string        `json:"disk_id"`
	RoomID   string        `json:"room_id"`
	MemberID string        `json:"member_id"`
	BoxID    string        `json:"box_id"`
	Box      string        `json:"box"`
	Run      container.Run `json:"run"`
}

const enrollmentSessionFlag = "if-enrollment-run"

type enrollmentSessionKey struct{}

func validEnrollmentRun(run container.Run) bool {
	return container.ValidateContainerID(run.ID) == nil && run.StartedAt != "" && run.PID > 0
}

func (t chatEnrollmentSessionTarget) matchesMembership(r *managedchat.Room, box string) bool {
	if t.Box != box || r == nil || t.DiskID != r.DiskID || t.RoomID != r.ID ||
		t.Box == r.Server.Name || !validEnrollmentRun(t.Run) {
		return false
	}
	for _, m := range r.Members {
		if !m.Revoked && m.Name == t.Box && m.ID != "" && m.ID == t.MemberID && m.BoxID != "" && m.BoxID == t.BoxID {
			return true
		}
	}
	return false
}

func (t chatEnrollmentSessionTarget) matchesWorker(space string, room *managedchat.Room, cfg *agentbox.Config) bool {
	native := spaceenv.Current()
	return native != nil && t.Space == space && native.Space == space && t.DiskID != "" && native.DiskID == t.DiskID &&
		cfg != nil && cfg.HasAgent() && cfg.ID == t.BoxID && room != nil && room.Prepared && room.RuntimeEnabled && t.matchesMembership(room, cfg.Name)
}

func enrollmentTargetChanged(box string) error {
	message := fmt.Sprintf("Box %s or its chat membership changed after enrollment. No further action was taken on that box.", box)
	return asUserError(errors.New(message))
}

// Install the allocation before inspecting it and keep it through the effect.
func withEnrollmentRun(ctx context.Context, target chatEnrollmentSessionTarget) context.Context {
	ctx = container.WithExpectedRuns(ctx)
	container.ExpectedRunsFrom(ctx).Expect(target.Box, target.Run)
	return context.WithValue(ctx, enrollmentSessionKey{}, target)
}

func startBoundEnrollmentSession(cmd *cobra.Command, space, box, raw string, noAttach, noAutoupdate, newSession bool) error {
	ctx := cmd.Context()
	var target chatEnrollmentSessionTarget
	if !spaceOperationHeld(ctx) || !noAttach || !noAutoupdate || newSession ||
		decodeBoundedJSON(strings.NewReader(raw), &target, 4096) != nil || target.Box != box {
		return asUserError(errors.New("invalid detached enrollment session binding"))
	}
	lock, err := lockSessionBoxFn(space, box)
	if err != nil {
		return err
	}
	defer lock.Release()
	store, err := nativeChatStoreFn()
	if err != nil {
		return err
	}
	room, err := store.Load()
	if errors.Is(err, os.ErrNotExist) {
		return enrollmentTargetChanged(box)
	}
	if err != nil {
		return err
	}
	if err := agentbox.CheckChatMigration(store, room); err != nil {
		return err
	}
	cfg, err := agentbox.Load(space, box)
	if errors.Is(err, os.ErrNotExist) {
		return enrollmentTargetChanged(box)
	}
	if err != nil {
		return err
	}
	if !target.matchesWorker(space, room, cfg) {
		return enrollmentTargetChanged(box)
	}
	ctx = withEnrollmentRun(ctx, target)
	if _, err := inspectSessionRun(ctx, container.New(space), box, "the enrollment session start"); err != nil {
		var stopped *container.StoppedDuringOperation
		if errors.As(err, &stopped) {
			return enrollmentTargetChanged(box)
		}
		return err
	}
	lock.Release()
	return startDetachedAgent(ctx, cfg, cmd.ErrOrStderr(), true, false, false)
}

var startEnrolledAgentFn = startEnrolledAgent

func startEnrolledAgent(ctx context.Context, cmd *cobra.Command, binding chatEnrollmentSessionTarget) error {
	target, err := selectControllerTarget(ctx, cmd)
	if err != nil {
		return err
	}
	if target.Space != binding.Space || target.DiskID != "" && target.DiskID != binding.DiskID {
		return enrollmentTargetChanged(binding.Box)
	}
	raw, err := json.Marshal(binding)
	if err != nil {
		return err
	}
	flags := map[string][]string{"no-attach": {"true"}, "no-autoupdate": {"true"}, enrollmentSessionFlag: {string(raw)}}
	req := controller.Request{ID: rand.Text(), Method: "box.start", Space: target.Space, Args: []string{binding.Box}, Dash: -1, Flags: flags}
	return target.Call(ctx, req, controller.ClientIO{Out: io.Discard, Err: cmd.ErrOrStderr()})
}

type chatEnrollConnectResult struct {
	Enrollment      managedchat.Status       `json:"enrollment"`
	Connection      *chatParticipationResult `json:"connection,omitempty"`
	ConnectionError string                   `json:"connection_error,omitempty"`
}

// This is an ordered convenience workflow over existing typed operations.
// Enrollment and connection retain independent receipts and are never replayed.
func runChatEnrollCommand(cmd *cobra.Command, box string, call chatControllerCaller) error {
	connect, _ := cmd.Flags().GetBool("connect")
	client, _ := cmd.Flags().GetString("client")
	if !connect && cmd.Flags().Changed("client") {
		return errors.New("--client requires --connect")
	}
	participation := chatParticipationRequest{Box: box, Client: client}
	if connect {
		if err := validateChatParticipationRequest(participation); err != nil {
			return err
		}
	}
	generation, _ := cmd.Flags().GetUint64("generation")
	recreate, _ := cmd.Flags().GetBool("recreate")
	input := chatEnrollmentRequest{chatRuntimeRequest: chatRuntimeRequest{Box: box, Generation: generation, Recreate: recreate}, ExplicitConnect: connect}
	var enrollment chatEnrollmentResponse
	if err := call(cmd.Context(), cmd, "chat.enroll", input, &enrollment); err != nil {
		return err // A lost or failed enrollment reply must never trigger connect.
	}
	status := enrollment.Status
	if !connect {
		return writeChatStatus(cmd, status)
	}
	if !chatEnrollmentAcknowledged(status, box) {
		message := fmt.Sprintf("The enrollment reply did not identify an active member for box %s. No connection or session was requested.", box)
		return errors.New(message)
	}
	if target := enrollment.SessionTarget; target != nil {
		if !recreate || !target.matchesMembership(status.Room, box) {
			return enrollmentTargetChanged(box)
		}
		participation.SessionTarget = target
	}
	var connection chatParticipationResult
	connectErr := call(cmd.Context(), cmd, "chat.connect", participation, &connection)
	result := chatEnrollConnectResult{Enrollment: status}
	if connectErr != nil {
		prefix := "The connection to client %s failed before the session request."
		if cliUncertain(connectErr) {
			prefix = "No connection reply arrived for client %s. No session was requested."
		}
		message := fmt.Sprintf("Box %s is enrolled. %s", box, fmt.Sprintf(prefix, client))
		connectErr = fmt.Errorf("%s %w", message, connectErr)
		result.ConnectionError = connectErr.Error()
		if controller.OutcomeRendered(connectErr) {
			cliWarn(logging.Chat, "%s", connectErr)
		}
	} else if target := enrollment.SessionTarget; target != nil && (connection.Box != box || connection.Client != client ||
		connection.Action != "connect" || connection.RoomID != target.RoomID || connection.MemberID != target.MemberID || connection.BoxID != target.BoxID) {
		connectErr = enrollmentTargetChanged(box)
		result.ConnectionError = connectErr.Error()
	} else {
		result.Connection = &connection
	}
	jsonOutput, _ := cmd.Flags().GetBool("json")
	var outputErr error
	if jsonOutput {
		outputErr = json.NewEncoder(cmd.OutOrStdout()).Encode(result)
	} else {
		outputErr = writeChatStatus(cmd, status)
		if outputErr == nil && connectErr == nil {
			cliInfo(logging.Chat, "Connect acknowledged for client %q in box %q; wake listening remains the agent's responsibility.", connection.Client, connection.Box)
		}
	}
	if connectErr != nil {
		return errors.Join(connectErr, outputErr)
	}
	if target := enrollment.SessionTarget; target != nil {
		return errors.Join(startEnrolledAgentFn(cmd.Context(), cmd, *target), outputErr)
	}
	return outputErr
}

func chatEnrollmentAcknowledged(status managedchat.Status, box string) bool {
	if status.Room != nil {
		for _, member := range status.Room.Members {
			if member.Name == box && !member.Revoked && member.ID != "" && member.BoxID != "" {
				return true
			}
		}
	}
	return false
}
