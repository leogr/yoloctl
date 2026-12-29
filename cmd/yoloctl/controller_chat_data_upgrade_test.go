package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/account"
	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentboximage"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/leogr/yoloctl/internal/spaceenv"
)

func TestChatDataUpgradeFailsPreviewBeforeMovingAnyProjection(t *testing.T) {
	cfg := &agentbox.Config{Name: "writer"}
	conflict := errors.New("retained requirements are occupied")
	ctx := controller.WithEffectGate(t.Context(), func(context.Context, controller.EffectIntent) error { return nil })
	err := applyChatDataUpgrade(ctx, nil, []*agentbox.Config{cfg}, controller.EffectIntent{}, func(observed *agentbox.Config) error {
		if observed != cfg {
			t.Fatalf("preview received another declaration: %+v", observed)
		}
		return conflict
	}, func() error {
		t.Fatal("a replacement preflight failure allowed mutation")
		return nil
	})
	if !errors.Is(err, conflict) {
		t.Fatalf("preview failure was lost: %v", err)
	}
}

func TestChatDataUpgradeRefusedAdmissionDoesNotInstallPrograms(t *testing.T) {
	refused := errors.New("replacement admission refused")
	admissions := 0
	ctx := controller.WithEffectGate(t.Context(), func(context.Context, controller.EffectIntent) error {
		admissions++
		return refused
	})
	err := applyChatDataUpgrade(ctx, nil, []*agentbox.Config{{Name: "writer"}}, controller.EffectIntent{}, func(*agentbox.Config) error {
		t.Fatal("refused admission reached installer-capable qualification")
		return nil
	}, func() error {
		t.Fatal("refused admission reached retirement or migration")
		return nil
	})
	if !errors.Is(err, refused) || admissions != 1 {
		t.Fatalf("admission = %d, error = %v", admissions, err)
	}
}

