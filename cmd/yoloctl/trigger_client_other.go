//go:build !linux

package main

import "context"

func runTriggerClient(_ context.Context, _ []string) int { return exitRuntime }
