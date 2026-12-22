package main

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/controller"
	vmhost "github.com/leogr/yoloctl/internal/vm"
	"github.com/spf13/cobra"
)

// Image commands ask permission under the space lock, like every other
// command. Permission reserves the whole image store, and every box command
// reads it: asked while waiting for the lock, it waits for the lock holder,
// whose own gate waits for that reservation. This covers prune and the
// prepared passes of pull and refresh.

type imageGateMethodKey struct{}

type imageGateCase struct {
	method   string
	args     []string
	prepared bool // the pass of pull or refresh that publishes prepared images
}

var imageGateCases = []imageGateCase{
	{"image.prune", []string{"image", "prune", "--space", "work"}, false},
	{"image.pull", []string{"image", "pull", "ubuntu:24.04", "--space", "work"}, true},
	{"image.refresh", []string{"image", "refresh", "--space", "work"}, true},
}

// imageGateServer is the real controller server and command wrapper with the
// production registrations of the given methods. Each leaf records that it
// ran; a pull or refresh leaf for a cold pass reports a miss as the worker's
// image preparation does, without calling the deferred gate.
type imageGateServer struct {
	server  *controller.Server
	mu      sync.Mutex
	effects []string // leaves that ran, by request ID
	events  []string // "lock ID" and "permit ID" in order
}

func newImageGateServer(t *testing.T, methods []string, args map[string][]string, prepared map[string]bool, lock func(context.Context, string) (func(), error)) *imageGateServer {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	previousSync, previousResolver, previousLock := syncNativeChatRolesFn, newBoxStateResolver, acquireSpaceOperationLockFn
	t.Cleanup(func() {
		syncNativeChatRolesFn, newBoxStateResolver, acquireSpaceOperationLockFn = previousSync, previousResolver, previousLock
	})
	syncNativeChatRolesFn = func(context.Context, string) error { return nil }
	newBoxStateResolver = func() boxstate.Resolver {
		return boxstate.Resolver{ListSpaces: func(context.Context) ([]vmhost.Instance, error) {
			return nil, errors.New("no runtime inventory in this test")
		}}
	}
	g := &imageGateServer{}
	acquireSpaceOperationLockFn = func(ctx context.Context, space string) (func(), error) {
		unlock, err := lock(ctx, space)
		if err == nil {
			id, _ := ctx.Value(imageGateMethodKey{}).(string)
			g.record(&g.events, "lock "+id)
		}
		return unlock, err
	}
	operations := map[string]controller.Operation{}
	for _, method := range methods {
		operation := controllerOperations[method]
		if operation.Footprint == 0 || !operation.EffectGated {
			t.Fatalf("control: the production registration of %s is missing", method)
		}
		operations[method] = operation
	}
	hello := controller.Hello{Protocol: controller.ProtocolVersion, Bundle: "fixture", Space: "work", Generation: "generation"}
	g.server = &controller.Server{Hello: hello, Receipts: controller.Receipts{Dir: t.TempDir()},
		DiskID: "0123456789abcdef0123456789abcdef", Operations: operations}
	g.server.Execute = func(run context.Context, _ controller.Principal, req controller.Request, streams controller.Streams) (int, error) {
		root := &cobra.Command{Use: "yoloctl", SilenceUsage: true, SilenceErrors: true}
		groups := map[string]*cobra.Command{}
		for _, words := range [][]string{{"image", "prune"}, {"image", "pull"}, {"image", "refresh"}, {"box", "restart"}} {
			group := groups[words[0]]
			if group == nil {
				group = &cobra.Command{Use: words[0]}
				groups[words[0]] = group
				root.AddCommand(group)
			}
			leaf := &cobra.Command{Use: words[1], RunE: func(cmd *cobra.Command, _ []string) error {
				if state, ok := cmd.Context().Value(warmKey{}).(*imageWarmState); ok && len(state.entries) == 0 {
					return &imageWarmNeeded{} // a cold miss: nothing is published
				}
				g.record(&g.effects, req.ID)
				return nil
			}}
			leaf.Flags().String("space", "work", "")
			leaf.Flags().Bool(newSessionFlag, false, "")
			group.AddCommand(leaf)
		}
		registerSpaceOperations(root)
		ctx := context.WithValue(run, controllerRequestKey{}, req.ID)
		ctx = context.WithValue(ctx, imageGateMethodKey{}, req.ID)
		ctx = controller.WithEffectGate(ctx, func(ctx context.Context, intent controller.EffectIntent) error {
			g.record(&g.events, "permit "+req.ID)
			return streams.BeginEffects(ctx, intent)
		})
		if p, ok := prepared[req.ID]; ok {
			state := &imageWarmState{entries: map[string]warmImage{}}
			if p {
				state.entries["ubuntu:24.04"] = warmImage{}
			}
			ctx = context.WithValue(ctx, warmKey{}, state)
		}
		root.SetArgs(args[req.ID])
		err := root.ExecuteContext(ctx)
		return classifyError(err), err
	}
	return g
}

