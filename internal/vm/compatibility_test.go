package vm

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/leogr/yoloctl/internal/spaceconfig"
)

func TestCheckCommandImage(t *testing.T) {
	problem := errors.New("unavailable")
	for _, tc := range []struct {
		backend, status string
		lookupErr       error
		want            []string
	}{
		{"", "Stopped", nil, []string{"check"}},
		{"lima", "Running", nil, []string{"check"}},
		{"firecracker", "", nil, []string{"lookup"}},
		{"firecracker", "Stopped", nil, []string{"lookup"}},
		{"firecracker", "Paused", nil, []string{"lookup"}},
		{"firecracker", "Running", problem, []string{"lookup"}},
		{"firecracker", "Running", nil, []string{"lookup", "check"}},
	} {
		boot := &spaceconfig.Bootstrap{Name: "fixture", VM: spaceconfig.VMSettings{Backend: tc.backend}}
		var calls []string
		err := CheckCommandImage(t.Context(), boot, func(context.Context, string) (Instance, bool, error) {
			calls = append(calls, "lookup")
			return Instance{Status: tc.status}, tc.status != "", tc.lookupErr
		}, func(context.Context, *spaceconfig.Bootstrap) error {
			calls = append(calls, "check")
			return nil
		})
		if err != tc.lookupErr || !slices.Equal(calls, tc.want) {
			t.Fatalf("%+v: calls %v, error %v", tc, calls, err)
		}
	}
}
