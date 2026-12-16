package main

import (
	"errors"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
)

func TestEnrolledConnectChecksExactRun(t *testing.T) {
	reply := enrollConnectReply("work")
	target := reply.Target
	fromEngine := &container.Details{ID: target.Run.ID, StartedAt: target.Run.StartedAt,
		PID: target.Run.PID, Running: true}
	if err := checkEnrolledConnectRun(target, fromEngine, nil); err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*container.Details){
		func(d *container.Details) { d.ID = strings.Repeat("b", 64) },
		func(d *container.Details) { d.StartedAt = "2026-12-15T12:01:00Z" },
		func(d *container.Details) { d.PID++ },
		func(d *container.Details) { d.Running = false },
	} {
		later := *fromEngine
		change(&later)
		var changed chatEnrollmentTargetChanged
		if err := checkEnrolledConnectRun(target, &later, nil); !errors.As(err, &changed) {
			t.Fatalf("changed runtime reached connect: %+v, %v", later, err)
		}
	}
	unknown := errors.New("inspection refused")
	if err := checkEnrolledConnectRun(target, nil, unknown); !errors.Is(err, unknown) {
		t.Fatal("inspection failure lost its cause", err)
	}
}

func TestChatEnrollmentFinalStateCannotRetargetAnAbsentBox(t *testing.T) {
	reply := enrollConnectReply("work")
	target := reply.Target
	target.State = boxstate.RuntimeMissing
	target.Run = container.Run{}
	box := boxstate.Box{Name: target.Box, Runtime: boxstate.RuntimeMissing,
		Config: &agentbox.Config{Name: target.Box, ID: target.BoxID}}
	if !chatEnrollmentStateMatches(target, []boxstate.Box{box}) {
		t.Fatal("an unchanged absent enrollment target did not match")
	}
	box.Runtime = boxstate.RuntimeRunning
	box.Container = &container.Container{ID: reply.Target.Run.ID}
	if chatEnrollmentStateMatches(target, []boxstate.Box{box}) {
		t.Fatal("new running container matched an absent enrollment target")
	}
}
