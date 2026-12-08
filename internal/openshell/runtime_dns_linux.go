package openshell

import (
	"errors"
	"path"
	"strings"
)

const confinedResolver = "nameserver 127.0.0.53\nsearch .\n"

func validateRuntimeResolverTarget(target, workdir string) error {
	if !path.IsAbs(target) || path.Clean(target) != target || target == "/" || strings.ContainsAny(target, "\x00\r\n") {
		return errors.New("invalid container resolver target")
	}
	for _, protected := range []string{workdir, "/.openshell", "/home/sandbox", "/opt/yoloctl", "/proc", "/sys", "/dev", "/run/yoloctl", "/run/openshell"} {
		if protected == "" || target == protected || strings.HasPrefix(target, protected+"/") || strings.HasPrefix(protected, target+"/") {
			return errors.New("container resolver aliases a protected runtime, account or workdir path")
		}
	}
	return nil
}
