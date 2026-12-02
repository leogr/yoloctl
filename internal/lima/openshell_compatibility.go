package lima

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/leogr/yoloctl/internal/aircrelease"

	"gopkg.in/yaml.v3"
)

// This marker belongs to the retained VM provisioning, not the replaceable
// controller bundle. Mount/resource updates never insert it into an old VM.
const OpenShellVMMarker = "# yoloctl-openshell-vm: nftables-v2"

var ErrChatVMProfileDiffers = errors.New("this space's Lima VM lacks this build's pinned chat profile")

// CheckChatVMProfile reads the provisioning template without starting the VM.
// This compares the declared profile, while runtime verifies the actual files.
func CheckChatVMProfile(name string) error {
	raw, err := readVMProvisioning(name)
	if err != nil {
		return err
	}
	return checkVMProvisionMarker(raw, "# yoloctl-chat-profile: "+aircrelease.Pinned().Revision, ErrChatVMProfileDiffers)
}

var ErrOpenShellVMTooOld = errors.New("this space's Lima VM predates native OpenShell provisioning")

// CheckOpenShellVM reads only the selected instance configuration, including
// while stopped. It never boots, rewrites or provisions a VM.
func CheckOpenShellVM(name string) error {
	raw, err := readVMProvisioning(name)
	if err != nil {
		return err
	}
	return checkOpenShellVMConfig(raw)
}

func readVMProvisioning(name string) ([]byte, error) {
	path, err := InstanceConfigPath(name)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	raw, err := io.ReadAll(io.LimitReader(f, (4<<20)+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > 4<<20 {
		return nil, errors.New("this space's Lima VM configuration exceeds read bound")
	}
	return raw, nil
}
func checkOpenShellVMConfig(raw []byte) error {
	return checkVMProvisionMarker(raw, OpenShellVMMarker, ErrOpenShellVMTooOld)
}

func checkVMProvisionMarker(raw []byte, marker string, missing error) error {
	var config struct {
		Provision []struct {
			Mode   string `yaml:"mode"`
			Script string `yaml:"script"`
		} `yaml:"provision"`
	}
	if err := yaml.Unmarshal(raw, &config); err != nil {
		return fmt.Errorf("read Lima VM provisioning: %w", err)
	}
	for _, p := range config.Provision {
		if p.Mode != "system" {
			continue
		}
		for _, line := range strings.Split(p.Script, "\n") {
			if strings.TrimSpace(line) == marker {
				return nil
			}
		}
	}
	return missing
}
