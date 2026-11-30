package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/spf13/cobra"
)

func TestCatalogRetriesOnlyConcurrentChange(t *testing.T) {
	for _, kind := range []string{"once", "twice", "status", "runtime", "cancelled", "deadline", "identity-human", "identity-room", "identity-disk", "regression", "between-identity-human", "between-identity-room", "between-identity-disk", "between-regression", "strict-store", "cancel-during", "revoke", "between-missing"} {
		run := func(t *testing.T) {
			store, inventory, room, cfg := attachObserveFixture(t)
			original := chatObservationSnapshot
			t.Cleanup(func() { chatObservationSnapshot = original })
			reads, calls := 0, 0
			path := filepath.Join(store.Disk, layout.ChatManifest)
			rewrite := func(identity, regress bool) {
				t.Helper()
				r, err := store.ReadManifestSnapshot()
				if err != nil {
					t.Fatal(err)
				}
				if identity {
					switch {
					case strings.HasSuffix(kind, "room"):
						r.ID = managedchat.NewID()
					case strings.HasSuffix(kind, "disk"):
						r.DiskID = managedchat.NewID()
					default:
						r.Human.ID = managedchat.NewID()
					}
				}
				if regress {
					r.Generation--
				} else {
					r.Generation++
				}
				raw, err := json.Marshal(r)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, raw, 0600); err != nil {
					t.Fatal(err)
				}
			}
			chatObservationSnapshot = func(s managedchat.Store) (*managedchat.Room, error) {
				reads++
				if reads == 3 && strings.HasPrefix(kind, "between-") {
					if kind == "between-missing" {
						if err := os.Remove(path); err != nil {
							t.Fatal(err)
						}
					} else {
						rewrite(strings.Contains(kind, "identity"), kind == "between-regression")
					}
				}
				return original(s)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if kind == "cancelled" {
				cancel()
			}
			if kind == "deadline" {
				var stop context.CancelFunc
				ctx, stop = context.WithTimeout(ctx, 20*time.Millisecond)
				defer stop()
			}
			var deadline time.Time
			newBoxStateResolver = attachObserveRuntime(func(c context.Context) ([]container.Container, error) {
				calls++
				d, ok := c.Deadline()
				if !ok || time.Until(d) > chatOptionalObservationTimeout {
					t.Fatal("missing shared one-minute runtime bound")
				}
				if calls == 1 {
					deadline = d
				} else if d != deadline {
					t.Fatal("retry renewed its deadline")
				}
				if kind == "deadline" {
					callerDeadline, _ := ctx.Deadline()
					if d != callerDeadline {
						t.Fatalf("runtime deadline = %v, want caller deadline %v", d, callerDeadline)
					}
					<-c.Done()
				}
				switch kind {
				case "once", "status", "between-identity-human", "between-identity-room", "between-identity-disk", "between-regression", "between-missing":
					if calls > 1 {
						break
					}
					fallthrough
				case "twice", "deadline", "cancel-during":
					current, err := store.ReadManifestSnapshot()
					if err != nil {
						t.Fatal(err)
					}
					if _, err = store.SetHumanNickname("nick"+strings.Repeat("x", calls), current.Generation, inventory); err != nil {
						t.Fatal(err)
					}
				case "identity-human", "identity-room", "identity-disk":
					rewrite(true, false)
				case "regression":
					rewrite(false, true)
				case "revoke":
					if calls == 1 {
						if _, err := store.Revoke(room.Members[0].ID, room.Generation, inventory); err != nil {
							t.Fatal(err)
						}
					}
				}
				if kind == "cancel-during" {
					cancel()
				}
				return []container.Container{{Name: cfg.Name, Status: "Exited (0)"}}, nil
			})
			if kind == "strict-store" {
				if err := os.Chmod(path, 0644); err != nil {
					t.Fatal(err)
				}
			}
			observe := observeManagedChatCatalog
			if kind == "status" {
				observe = observeManagedChatRead
			}
			got, err := observe(ctx, "work", store)
			want := 1
			switch kind {
			case "once", "twice", "revoke":
				want = 2
			case "cancelled", "strict-store":
				want = 0
			}
			if calls != want {
				t.Fatalf("attempts=%d want %d (reads=%d, err=%v)", calls, want, reads, err)
			}
			switch kind {
			case "once":
				if err != nil || got.Room == nil || got.Room.Generation != room.Generation+1 || got.Room.Human.Nickname != "nickx" {
					t.Fatalf("second consistent snapshot: %+v %v", got, err)
				}
			case "revoke":
				if err != nil || got.Room == nil || len(got.Room.Members) != 1 || !got.Room.Members[0].Revoked || got.Room.Generation != room.Generation+1 {
					t.Fatalf("revocation not reflected: %+v %v", got, err)
				}
			case "runtime":
				if err != nil || got.Room == nil || got.Room.Generation != room.Generation {
					t.Fatal(got, err)
				}
			case "deadline":
				if !errors.Is(err, context.DeadlineExceeded) || got.Room != nil {
					t.Fatalf("expired caller published catalog: %+v %v", got, err)
				}
			case "cancelled", "cancel-during":
				if !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
					t.Fatal(err)
				}
			default:
				if err == nil || got.Room != nil {
					t.Fatalf("failure published catalog: %+v %v", got, err)
				}
			}
			if (kind == "twice" || kind == "status") && !errors.Is(err, errChatObservationChanged) {
				t.Fatal("lost concurrent-change classification", err)
			}
			if strings.Contains(kind, "identity") || strings.Contains(kind, "regression") {
				wantReads := 2
				if strings.HasPrefix(kind, "between-") {
					wantReads = 3
				}
				if reads != wantReads {
					t.Fatalf("identity/regression continued observation: reads=%d want=%d", reads, wantReads)
				}
				if errors.Is(err, errChatObservationChanged) {
					t.Fatal("identity or regression was retryable", err)
				}
			}
		}
		t.Run(kind, func(t *testing.T) {
			if kind == "deadline" {
				// The caller's timer advances only when the first inventory
				// attempt waits for it, regardless of work before that wait.
				synctest.Test(t, run)
				return
			}
			run(t)
		})
	}
}

