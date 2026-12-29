package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentboximage"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/imagejob"
	"github.com/leogr/yoloctl/internal/imagename"
)

func TestBoxSetTakesTheOldBaseNameAsTheCurrentOne(t *testing.T) {
	for _, image := range []string{imagename.OldBase, "docker.io/" + imagename.OldBase, imagename.Base} {
		cfg := &agentbox.Config{Agent: "none", Account: "none", Image: "ubuntu:24.04"}
		if changed, err := applySetOptions(cfg, setOptions{Image: &image}); err != nil || !changed || cfg.Image != imagename.Base {
			t.Fatalf("set %s: %t, %v, %s", image, changed, err, cfg.Image)
		}
		if changed, err := applySetOptions(cfg, setOptions{Image: &image}); err != nil || changed {
			t.Fatalf("set %s again: %t, %v", image, changed, err)
		}
	}
	own := "yoloctl/agentbox:mine"
	cfg := &agentbox.Config{Agent: "none", Account: "none", Image: imagename.Base}
	if changed, err := applySetOptions(cfg, setOptions{Image: &own}); err != nil || !changed || cfg.Image != own {
		t.Fatalf("set %s: %t, %v, %s", own, changed, err, cfg.Image)
	}
}

func TestImageBuildTakesTheOldBaseNameAsTheCurrentOne(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	cmd := findByPath(newRootCmd(), "image", "build")
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(io.Discard)
	cmd.SetContext(t.Context())
	if err := cmd.ParseFlags([]string{"--space", "default", "--tag", "local/dev:one", "--features", "go", "--base", imagename.OldBase, "--dry-run"}); err != nil {
		t.Fatal(err)
	}
	if err := cmd.RunE(cmd, nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "FROM "+imagename.Base+"\n") || strings.Contains(out.String(), "FROM "+imagename.OldBase) {
		t.Fatalf("Dockerfile:\n%s", out.String())
	}
}

func TestImagePruneCoversTheComposedNamesOfEarlierBuilds(t *testing.T) {
	defer bindCLITestLogger(t, io.Discard)()
	f := &gcFixture{details: map[string]container.ImageDetails{}, containers: map[string]*container.Details{}, parents: map[string]string{}}
	add := func(repository, tag, digit string) {
		id := "sha256:" + strings.Repeat(digit, 64)
		ref := repository + ":" + tag
		f.images = append(f.images, container.Image{Repository: repository, Tag: tag, ID: id})
		d := container.ImageDetails{ID: id, RepoTags: []string{ref}}
		d.Config.Labels = map[string]string{"yoloctl.kind": "composed"}
		f.details[ref] = d
	}
	add(imagename.Composed, "wanted", "a")
	add(imagename.Composed, "unused", "b")
	add("yoloctl/agentbox-composed", "running", "c")
	add("yoloctl/agentbox-composed", "unused", "d")
	add("local/mine", "unused", "e")
	f.boxes = []container.Container{{Name: "old"}}
	f.containers["old"] = &container.Details{Image: "docker.io/yoloctl/agentbox-composed:running", ImageID: "sha256:" + strings.Repeat("c", 64)}
	want := []string{imagename.Composed + ":unused", "yoloctl/agentbox-composed:unused"}
	if n, err := collectImages(t.Context(), f, []string{imagename.Composed + ":wanted"}, io.Discard, false, slog.LevelInfo); err != nil || n != 2 || !reflect.DeepEqual(f.removed, want) {
		t.Fatalf("prune: %d, %v, %v", n, err, f.removed)
	}
}

