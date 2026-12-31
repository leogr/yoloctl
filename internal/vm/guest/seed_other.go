//go:build !linux || !libkrun

package guest

import "context"

// SeedImageIDs returns no references on builds without offline media.
func SeedImageIDs(context.Context) ([]string, error) { return nil, nil }
