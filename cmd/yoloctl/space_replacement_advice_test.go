package main

import (
	"context"
	"errors"
	"io"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/lima"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	vmhost "github.com/leogr/yoloctl/internal/vm"
)

var errNewVM = errors.New("the new VM can't be made")

// brokenNewVM fails at one step of making the new VM, until fails is empty.
type brokenNewVM struct {
	controllerDeploymentVM
	fails *string
}

func (v brokenNewVM) CreateWithSpec(ctx context.Context, space string, spec vmhost.Spec) error {
	if *v.fails == "create" {
		return errNewVM
	}
	return v.controllerDeploymentVM.CreateWithSpec(ctx, space, spec)
}

func (v brokenNewVM) Start(ctx context.Context, space string) error {
	if *v.fails == "boot" {
		return errNewVM
	}
	return v.controllerDeploymentVM.Start(ctx, space)
}

var namedSpaceCommand = regexp.MustCompile(`space ([a-z]+) fixture((?: --[a-z-]+)*)`)

// The old VM is gone and the new one failed before this build was selected. The
// commands that the message names, in their order, give the space its new VM.
func TestAFailedVMReplacementNamesCommandsThatWork(t *testing.T) {
	for _, tc := range []struct {
		action []string
		named  string
	}{
		{[]string{"upgrade", "fixture"}, "yoloctl space start fixture --update-controller, then yoloctl space upgrade fixture again"},
		{[]string{"recreate", "fixture", "--force"}, "yoloctl space start fixture --update-controller"},
	} {
		for step, status := range map[string]string{"create": "", "boot": "Stopped", "install": "Running"} {
			t.Run(tc.action[0]+"/"+step, func(t *testing.T) {
				s := newOldPlacesSpace(t, "lima", "Running")
				fails, program := step, true // program: the VM has a controller program
				working, install, look := newDeploymentVM, installControllerBinary, readRetainedChatInventory
				newDeploymentVM = func() controllerDeploymentVM { return brokenNewVM{working(), &fails} }
				spaceDestroyDelete = func(_ context.Context, space string, _ bool) error {
					path, err := lima.InstanceConfigPath(space)
					if err == nil {
						err = os.Remove(path)
					}
					program = false
					return errors.Join(err, s.removeVM())
				}
				installControllerBinary = func(ctx context.Context, space string) error {
					if fails == "install" {
						return errNewVM
					}
					program = true
					return install(ctx, space)
				}
				noProgram := errors.New("exit status 127")
				deployControllerInfrastructure = func(context.Context, string, string, any, io.Writer, io.Writer) error {
					if !program {
						return noProgram
					}
					return nil
				}
				readRetainedChatInventory = func(ctx context.Context, r *retainedChatReader, boot *spaceconfig.Bootstrap, participants bool, plan chatDataUpgradePlan, errw io.Writer) (chatUpgradeInventory, error) {
					if !program {
						return chatUpgradeInventory{}, noProgram
					}
					return look(ctx, r, boot, participants, plan, errw)
				}

				failure := s.run("y\n", tc.action...)
				if !errors.Is(failure, errNewVM) || program || s.status != status || s.selected() != "old-controller" {
					t.Fatalf("not the state to test: %v\n%q, VM %q, build %s\n%s", failure, s.events, s.status, s.selected(), s.said())
				}
				// The message names commands that work, in their order.
				fails = ""
				for _, command := range namedSpaceCommand.FindAllStringSubmatch(failure.Error(), -1) {
					args := append([]string{command[1], "fixture"}, strings.Fields(command[2])...)
					if err := s.run("", args...); err != nil {
						t.Fatalf("the person reads\n%v\nand yoloctl %s says\n%v", failure, command[0], err)
					}
				}
				if !program || s.status != "Running" || s.selected() == "old-controller" {
					t.Errorf("after the named commands: VM %q, build %s\n%s", s.status, s.selected(), s.said())
				}
				if want := "VM replacement failed. The data disk was kept. Run " + tc.named + ". Cause: "; !strings.HasPrefix(failure.Error(), want) {
					t.Errorf("the person reads\n%v\nwant\n%s...", failure, want)
				}
			})
		}
	}
}
