package vm

import "github.com/leogr/yoloctl/internal/firecracker"

func readDefaultImage() (string, error) { return firecracker.ReadDefaultImage() }
