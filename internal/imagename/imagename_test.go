package imagename

import (
	"strings"
	"testing"

	"github.com/distribution/reference"
)

// Tools must read localhost as the host, never as a Docker Hub repository.
func TestNamesKeepLocalhostAsTheirHost(t *testing.T) {
	for _, ref := range []string{Base, Composed + ":0123456789ab", Prepared(strings.Repeat("a", 64))} {
		named, err := reference.ParseNormalizedNamed(ref)
		if err != nil {
			t.Fatal(err)
		}
		if reference.Domain(named) != "localhost" || named.String() != ref || reference.FamiliarString(named) != ref {
			t.Errorf("%s reads as %s, shown as %s", ref, named, reference.FamiliarString(named))
		}
	}
}

func TestCurrentTranslatesOnlyTheExactBase(t *testing.T) {
	for _, old := range []string{
		"yoloctl/agentbox:ubuntu-24.04", "docker.io/yoloctl/agentbox:ubuntu-24.04", "index.docker.io/yoloctl/agentbox:ubuntu-24.04",
		// A host is the same in upper and lower case.
		"Docker.io/yoloctl/agentbox:ubuntu-24.04", "Index.docker.io/yoloctl/agentbox:ubuntu-24.04", "Localhost/yoloctl/agentbox:ubuntu-24.04",
	} {
		if got := Current(old); got != Base {
			t.Errorf("Current(%q) = %q, want %q", old, got, Base)
		}
	}
	for _, ref := range []string{
		"", Base, "yoloctl/agentbox", "yoloctl/agentbox:mine", "yoloctl/agentbox:ubuntu-24.04@sha256:" + strings.Repeat("a", 64),
		"yoloctl/agentbox-composed:0123456789ab", "ghcr.io/yoloctl/agentbox:ubuntu-24.04", "ubuntu:24.04", "not a reference",
		"yoloctl/agentbox:Ubuntu-24.04", "Localhost/yoloctl/agentbox:mine", "Localhost:5000/yoloctl/agentbox:ubuntu-24.04",
	} {
		if got := Current(ref); got != ref {
			t.Errorf("Current(%q) = %q, want it unchanged", ref, got)
		}
	}
}

func TestPreparedNamesOfThisAndEarlierBuilds(t *testing.T) {
	job, other := strings.Repeat("a", 64), strings.Repeat("b", 64)
	for ref, want := range map[string]bool{
		"localhost/yoloctl/prepared/" + job:   true,
		"yoloctl/prepared/" + job:             true,
		"localhost/yoloctl/prepared/" + other: false,
		"yoloctl/prepared/" + other:           false,
		"ghcr.io/yoloctl/prepared/" + job:     false,
		job:                                   false,
	} {
		if got := IsPrepared(ref, job); got != want {
			t.Errorf("IsPrepared(%q) = %t, want %t", ref, got, want)
		}
	}
	for name, want := range map[string]string{
		"localhost/yoloctl/prepared/" + job + ":latest":         job + ":latest",
		"docker.io/yoloctl/prepared/" + job + "-input-2:latest": job + "-input-2:latest",
		"docker.io/yoloctl/agentbox:ubuntu-24.04":               "",
		"ghcr.io/yoloctl/prepared/" + job + ":latest":           "",
	} {
		if got, ok := CutPrepared(name); ok != (want != "") || ok && got != want {
			t.Errorf("CutPrepared(%q) = %q, %t, want %q", name, got, ok, want)
		}
	}
}

func TestComposedRepositoriesOfThisAndEarlierBuilds(t *testing.T) {
	for repository, want := range map[string]bool{
		Composed: true, "yoloctl/agentbox-composed": true, "docker.io/yoloctl/agentbox-composed": true,
		"docker.io/" + Composed: false, "yoloctl/agentbox": false, "ghcr.io/yoloctl/agentbox-composed": false,
	} {
		if got := IsComposed(repository); got != want {
			t.Errorf("IsComposed(%q) = %t, want %t", repository, got, want)
		}
	}
}

func TestReservedCoversOurRepositoriesOnly(t *testing.T) {
	for ref, want := range map[string]bool{
		Base: true, OldBase: true, "docker.io/" + OldBase: true, "yoloctl/agentbox": true, "yoloctl/agentbox:mine": true,
		Composed + ":0123456789ab": true, "yoloctl/agentbox-composed:0123456789ab": true,
		"yoloctl/agentbox@sha256:" + strings.Repeat("a", 64): true,
		Prepared("job"): true, "yoloctl/prepared/job:latest": true,
		"yoloctl/other:one": false, "yoloctl/agentbox-mine:one": false, "yoloctl/prepared:one": false, "localhost/myrepo:base": false,
		"localhost:5000/yoloctl/agentbox:one": false, "ghcr.io/yoloctl/agentbox:ubuntu-24.04": false, "ubuntu:24.04": false, "": false,
		// A host is the same in upper and lower case; a tag is not.
		"Localhost/yoloctl/agentbox:ubuntu-24.04": true, "LOCALHOST/yoloctl/agentbox-composed:0123456789ab": true, "Localhost/yoloctl/prepared/job": true,
		"Docker.io/yoloctl/agentbox": true, "INDEX.docker.IO/yoloctl/agentbox:Mine": true,
		// These name another server, or no image at all.
		"Localhost:5000/yoloctl/agentbox:one": false, "docker.io:443/yoloctl/agentbox:one": false, "registry-1.docker.io/yoloctl/agentbox:one": false,
		"127.0.0.1/yoloctl/agentbox:one": false, "Yoloctl/agentbox:one": false, "localhost./yoloctl/agentbox:one": false, "docker.io./yoloctl/agentbox:one": false,
	} {
		if got := Reserved(ref); got != want {
			t.Errorf("Reserved(%q) = %t, want %t", ref, got, want)
		}
	}
}
