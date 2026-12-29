package controller

import (
	"errors"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentboximage"
	"github.com/leogr/yoloctl/internal/imagejob"
	"github.com/leogr/yoloctl/internal/imagename"
	"github.com/moby/buildkit/solver/pb"
	"github.com/moby/buildkit/sourcepolicy"
	spb "github.com/moby/buildkit/sourcepolicy/pb"
)

func TestExternalImagePolicyUsesBuildKitEngineAndRejectsUnboundSources(t *testing.T) {
	r := recipe("sources")
	r.Dockerfile = []byte("ARG BASE=ubuntu:24.04\nFROM ${BASE} AS custom-stage\nRUN touch /fresh\nFROM example/base\nCOPY --from=custom-stage /fresh /fresh\nCOPY --from=busybox:1 /bin/true /true\nRUN --mount=from=alpine:3,target=/source true\n")
	inputs, err := imagejob.DockerfileImages(r)
	if err != nil || len(inputs) != 4 {
		t.Fatal(inputs, err)
	}
	for i := range inputs {
		inputs[i].Digest = "sha256:" + strings.Repeat(string(rune('a'+i)), 64)
		inputs[i].Source = "yoloctl/prepared/unique-input-" + string(rune('a'+i))
	}
	r.Images = inputs
	policy, err := imageSourcePolicy(r)
	if err != nil {
		t.Fatal(err)
	}
	engine := sourcepolicy.NewEngine([]*spb.Policy{policy})
	for _, input := range inputs {
		op := &pb.SourceOp{Identifier: "docker-image://" + input.Reference}
		mutated, err := engine.Evaluate(t.Context(), op)
		if err != nil || !mutated || !strings.Contains(op.Identifier, input.Digest) || !strings.Contains(op.Identifier, input.Source) {
			t.Fatal(op, mutated, err)
		}
		if changed, err := engine.Evaluate(t.Context(), op); changed || err != nil {
			t.Fatal("immutable source not stable", op, err)
		}
	}
	for _, id := range []string{"docker-image://docker.io/library/unknown:latest", "docker-image://docker.io/library/ubuntu:24.04@sha256:" + strings.Repeat("f", 64)} {
		if _, err := engine.Evaluate(t.Context(), &pb.SourceOp{Identifier: id}); !errors.Is(err, sourcepolicy.ErrSourceDenied) {
			t.Fatal("unbound source accepted", id, err)
		}
	}
	r.Images = r.Images[1:]
	if _, err := imageSourcePolicy(r); err == nil {
		t.Fatal("missing dependency accepted")
	}
}

func TestSyntaxFrontendIsResolvedAndPinnedByTheProductionPolicy(t *testing.T) {
	r := recipe("syntax")
	r.Dockerfile = []byte("# syntax=docker/dockerfile:1\nFROM scratch\nRUN false\n")
	inputs, err := imagejob.DockerfileImages(r)
	if err != nil || len(inputs) != 1 {
		t.Fatal(inputs, err)
	}
	inputs[0].Digest = r.BaseDigest
	r.Images = inputs
	policy, err := imageSourcePolicy(r)
	if err != nil {
		t.Fatal(err)
	}
	op := &pb.SourceOp{Identifier: "docker-image://docker.io/docker/dockerfile:1"}
	if changed, err := sourcepolicy.NewEngine([]*spb.Policy{policy}).Evaluate(t.Context(), op); err != nil || !changed || !strings.Contains(op.Identifier, r.BaseDigest) {
		t.Fatal("syntax frontend denied or mutable", op, err)
	}
	r.Images = nil
	r.BaseReference = "scratch"
	// A frontend must never silently inherit a FROM/scratch digest.
	if _, err := imageSourcePolicy(r); err == nil {
		t.Fatal("unresolved syntax frontend inherited the base digest")
	}
}

func TestEmbeddedManagedDockerfileFrontendPassesPrivateSolvePolicy(t *testing.T) {
	prepared, err := agentboximage.PrepareManagedBase(false)
	if err != nil {
		t.Fatal(err)
	}
	r, err := prepared.BindBase("sha256:"+strings.Repeat("a", 64), "linux/amd64")
	if err != nil {
		t.Fatal(err)
	}
	r.BaseReference = prepared.BaseRef
	r.Images, err = imagejob.DockerfileImages(r)
	if err != nil {
		t.Fatal(err)
	}
	for i := range r.Images {
		r.Images[i].Digest = "sha256:" + strings.Repeat("b", 64)
	}
	id := strings.Repeat("e", 64)
	opt, err := privateSolveOptions(ImagePhase{PrivateVersion: 1, JobID: id, PreparedRef: imagename.Prepared(id), SolveRef: id}, t.TempDir(), r)
	if err != nil {
		t.Fatal(err)
	}
	source := &pb.SourceOp{Identifier: "docker-image://docker.io/docker/dockerfile:1"}
	if _, err := sourcepolicy.NewEngine([]*spb.Policy{opt.SourcePolicy}).Evaluate(t.Context(), source); err != nil || !strings.Contains(source.Identifier, "@sha256:") {
		t.Fatal("production frontend denied or left mutable", source, err)
	}
}