// A user's Dockerfile feature may still say FROM with the old base name. Its
// text stays, and it builds on the base this space has, or builds first.
func TestOldBaseNameInADockerfileUsesTheSameBase(t *testing.T) {
	for _, box := range []string{imagename.Base, "example/base:one"} {
		t.Run(box, func(t *testing.T) {
			f := newNativeWorkerImageFixture(t)
			f.missing, f.allowBuild = true, true
			dockerfile := "FROM " + box + " AS first\nRUN true\nFROM " + imagename.OldBase + "\nCOPY --from=first /x /x\nCOPY --from=" + imagename.Base + " /y /y\n"
			p := agentboximage.PreparedContext{DesiredRef: "local/composed:one", BaseRef: box, Recipe: imagejob.Recipe{Builder: "composed/test", Dockerfile: []byte(dockerfile)}}
			if err := f.state.prepare(t.Context(), p); err != nil {
				t.Fatal(err)
			}
			if len(f.recipes) != 2 || f.recipes[0].Builder != "managed-base/1" {
				t.Fatalf("want the base and then the image, got %d recipes", len(f.recipes))
			}
			got := f.recipes[1]
			if string(got.Dockerfile) != dockerfile || len(got.Images) < 2 {
				t.Fatalf("recipe = %s, %+v", got.Dockerfile, got.Images)
			}
			private := f.state.entries[imagename.Base].pin.Reference
			for _, input := range got.Images {
				if imagename.Reserved(input.Reference) && (input.Source != private || input.Digest != f.target.Digest) {
					t.Errorf("%s comes from %s, want the prepared base %s", input.Reference, input.Source, private)
				}
			}
		})
	}
}

// Images a person built under one of our names have no recipe here. A complete
// local copy keeps working, also for a rebuild; nothing asks for a missing one.
func TestPersonalImageUnderOurNameIsLocalOrMissing(t *testing.T) {
	const own = "yoloctl/agentbox:mine"
	prepare := func(f *nativeWorkerImageFixture, features ...string) error {
		p, err := agentboximage.PrepareComposed(t.Context(), own, features, agentboximage.Options{Force: f.state.force})
		if err != nil {
			t.Fatal(err)
		}
		return runPreparedControllerWorker(t.Context(), controller.WorkerInput{}, f.state, func(ctx context.Context, _ controller.WorkerInput) error {
			return requireWarmImage(withNativeCreationImagePreparation(ctx), nil, p)
		})
	}
	for _, force := range []bool{false, true} {
		f := newNativeWorkerImageFixture(t)
		f.state.force = force
		if err := prepare(f); err != nil || len(f.recipes) != 1 || f.recipes[0].Builder != imagejob.LocalRetainBuilder {
			t.Errorf("force=%t: complete copy not used: %v, %v", force, err, f.actions)
		}
		for _, features := range [][]string{nil, {"go"}} {
			f := newNativeWorkerImageFixture(t)
			f.missing, f.state.force = true, force
			// The fixture fails on any resolve that could reach a registry.
			// A box that isn't saved yet has no setting to change.
			unsaved := "Image `yoloctl/agentbox:mine` is unavailable in this space. Rebuild it in a different repository."
			saved := unsaved + " Run `yoloctl box set writer --image NAME --space prod` with the new image name."
			for change, want := range map[string]string{"": unsaved, changeImageCommand("prod", "writer"): saved} {
				f.state.changeImage = change
				if err := prepare(f, features...); err == nil || err.Error() != want || !IsUserError(err) || len(f.recipes) != 0 {
					t.Errorf("force=%t features=%v: missing copy = %v, %v", force, features, err, f.actions)
				}
			}
		}
	}
}