func TestChatObservationExpiresOptionalInventoryWithoutInventingAbsence(t *testing.T) {
	store, inventory, room, _ := attachObserveFixture(t)
	former := managedchat.Box{Name: "former", ID: agentbox.NewIdentity()}
	inventory.Declarations[former.Name] = former.ID
	room, err := store.Enroll(former, room.Generation, inventory)
	if err != nil {
		t.Fatal(err)
	}
	room, err = store.Revoke(room.Members[1].ID, room.Generation, inventory)
	if err != nil {
		t.Fatal(err)
	}
	newBoxStateResolver = attachObserveRuntime(func(ctx context.Context) ([]container.Container, error) {
		<-ctx.Done()
		return nil, nil // even a late empty listing is not evidence of absence
	})
	runtime, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	status, err := observeManagedChatAttempt(t.Context(), runtime, "work", store, &chatObservationBinding{})
	if err != nil || status.Room == nil || status.Room.ID != room.ID || status.ServerReady || status.RuntimeApplied || status.SetupRequired ||
		len(status.Pending) != 1 || status.Pending[0] != "runtime observation deadline reached" {
		t.Fatalf("unavailable inventory became a runtime conclusion: %+v %v", status, err)
	}
	var out bytes.Buffer
	cmd := &cobra.Command{}
	cmd.SetOut(&out)
	if err := writeChatStatus(cmd, status); err != nil {
		t.Fatal(err)
	}
	for _, m := range room.Members {
		kind := "enrolled"
		if m.Revoked {
			kind = "revoked"
		}
		if !strings.Contains(out.String(), m.Name+"  "+m.ID+"  "+kind) {
			t.Fatalf("verified roster row missing: %s", out.String())
		}
	}
}

func TestChatOptionalRuntimeExpiryKeepsServerProof(t *testing.T) {
	store, _, room, member := attachObserveFixture(t)
	proof, err := store.Render(room)
	if err != nil {
		t.Fatal(err)
	}
	control := (&fakeChatControl{
		applied:  proof,
		features: []string{"unix-listeners", "control-reload", "acl-revoke", "server-presence"},
	}).serve(t, store)
	oldServer, oldActive, oldInspect := statusServerControlFn, holderUnitActiveFn, statusInspectFn
	t.Cleanup(func() {
		statusServerControlFn, holderUnitActiveFn, statusInspectFn = oldServer, oldActive, oldInspect
	})
	statusServerControlFn = func(context.Context, *managedchat.Room, *agentbox.Config) (managedchat.Control, *container.Details, error) {
		return control, &container.Details{Running: true}, nil
	}
	server := &agentbox.Config{Name: room.Server.Name, ID: room.Server.ID, Space: "work"}
	boxes := []boxstate.Box{
		{Name: server.Name, Config: server, Declaration: boxstate.DeclarationDeclared, Runtime: boxstate.RuntimeRunning, Container: &container.Container{Name: server.Name}},
		{Name: member.Name, Config: member, Declaration: boxstate.DeclarationDeclared, Runtime: boxstate.RuntimeRunning, Container: &container.Container{Name: member.Name}},
	}
	for _, source := range []string{"holder", "participant"} {
		t.Run(source, func(t *testing.T) {
			optional, expire := context.WithCancel(t.Context())
			defer expire()
			holderUnitActiveFn = func(context.Context, *container.Client, string) bool {
				if source == "holder" {
					expire()
				}
				return true
			}
			statusInspectFn = func(_ *container.Client, ctx context.Context, name string) (*container.Details, error) {
				if name != member.Name || source == "holder" {
					t.Fatalf("unexpected optional participant %s", name)
				}
				expire()
				return nil, ctx.Err()
			}
			got, err := observeManagedChatRoom(optional, "work", store, room, boxes)
			got = finishChatRuntimeObservation(optional, got)
			if err != nil || got.ServerReady != (source == "participant") || got.Server == nil || got.Server.AppliedGeneration != proof.Generation ||
				got.RuntimeApplied || got.SetupRequired || len(got.Members) != 1 || got.Members[0].Bound ||
				!strings.Contains(got.Members[0].Reason, "could not be inspected") {
				t.Fatalf("optional expiry erased proof or invented participant state: %+v %v", got, err)
			}
			pending := strings.Join(got.Pending, "\n")
			if source == "holder" && (!strings.Contains(pending, "holder state unavailable") || strings.Contains(pending, "holder is not active")) {
				t.Fatalf("missing holder proof became an inactive holder: %s", pending)
			}
		})
	}
}

func TestCatalogAuthorityFailureDoesNotObserveOrRetry(t *testing.T) {
	store, _, _, _ := attachObserveFixture(t)
	original := chatObservationSnapshot
	t.Cleanup(func() { chatObservationSnapshot = original })
	reads := 0
	chatObservationSnapshot = func(s managedchat.Store) (*managedchat.Room, error) { reads++; return original(s) }
	ctx := withControllerPrincipal(t.Context(), controller.Principal{Box: "coder"}) // invalid incarnation
	got, err := observeManagedChatCatalog(ctx, "work", store)
	if err == nil || got.Room != nil || reads != 0 {
		t.Fatalf("authority failure reached observation: reads=%d, result=%+v err=%v", reads, got, err)
	}
}
