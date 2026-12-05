//go:build !linux

package main

// The controller runs only in a Linux VM.
func raiseControllerFileLimit() {}
