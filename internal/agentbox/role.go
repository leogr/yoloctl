package agentbox

import (
	"fmt"
	"slices"

	"github.com/leogr/yoloctl/internal/boxrole"
	"github.com/leogr/yoloctl/internal/boxskills"
)

// RoleReadWarning compares the declared box-side path with known read grants.
// It does not open the folder or infer that the role file exists.
func RoleReadWarning(cfg *Config) string {
	folder := boxrole.Folder(cfg.Role)
	if folder == "" || roleFolderVisible(cfg, folder) {
		return ""
	}
	return fmt.Sprintf("this box cannot read %s; mount its folder or choose another role", folder)
}

func roleFolderVisible(cfg *Config, folder string) bool {
	if pathWithin(folder, boxrole.BuiltinRoot) {
		return !cfg.NoTeamSkill && (cfg.HasAgent() || slices.Contains(cfg.Features, boxskills.TeamFeature))
	}
	if cfg.Privileged || pathWithin(folder, workdirPath) {
		return true
	}

	baseline := baselineFilesystem()
	if policyCovers(baseline.ReadOnly, folder) || policyCovers(baseline.ReadWrite, folder) {
		return true
	}
	for _, mount := range cfg.Mounts {
		if mount.Target != "" && pathWithin(folder, mount.Target) {
			return true
		}
	}
	data, _ := ResolveDataMounts(cfg)
	for _, mount := range data {
		if pathWithin(folder, mount.Target) {
			return true
		}
	}
	effective, err := EffectiveCapabilities(cfg)
	if err != nil {
		return false
	}
	for _, capability := range effective.Capabilities() {
		for _, grant := range capability.Filesystem {
			if pathWithin(folder, grant.Path) {
				return true
			}
		}
	}
	if plan, ok := featurePlanLenient(cfg); ok {
		for _, grant := range featureGrants(plan, effective, cfg.Mounts) {
			if grant.Skip == "" && pathWithin(folder, grant.Path) {
				return true
			}
		}
	}
	return false
}