// Both spellings of our repositories stop before any work.
func TestImagePullAndBuildRefuseOurNames(t *testing.T) {
	base := "This base image is built locally. Run `yoloctl image prepare --space prod`."
	composed := "This image is built for a box. Run `yoloctl image prepare BOX --space prod` with that box's name."
	mine := "yoloctl cannot pull `yoloctl/agentbox:mine`. Use a complete local copy or rebuild it in a different repository."
	reserved := func(repository string) string {
		return "yoloctl reserves `" + repository + "` for its own images. Choose a different repository, for example `--tag localhost/myrepo:base`."
	}
	for _, tc := range []struct{ command, ref, want string }{
		{"pull", imagename.Base, base},
		{"pull", imagename.OldBase, base},
		{"pull", "docker.io/" + imagename.OldBase, base},
		{"pull", imagename.Composed + ":0123456789ab", composed},
		{"pull", "yoloctl/agentbox-composed:0123456789ab", composed},
		{"pull", "yoloctl/agentbox:mine", mine},
		{"pull", "Localhost/yoloctl/agentbox:ubuntu-24.04", base},
		{"pull", "Docker.io/" + imagename.OldBase, base},
		{"pull", "Docker.io/yoloctl/agentbox-composed:0123456789ab", composed},
		{"build", imagename.Base, reserved("localhost/yoloctl/agentbox")},
		{"build", "yoloctl/agentbox:mine", reserved("yoloctl/agentbox")},
		{"build", "docker.io/yoloctl/agentbox-composed:mine", reserved("yoloctl/agentbox-composed")},
		{"build", "Localhost/yoloctl/agentbox:mine", reserved("localhost/yoloctl/agentbox")},
	} {
		cmd, args := newImagePullCmd(), []string{tc.ref}
		if tc.command == "build" {
			cmd, args = newImageBuildCmd(), nil
			if err := cmd.ParseFlags([]string{"--tag", tc.ref, "--features", "go"}); err != nil {
				t.Fatal(err)
			}
		}
		if err := cmd.ParseFlags([]string{"--space", "prod"}); err != nil {
			t.Fatal(err)
		}
		cmd.SetContext(t.Context())
		if err := cmd.RunE(cmd, args); err == nil || !IsUserError(err) || err.Error() != tc.want {
			t.Errorf("image %s %s = %v, want %s", tc.command, tc.ref, err, tc.want)
		}
	}
	// A person's own repository beside ours stays theirs.
	for _, ref := range []string{"yoloctl/myrepo:base", "localhost/myrepo:base"} {
		if refuseOwnImageTag(ref) != nil || refuseOwnImagePull(ref, "prod") != nil {
			t.Errorf("%s refused", ref)
		}
	}
}

func TestBuildNamesOurImageItCannotUse(t *testing.T) {
	missing := "Image `yoloctl/agentbox:mine` is unavailable in this space. Rebuild it in a different repository and use the new name in your build."
	platform := "This space can use `localhost/yoloctl/agentbox:ubuntu-24.04` only for `linux/amd64`. Remove `--platform` from the stage's `FROM` line."
	for _, tc := range []struct {
		name, box, base, second, want string
		missing                       bool
	}{
		{"manual base", "", "yoloctl/agentbox:mine", "scratch", missing, true},
		{"feature stage", "fixture", imagename.Base, "yoloctl/agentbox:mine", missing, true},
		{"platform", "fixture", imagename.Base, "--platform=linux/s390x " + imagename.OldBase, platform, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newNativeWorkerImageFixture(t)
			f.state.box, f.missing, f.allowBuild = tc.box, tc.missing, true
			p := agentboximage.PreparedContext{DesiredRef: "local/result:one", BaseRef: tc.base, Recipe: imagejob.Recipe{Builder: "manual/1",
				Dockerfile: []byte("FROM " + tc.base + " AS first\nFROM " + tc.second + "\nCOPY --from=first /x /x\n")}}
			if err := f.state.prepareImages(t.Context(), p); err == nil || !IsUserError(err) || err.Error() != tc.want {
				t.Errorf("error = %v, want %s", err, tc.want)
			}
		})
	}
}

// A space on Arm uses our base for its own platform, however a Dockerfile
// writes it, and names that platform when a stage asks for another one.
func TestArmSpaceTakesEverySpellingOfItsPlatform(t *testing.T) {
	refused := "This space can use `localhost/yoloctl/agentbox:ubuntu-24.04` only for `linux/arm64`. Remove `--platform` from the stage's `FROM` line."
	for _, tc := range []struct{ name, dockerfile, want string }{
		{"alone", "FROM --platform=linux/arm64 " + imagename.OldBase + "\n", ""},
		{"beside each other", "FROM " + imagename.OldBase + " AS one\nFROM --platform=linux/arm64 " + imagename.OldBase + " AS two\nFROM --platform=linux/arm64/v8 " + imagename.OldBase + "\n", ""},
		{"another platform", "FROM --platform=linux/amd64 " + imagename.OldBase + "\n", refused},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newNativeWorkerImageFixture(t)
			f.platform, f.missing, f.allowBuild = "linux/arm64", true, true
			p := agentboximage.PreparedContext{DesiredRef: "local/composed:one", BaseRef: imagename.Base, Recipe: imagejob.Recipe{Builder: "composed/test", Dockerfile: []byte(tc.dockerfile)}}
			err := f.state.prepare(t.Context(), p)
			if tc.want != "" {
				if err == nil || err.Error() != tc.want || !IsUserError(err) {
					t.Fatalf("error = %v, want %s", err, tc.want)
				}
				return
			}
			if err != nil || len(f.recipes) != 2 {
				t.Fatalf("%d recipes, %v", len(f.recipes), err)
			}
			if images := f.recipes[1].Images; len(images) != 1 || images[0].Platform != "linux/arm64" || !imagename.Reserved(images[0].Reference) {
				t.Fatalf("inputs = %+v, want our base once", images)
			}
		})
	}
}

