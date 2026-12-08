package openshell

import (
	"errors"
	"fmt"
	"os"
)

func projectedRuntimeResult(err error) int {
	var mainExit *runtimeMainExit
	if errors.As(err, &mainExit) {
		// A main exit is an outcome, not a helper failure. Preserve the code
		// even when normal cleanup adds a diagnostic.
		if diagnostic := runtimeMainExitDiagnostics(err); diagnostic != nil {
			_, _ = fmt.Fprintln(os.Stderr, "OpenShell helper:", diagnostic)
		}
		return mainExit.exitCode()
	}
	if err != nil {
		_, _ = fmt.Fprintln(os.Stderr, "OpenShell helper:", err)
		return 1
	}
	return 0
}