func TestPrivateSolveOptionsBindsImagesAsNamedContexts(t *testing.T) {
	rust := "docker.io/library/rust:1.99.0-bookworm@sha256:" + strings.Repeat("1", 64)
	mirror := "sha256:" + strings.Repeat("3", 64)
	base := "sha256:" + strings.Repeat("2", 64)
	id := strings.Repeat("f", 64)
	r := ImageRecipe{Builder: "dockerfile/1", Platform: "linux/arm64", BaseReference: "yoloctl/agentbox:ubuntu-24.04", BaseDigest: base,
		Dockerfile: []byte("FROM " + rust + " AS airc\nRUN true\nFROM yoloctl/agentbox:ubuntu-24.04 AS base\nCOPY --from=airc /x /x\nCOPY --from=alpine:3 /y /y\n"),
		Images: []imagejob.ImageInput{
			{Reference: rust, Source: rust, Platform: "linux/arm64", Digest: "sha256:" + strings.Repeat("1", 64)},
			{Reference: "docker.io/yoloctl/agentbox:ubuntu-24.04", Source: imagename.Prepared(id), Platform: "linux/arm64", Digest: base, Retained: true},
			{Reference: "docker.io/library/alpine:3", Source: "mirror.example/alpine:3", Platform: "linux/arm64", Digest: mirror},
		}}
	opt, err := privateSolveOptions(ImagePhase{PrivateVersion: 1, JobID: id, PreparedRef: imagename.Prepared(id), SolveRef: id}, t.TempDir(), r)
	if err != nil {
		t.Fatal(err)
	}
	// One of our images comes from the build's input store by digest, and no
	// rule lets BuildKit look its name up.
	if got, want := opt.FrontendAttrs["context:yoloctl/agentbox:ubuntu-24.04"], "oci-layout://"+inputStore+"@"+base; got != want {
		t.Fatalf("base named context = %q, want %q", got, want)
	}
	for _, rule := range opt.SourcePolicy.Rules {
		if strings.Contains(rule.Selector.GetIdentifier(), "yoloctl") || strings.Contains(rule.Updates.GetIdentifier(), "yoloctl") {
			t.Fatal("a rule names one of our images", rule)
		}
	}
	want := "docker-image://mirror.example/alpine:3@" + mirror
	if got := opt.FrontendAttrs["context:alpine:3"]; got != want {
		t.Fatalf("external named context = %q, want %q", got, want)
	}
	for k := range opt.FrontendAttrs {
		if strings.HasPrefix(k, "context:") && strings.Contains(k, "rust") {
			t.Fatalf("an already pinned image needs no named context: %s", k)
		}
	}
	// The frontend resolves the bound locator directly; the policy admits it
	// without any conversion.
	source := &pb.SourceOp{Identifier: want}
	if mut, err := sourcepolicy.NewEngine([]*spb.Policy{opt.SourcePolicy}).Evaluate(t.Context(), source); err != nil || mut {
		t.Fatal("named context denied or converted", mut, err)
	}
}

func TestPrivateSolveOptionsRefusesAnOwnImageItDoesNotHold(t *testing.T) {
	id := strings.Repeat("f", 64)
	for _, ref := range []string{imagename.Base, imagename.OldBase, "yoloctl/agentbox:mine"} {
		canonical, err := imagejob.CanonicalReference(ref)
		if err != nil {
			t.Fatal(err)
		}
		r := recipe("own")
		r.Dockerfile = []byte("FROM " + ref + "\nRUN true\n")
		r.Images = []imagejob.ImageInput{{Reference: canonical, Source: ref, Platform: r.Platform, Digest: r.BaseDigest}}
		if _, err := privateSolveOptions(ImagePhase{PrivateVersion: 1, JobID: id, PreparedRef: imagename.Prepared(id), SolveRef: id}, t.TempDir(), r); err == nil {
			t.Errorf("%s would be looked up by name", ref)
		}
	}
}
