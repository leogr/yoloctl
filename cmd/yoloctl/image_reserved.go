package main

import (
	"errors"
	"fmt"

	"github.com/distribution/reference"
	"github.com/leogr/yoloctl/internal/imagename"
)

// The sentences below are approved texts.

// refuseOwnImagePull explains where an image comes from that yoloctl builds in
// the space itself. Any other reference may be pulled.
func refuseOwnImagePull(ref, space string) error {
	if !imagename.Reserved(ref) {
		return nil
	}
	if imagename.Current(ref) == imagename.Base {
		return asUserError(fmt.Errorf("This base image is built locally. Run `yoloctl image prepare --space %s`.", space)) //nolint:staticcheck // approved sentence
	}
	if imagename.IsComposed(imagename.Repository(ref)) {
		return asUserError(fmt.Errorf("This image is built for a box. Run `yoloctl image prepare BOX --space %s` with that box's name.", space)) //nolint:staticcheck // approved sentence
	}
	return asUserError(fmt.Errorf("yoloctl cannot pull `%s`. Use a complete local copy or rebuild it in a different repository.", familiarImage(ref))) //nolint:staticcheck // approved sentence
}

// refuseOwnImageTag keeps a person's own build out of our repositories.
func refuseOwnImageTag(tag string) error {
	if !imagename.Reserved(tag) {
		return nil
	}
	return asUserError(fmt.Errorf("yoloctl reserves `%s` for its own images. Choose a different repository, for example `--tag localhost/myrepo:base`.", imagename.Repository(tag))) //nolint:staticcheck // approved sentence
}

// changeImageCommand is the command that gives a saved box another image.
func changeImageCommand(space, box string) string {
	return fmt.Sprintf("yoloctl box set %s --image NAME --space %s", box, space)
}

// missingBoxImage reports a box image under one of our names that has neither a
// recipe nor a complete copy here. change is empty for a box not yet saved.
func missingBoxImage(ref, change string) error {
	text := fmt.Sprintf("Image `%s` is unavailable in this space. Rebuild it in a different repository.", familiarImage(ref))
	if change != "" {
		text += fmt.Sprintf(" Run `%s` with the new image name.", change)
	}
	return asUserError(errors.New(text))
}

// missingBuildImage reports the same for an image that a build names.
func missingBuildImage(ref string) error {
	return asUserError(fmt.Errorf("Image `%s` is unavailable in this space. Rebuild it in a different repository and use the new name in your build.", familiarImage(ref))) //nolint:staticcheck // approved sentence
}

// foreignPlatformImage reports a build stage that wants one of our images for
// a platform this space does not run.
func foreignPlatformImage(ref, platform string) error {
	return asUserError(fmt.Errorf("This space can use `%s` only for `%s`. Remove `--platform` from the stage's `FROM` line.", familiarImage(imagename.Current(ref)), platform)) //nolint:staticcheck // approved sentence
}

// familiarImage drops the Docker Hub prefix a canonical reference carries.
func familiarImage(ref string) string {
	named, err := reference.ParseNormalizedNamed(ref)
	if err != nil {
		return ref
	}
	return reference.FamiliarString(named)
}
