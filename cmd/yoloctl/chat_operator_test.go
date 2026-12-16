package main

import (
	"io"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/spf13/cobra"
)

func TestChatOperatorRegistryAndPrincipalScope(t *testing.T) {
	for method, operation := range controllerOperations {
		if strings.HasPrefix(method, "chat.") && operation.BoxAllowed != operatorChatMethod(method) {
			t.Fatal("frontend and server chat authority differ", method)
		}
	}
	for _, method := range []string{"chat.ensure", "chat.status", "chat.enroll", "chat.revoke", "chat.connect", "chat.disconnect"} {
		req := controller.Request{ID: "0123456789abcdef", Method: method, Space: "work"}
		for _, principal := range []controller.Principal{{Box: "caller", Incarnation: "live"}, {}} {
			if err := controller.Authorize(principal, req, "work", controllerOperations); err != nil {
				t.Fatal(method, err)
			}
		}
		for _, principal := range []controller.Principal{{Box: "caller"}, {Box: "caller", Incarnation: "live"}} {
			bad := req
			if principal.Incarnation != "" {
				bad.Space = "elsewhere"
			}
			if controller.Authorize(principal, bad, "work", controllerOperations) == nil {
				t.Fatal("invalid principal or foreign scope accepted", method)
			}
		}
	}
	for _, method := range []string{"chat.stream", "chat.nickname", "chat.attach-target", "chat.state.get", "chat.state.ensure", "chat.state.enroll", "chat.state.revoke", "chat.future-admin"} {
		if operatorChatMethod(method) {
			t.Fatal("implicit human or future authority", method)
		}
		req := controller.Request{ID: "0123456789abcdef", Method: method, Space: "work"}
		if controller.Authorize(controller.Principal{Box: "caller", Incarnation: "live"}, req, "work", controllerOperations) == nil {
			t.Fatal("human or recovery operation reached by operator", method)
		}
	}
}

func TestChatOperatorFrontendUsesExplicitMethodsAndCurrentSpace(t *testing.T) {
	stubOperatorClient(t, &controller.OperatorClient{Space: "work", Generation: "current"})
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	for _, args := range [][]string{{"ensure"}, {"status"}, {"enroll", "peer"}, {"revoke", managedchat.NewID()}, {"connect", "peer"}, {"disconnect", "peer"}} {
		root := &cobra.Command{Use: "yoloctl"}
		chat := newChatCmd()
		root.AddCommand(chat)
		cmd, _, err := root.Find(append([]string{"chat"}, args...))
		if err != nil {
			t.Fatal(err)
		}
		called := false
		cmd.RunE = func(*cobra.Command, []string) error { called = true; return nil }
		guardOperatorCommands(root)
		root.SetArgs(append([]string{"chat"}, args...))
		if err := root.ExecuteContext(t.Context()); err != nil || !called {
			t.Fatal(args, called, err)
		}
		if err := cmd.Flags().Set("space", "elsewhere"); err != nil {
			t.Fatal(err)
		}
		if _, err := selectControllerTarget(t.Context(), cmd); err == nil {
			t.Fatal("foreign chat space accepted", args)
		}
	}
	root := newClientRootCmd()
	root.SetOut(io.Discard)
	root.SetErr(io.Discard)
	root.SetArgs([]string{"chat"})
	if err := root.ExecuteContext(t.Context()); err == nil || !strings.Contains(err.Error(), "human identity") {
		t.Fatal("operator opened human view", err)
	}
}

func TestOperatorCanChangeOwnChatMembershipInPlace(t *testing.T) {
	principal := controller.Principal{Box: "self", Incarnation: "live"}
	for method, request := range map[string]chatRuntimeRequest{
		"chat.enroll": {Box: "self", Connect: true},
		"chat.revoke": {MemberID: "self"},
	} {
		if err := validateOperatorChatRuntime(principal, method, request, nil); err != nil {
			t.Fatal(method, err)
		}
	}
}