// The command inside a space and the controller's answer to the host show the
// images of both names, and everything only with --all. The stand-in matches as
// nerdctl 2.4.5 does (matchesReferences in pkg/imgutil/filtering.go): the
// filter is a regular expression, searched in the full stored name.
func TestImageListShowsBothOfOurNames(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("LIMA_HOME", t.TempDir())
	bin := t.TempDir()
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	script := `#!/bin/sh
all="$*"
pattern=.
case "$all" in
  *reference=*reference=*) echo 'two filters match only images with both' >&2; exit 1 ;;
  *reference=*) pattern=$(printf '%s' "${all##*reference=}" | tr -d "'") ;;
esac
grep -E "$pattern" <<'IMAGES' | while read -r stored repository tag; do
localhost/yoloctl/agentbox:ubuntu-24.04 localhost/yoloctl/agentbox ubuntu-24.04
localhost/yoloctl/agentbox-composed:one localhost/yoloctl/agentbox-composed one
docker.io/yoloctl/agentbox:ubuntu-24.04 yoloctl/agentbox ubuntu-24.04
docker.io/yoloctl/myrepo:base yoloctl/myrepo base
docker.io/library/ubuntu:24.04 ubuntu 24.04
localhost/myrepo:base localhost/myrepo base
IMAGES
  printf '{"Repository":"%s","Tag":"%s"}\n' "$repository" "$tag"
done
`
	if err := os.WriteFile(filepath.Join(bin, "limactl"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	ours := []string{"localhost/yoloctl/agentbox:ubuntu-24.04", "localhost/yoloctl/agentbox-composed:one", "yoloctl/agentbox:ubuntu-24.04", "yoloctl/myrepo:base"}
	every := append(slices.Clone(ours), "ubuntu:24.04", "localhost/myrepo:base")
	command := func(flags ...string) string {
		cmd := newImageListCmd()
		var out bytes.Buffer
		cmd.SetOut(&out)
		if err := cmd.ParseFlags(append([]string{"--space", "work"}, flags...)); err != nil {
			t.Fatal(err)
		}
		cmd.SetContext(t.Context())
		if err := cmd.RunE(cmd, nil); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	for _, tc := range []struct {
		all  bool
		want []string
	}{{false, ours}, {true, every}} {
		var flags []string
		if tc.all {
			flags = []string{"--all"}
		}
		var answer bytes.Buffer
		req := controller.Request{Method: "image.inventory", Space: "work", Flags: map[string][]string{"all": {map[bool]string{true: "true", false: "false"}[tc.all]}}}
		if handled, err := runControllerView(t.Context(), req, &answer); err != nil || !handled {
			t.Fatalf("controller: %t, %v", handled, err)
		}
		for route, raw := range map[string]string{"command": command(append(flags, "--json")...), "controller": answer.String()} {
			var images []struct{ Repository, Tag string }
			if err := json.Unmarshal([]byte(raw), &images); err != nil {
				t.Fatalf("%s: %v\n%s", route, err, raw)
			}
			var got []string
			for _, image := range images {
				got = append(got, image.Repository+":"+image.Tag)
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("%s, all=%t: %q, want %q", route, tc.all, got, tc.want)
			}
		}
		if rows := strings.Count(command(flags...), "\n") - 1; rows != len(tc.want) {
			t.Errorf("table, all=%t: %d rows, want %d", tc.all, rows, len(tc.want))
		}
	}
}
