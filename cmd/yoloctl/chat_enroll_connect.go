package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/logging"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/spf13/cobra"
)

type chatControllerCaller func(context.Context, *cobra.Command, string, any, any) error

type chatEnrollConnectResult struct {
	Enrollment      managedchat.Status         `json:"enrollment"`
	Connection      *chatParticipationResult   `json:"connection,omitempty"`
	ConnectionError string                     `json:"connection_error,omitempty"`
	Invitations     *chatEnrollmentInvitations `json:"invitations,omitempty"`
}

// This is an ordered convenience workflow over existing typed operations.
// Enrollment and connection retain independent receipts and are never replayed.
//
//nolint:staticcheck // ST1005: the approved enrollment notices are complete sentences.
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
	input := chatRuntimeRequest{Box: box, Generation: generation, Connect: connect}
	if !connect {
		var status managedchat.Status
		if err := call(cmd.Context(), cmd, "chat.enroll", input, &status); err != nil {
			return err
		}
		return writeChatStatus(cmd, status)
	}
	space, err := enrollmentCommandSpace(cmd)
	if err != nil {
		return err
	}
	var reply chatEnrollmentReply
	if err := call(cmd.Context(), cmd, "chat.enroll", input, &reply); err != nil {
		return err
	}
	return finishChatEnrollmentConnect(cmd, box, client, space, reply, call)
}

//nolint:staticcheck // ST1005: the approved enrollment notices are complete sentences.
func finishChatEnrollmentConnect(cmd *cobra.Command, box, client, space string, reply chatEnrollmentReply, call chatControllerCaller) error {
	participation := chatParticipationRequest{Box: box, Client: client}
	target := reply.Target
	if target.Space != space || !target.matchesMembership(reply.Status.Room, box) {
		return fmt.Errorf("The enrollment reply did not identify the member and target for box %s. No connection was requested.", box)
	}
	participation.Expected = &target
	var connection chatParticipationResult
	var connectErr error
	if reply.StateChanged {
		connectErr = enrollmentTargetChanged(box)
	} else if target.State != boxstate.RuntimeRunning {
		advice := chatEnrolledStartAdvice(space, box)
		if client != defaultChatClient {
			advice += fmt.Sprintf(" Once the box is running, run yoloctl chat connect %s --client %s --space %s.", box, client, space)
		}
		connectErr = errors.New(advice)
	} else {
		connectErr = call(cmd.Context(), cmd, "chat.connect", participation, &connection)
		var changed chatEnrollmentTargetChanged
		if cliUncertain(connectErr) {
			connectErr = fmt.Errorf("Box %s is enrolled. No connection reply arrived for client %s. %w", box, client, connectErr)
		} else if connectErr != nil && !errors.As(connectErr, &changed) && connectErr.Error() != (chatEnrollmentTargetChanged{box}).Error() {
			connectErr = fmt.Errorf("Box %s is enrolled. Client %s could not connect. %w", box, client, connectErr)
		} else if connectErr == nil && (connection.Box != box || connection.BoxID != target.BoxID ||
			connection.RoomID != target.RoomID || connection.MemberID != target.MemberID ||
			connection.Client != client || connection.Action != "connect") {
			connectErr = fmt.Errorf("Box %s is enrolled. No connection reply arrived for client %s. The reply did not identify the requested client and membership.", box, client)
		}
	}
	result := chatEnrollConnectResult{Enrollment: reply.Status, Invitations: reply.Invitations}
	if connectErr != nil {
		result.ConnectionError = connectErr.Error()
	} else {
		result.Connection = &connection
	}
	jsonOutput, _ := cmd.Flags().GetBool("json")
	var outputErr error
	if jsonOutput {
		outputErr = json.NewEncoder(cmd.OutOrStdout()).Encode(result)
	} else {
		outputErr = errors.Join(writeChatStatus(cmd, reply.Status), printEnrollmentInvitations(cmd.OutOrStdout(), box, reply.Target.MemberID, reply.Invitations, false))
		if outputErr == nil && connectErr == nil {
			cliInfo(logging.Chat, "Connect acknowledged for client %q in box %q; wake listening remains the agent's responsibility.", connection.Client, connection.Box)
		}
	}
	return errors.Join(connectErr, outputErr)
}

func enrollmentCommandSpace(cmd *cobra.Command) (string, error) {
	if trigger := currentTriggerClient(cmd.Context()); trigger != nil {
		target, err := trigger.target(cmd)
		return target.Space, err
	}
	if !cmd.Flags().Changed("space") {
		operator, err := loadOperatorClient()
		if err != nil {
			return "", err
		}
		if operator != nil {
			return operator.Space, nil
		}
	}
	return selectedSpace(cmd)
}