func (g *imageGateServer) record(list *[]string, value string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	*list = append(*list, value)
}

func (g *imageGateServer) snapshot() (effects, events []string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return slices.Clone(g.effects), slices.Clone(g.events)
}

func imageGateCall(ctx context.Context, g *imageGateServer, method, id string) error {
	req := controller.Request{ID: id, Method: method, Space: "work", Dash: -1}
	return callChatImageFixture(ctx, ctx, g.server, req, nil)
}

// A box command holds the space lock and has not asked permission yet when
// the image command arrives, as when it won the lock from a third command
// that just ended. Both must finish. A second box command in the same place
// is the control.
func TestImageCommandsAndALockHolderBothFinish(t *testing.T) {
	cases := append([]imageGateCase{{"box.restart", []string{"box", "restart", "other", "--space", "work"}, false}}, imageGateCases...)
	for _, tc := range cases {
		t.Run(tc.method, func(t *testing.T) {
			const holderID, secondID = "holder-0123456789abcdef", "second-0123456789abcdef"
			lock := make(chan struct{}, 1) // the space lock
			holderHasLock, secondAtLock := make(chan struct{}), make(chan struct{})
			var once sync.Once
			acquire := func(ctx context.Context, _ string) (func(), error) {
				id, _ := ctx.Value(imageGateMethodKey{}).(string)
				if id == secondID {
					once.Do(func() { close(secondAtLock) })
				}
				select {
				case lock <- struct{}{}:
				case <-ctx.Done():
					return nil, ctx.Err()
				}
				if id == holderID {
					close(holderHasLock)
					select {
					case <-secondAtLock: // the second command now waits in line for this lock
					case <-ctx.Done():
						<-lock
						return nil, ctx.Err()
					}
				}
				return func() { <-lock }, nil
			}
			args := map[string][]string{holderID: {"box", "restart", "coder", "--space", "work"}, secondID: tc.args}
			prepared := map[string]bool{}
			if tc.prepared {
				prepared[secondID] = true
			}
			g := newImageGateServer(t, []string{"box.restart", tc.method}, args, prepared, acquire)

			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			type result struct {
				method string
				err    error
			}
			results := make(chan result, 2)
			go func() { results <- result{"box.restart", imageGateCall(ctx, g, "box.restart", holderID)} }()
			select {
			case <-holderHasLock:
			case <-ctx.Done():
				t.Fatal("control: the box command never took the lock")
			}
			go func() { results <- result{tc.method, imageGateCall(ctx, g, tc.method, secondID)} }()
			for range 2 {
				if r := <-results; r.err != nil {
					effects, events := g.snapshot()
					t.Fatalf("%s did not finish within 20s beside the other command (finished: %v, events: %v): %v", r.method, effects, events, r.err)
				}
			}
			if effects, _ := g.snapshot(); len(effects) != 2 {
				t.Fatalf("both commands must run: %v", effects)
			}
		})
	}
}

// Without contention: an image command is permitted once, after it holds the
// lock and before its effects. The cold pass of pull and refresh, which only
// reports what to prepare, receives no permission.
func TestImageCommandsArePermittedOnceUnderTheLock(t *testing.T) {
	for _, tc := range imageGateCases {
		passes := []bool{false}
		if tc.prepared {
			passes = []bool{false, true}
		}
		for _, prepared := range passes {
			name := tc.method
			if tc.prepared {
				name += map[bool]string{false: " cold", true: " prepared"}[prepared]
			}
			t.Run(name, func(t *testing.T) {
				const id = "image-0123456789abcdef"
				lock := make(chan struct{}, 1)
				acquire := func(ctx context.Context, _ string) (func(), error) {
					select {
					case lock <- struct{}{}:
						return func() { <-lock }, nil
					case <-ctx.Done():
						return nil, ctx.Err()
					}
				}
				warm := map[string]bool{}
				if tc.prepared {
					warm[id] = prepared
				}
				g := newImageGateServer(t, []string{tc.method}, map[string][]string{id: tc.args}, warm, acquire)
				err := imageGateCall(t.Context(), g, tc.method, id)
				effects, events := g.snapshot()
				cold := tc.prepared && !prepared
				switch {
				case cold:
					if err == nil {
						t.Fatal("the cold pass must report a miss")
					}
					if !slices.Equal(events, []string{"lock " + id}) || len(effects) != 0 {
						t.Fatalf("cold pass: events %v, effects %v", events, effects)
					}
				default:
					if err != nil {
						t.Fatal(err)
					}
					if !slices.Equal(events, []string{"lock " + id, "permit " + id}) || !slices.Equal(effects, []string{id}) {
						t.Fatalf("events %v, effects %v: want the lock, then one permission, then the effects", events, effects)
					}
				}
			})
		}
	}
}