func TestChatDataUpgradePreparesAllReplacementImagesBeforeEffects(t *testing.T) {
	const env = "YOLOCTL_TEST_CHAT_DATA_UPGRADE_IMAGES"
	if os.Getenv(env) != "1" {
		child := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestChatDataUpgradePreparesAllReplacementImagesBeforeEffects$", "-test.v")
		child.Env = append(os.Environ(), env+"=1")
		if out, err := child.CombinedOutput(); err != nil {
			t.Fatalf("native chat data upgrade fixture: %v\n%s", err, out)
		}
		return
	}

	store, _ := roomRuntimeFixture(t)
	work := t.TempDir()
	if err := spaceenv.Configure(spaceenv.Context{
		Schema: 1, Space: "work", DiskID: store.DiskID, DiskUUID: "fixture", DiskMount: store.Disk,
		ConfigDir: filepath.Join(store.Disk, "config"), CatalogDir: spaceenv.CatalogRoot,
		HostConfigRoot: filepath.Join(store.Disk, "host"), UID: 1000, GID: 1000,
		Bundle: "fixture", Generation: "fixture", Mounts: []spaceenv.Mount{{Source: work, Writable: true}},
	}); err != nil {
		t.Fatal(err)
	}
	spaceenv.UseCatalogSnapshot(filepath.Join(store.Disk, "catalogs"))
	if err := (&spaceconfig.Config{
		Name: "work", DefaultAccount: "personal", AccountDiskID: store.DiskID, AccountDiskUUID: "fixture",
		DefaultWorkdir: work, Mounts: []spaceconfig.Mount{{Source: work, Writable: true}},
	}).Save(); err != nil {
		t.Fatal(err)
	}
	if err := account.New("work", "personal").Save(); err != nil {
		t.Fatal(err)
	}

	// Start with an unchanged, already-present shared base. Each enrolled
	// agent needs its own cold composed image.
	for _, agents := range [][]string{{"claude", "codex"}, {"claude", "codex", "pi"}} {
		t.Run(strings.Join(agents, "-"), func(t *testing.T) {
			f := newNativeWorkerImageFixture(t)
			f.state.enabled, f.state.imagesEnabled = true, true
			f.missing, f.allowBuild = true, true
			var replacements []*agentbox.Config
			expected := map[string]string{}
			var prepared []string
			baseDigest := f.target.Digest
			f.state.call = func(ctx context.Context, req controller.ImageRequest) (controller.ImageReply, error) {
				switch req.Action {
				case "check-desired":
					return controller.ImageReply{}, nil
				case "resolve-local":
					if req.Reference == agentboximage.RefAgentbox {
						target := f.target
						return controller.ImageReply{LocalTarget: &target, Digest: baseDigest, Platform: f.platform}, nil
					}
				case "resolve":
					reply, err := f.call(ctx, req)
					reply.Digest = baseDigest
					return reply, err
				case "acquire":
					prepared = append(prepared, f.state.box)
					f.target.Digest = fmt.Sprintf("sha256:%064x", len(f.recipes)+1)
					expected[f.state.box] = f.target.Digest
				}
				return f.call(ctx, req)
			}
			var scope footprint
			var names []string
			for _, agent := range agents {
				name := "qual-" + agent
				cfg := &agentbox.Config{
					Name: name, Space: "work", Agent: agent, Account: "personal", Image: defaultAgentboxImage,
					Workdir: agentbox.NewEphemeralWorkdir(), Features: []string{"yolo.chat.skill"},
				}
				replacements = append(replacements, cfg)
				names = append(names, name)
				scope.write(boxResource(name))
			}
			effects := 0
			var qualified, recreated []string
			ctx := controller.WithEffectGate(t.Context(), func(context.Context, controller.EffectIntent) error {
				effects++
				if f.state.applied || len(f.recipes) != len(replacements) || len(recreated) != 0 {
					t.Fatalf("apply opened before all images were prepared: recipes=%d replacements=%v", len(f.recipes), recreated)
				}
				f.state.applied = true
				return nil
			})
			ctx = controller.WithEffectRecorder(ctx, &imagePublicationRecorder{})
			work := controller.WorkerInput{Request: controller.Request{Space: "work", Method: chatDataUpgradeMethod}}
			err := runPreparedControllerWorker(ctx, work, f.state, func(ctx context.Context, _ controller.WorkerInput) error {
				f.executing = true
				defer func() { f.executing = false }()
				return applyChatDataUpgrade(ctx, nil, replacements, scope.intent(""), func(cfg *agentbox.Config) error {
					if !f.state.applied || len(recreated) != 0 {
						t.Fatalf("qualification escaped the admission and retirement boundary: %s", cfg.Name)
					}
					qualified = append(qualified, cfg.Name)
					return nil
				}, func() error {
					if !slices.Equal(qualified, names) {
						t.Fatalf("migration began before all replacements qualified: %v", qualified)
					}
					for _, cfg := range replacements {
						candidates, err := agentbox.RuntimeFeatures(cfg)
						if err != nil {
							return err
						}
						plan, err := cfg.FeaturePlan()
						if err != nil {
							return err
						}
						ref, err := agentboximage.RequirePreparedImage(defaultCreationContext(ctx, cfg), cfg.Image, candidates, agentboximage.Options{FeaturePlan: plan})
						if err != nil || ref != expected[cfg.Name] {
							t.Fatalf("replacement %s selected image %s, want %s: %v", cfg.Name, ref, expected[cfg.Name], err)
						}
						recreated = append(recreated, cfg.Name)
					}
					return nil
				})
			})
			if err != nil || effects != 1 || !slices.Equal(prepared, names) || !slices.Equal(recreated, names) || len(f.publications) != len(names) {
				t.Fatalf("batch upgrade: %v; effects=%d prepared=%v recreated=%v published=%v", err, effects, prepared, recreated, f.publications)
			}
		})
	}
}
