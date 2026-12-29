// Package imagename says how the images yoloctl builds are called, and which
// names earlier builds gave them. No registry serves any of these names.
package imagename

import (
	"strings"

	"github.com/distribution/reference"
)

const (
	// Prefix starts the name of every image yoloctl builds. The built-in agent
	// profiles spell the base out; a test compares them with Base.
	Prefix = "localhost/yoloctl/"

	// baseTag changes together with FROM in assets/containers/agentbox/Dockerfile.
	baseTag = "ubuntu-24.04"

	base     = "agentbox"
	composed = "agentbox-composed"
	prepared = "prepared/"

	// Base is the plain image every box composes its features onto.
	Base = Prefix + base + ":" + baseTag
	// Composed is the repository of the images with a box's features.
	Composed = Prefix + composed

	oldPrefix = "yoloctl/"
	// OldBase is how earlier builds wrote Base.
	OldBase = oldPrefix + base + ":" + baseTag

	dockerHub = "docker.io/"

	// ListFilter selects the images a default listing shows: everything below
	// yoloctl/, under Prefix and under the old names, a person's own tags there
	// included. nerdctl also matches a reference filter as a regular expression
	// anywhere in the full name, so this one covers both, and as before any
	// other name with yoloctl in it. A second filter would not add names:
	// nerdctl shows only what matches every filter.
	ListFilter = "yoloctl/*"
)

// fullName is the full repository name of named. A host is the same in upper
// and lower case, but the parser keeps the case it finds and then misses
// Docker Hub's older host name too.
func fullName(named reference.Named) string {
	host := strings.ToLower(reference.Domain(named)) + "/"
	if host == "index."+dockerHub {
		host = dockerHub
	}
	return host + reference.Path(named)
}

// Current returns Base for the exact base name of this or an earlier build, in
// its short or full spelling. Every other reference comes back as it was written.
func Current(ref string) string {
	named, err := reference.ParseNormalizedNamed(ref)
	if err != nil {
		return ref
	}
	full := fullName(named) + strings.TrimPrefix(named.String(), named.Name())
	if full == Base || full == dockerHub+OldBase {
		return Base
	}
	return ref
}

// Repository returns the repository of ref in its usual spelling, without
// Docker Hub's host.
func Repository(ref string) string {
	named, err := reference.ParseNormalizedNamed(ref)
	if err != nil {
		return ref
	}
	return strings.TrimPrefix(fullName(named), dockerHub)
}

// Reserved reports whether ref lies in a repository yoloctl keeps for its own
// images, under its current or its old name. No registry is asked for these.
func Reserved(ref string) bool {
	named, err := reference.ParseNormalizedNamed(ref)
	if err != nil {
		return false
	}
	name := fullName(named)
	repository, ok := strings.CutPrefix(name, Prefix)
	if !ok {
		repository, ok = strings.CutPrefix(name, dockerHub+oldPrefix)
	}
	return ok && (repository == base || repository == composed || strings.HasPrefix(repository, prepared))
}

// Prepared names the private image of one image job.
func Prepared(job string) string { return Prefix + prepared + job }

// IsPrepared reports whether ref is the private image name of job, as this or
// an earlier build writes it.
func IsPrepared(ref, job string) bool {
	return ref == Prepared(job) || ref == oldPrefix+prepared+job
}

// CutPrepared returns what follows the private repository in a full image
// name, such as the job and its tag, for this and earlier builds.
func CutPrepared(name string) (string, bool) {
	if tail, ok := strings.CutPrefix(name, Prefix+prepared); ok {
		return tail, true
	}
	return strings.CutPrefix(name, dockerHub+oldPrefix+prepared)
}

// IsComposed reports whether repository holds composed images of this or an
// earlier build. The old repository may come without its Docker Hub prefix.
func IsComposed(repository string) bool {
	return repository == Composed || strings.TrimPrefix(repository, dockerHub) == oldPrefix+composed
}
