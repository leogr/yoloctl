package vm

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/leogr/yoloctl/internal/vmapi"
)

type bootRecorder struct {
	blank, format bool
	blankErr      error
	events        []string
	mounts        []Mount
	disk          string
}

func (r *bootRecorder) AccountDiskBlank(context.Context, string) (bool, error) {
	r.events = append(r.events, "blank")
	return r.blank, r.blankErr
}

func (r *bootRecorder) CreateWithSpec(_ context.Context, _ string, spec Spec) error {
	r.events = append(r.events, "create")
	r.mounts, r.disk, r.format = slices.Clone(spec.Mounts), spec.DiskID, spec.Format
	return nil
}

func (r *bootRecorder) SetInstanceMounts(_ string, mounts []Mount) error {
	r.events = append(r.events, "mounts")
	r.mounts = slices.Clone(mounts)
	return nil
}

func (r *bootRecorder) SetAccountDisk(_, disk string, format bool) error {
	r.events = append(r.events, "disk")
	r.disk, r.format = disk, format
	return nil
}

func (r *bootRecorder) SetResources(context.Context, string, Resources) error {
	r.events = append(r.events, "resources")
	return nil
}

func (r *bootRecorder) Start(context.Context, string) error {
	r.events = append(r.events, "boot")
	return nil
}

func TestBootFormatPermission(t *testing.T) {
	unreadable := errors.New("unreadable disk")
	for _, path := range []string{"new", "stopped", "retained"} {
		for _, tc := range []struct {
			name           string
			pending, blank bool
			uuid           string
			err            error
			probe, format  bool
		}{
			{"pending blank", true, true, "", nil, true, true},
			{"pending with data", true, false, "", nil, true, false},
			{"unknown blank state", true, true, "", unreadable, true, false},
			{"initialized", false, true, "saved", nil, false, false},
			{"no authority", false, true, "", nil, false, false},
			{"UUID present", true, true, "saved", nil, false, false},
		} {
			t.Run(path+"/"+tc.name, func(t *testing.T) {
				boot := &spaceconfig.Bootstrap{Name: "fixture", DiskID: "data", DiskUUID: tc.uuid,
					Initializing: tc.pending, VM: spaceconfig.VMSettings{Backend: "lima", NestedVirtualization: "off"}}
				r := &bootRecorder{blank: tc.blank, blankErr: tc.err}
				b := Boot{
					Machine:   r,
					HostFacts: func() vmapi.NestedHostFacts { return vmapi.NestedHostFacts{OS: "linux"} },
					Step:      func(ctx context.Context, _ string, run func(context.Context) error) error { return run(ctx) },
					RecheckFolders: func(context.Context, *spaceconfig.Bootstrap) error {
						r.events = append(r.events, "recheck")
						return nil
					},
				}
				mounts := []Mount{{Location: "/project", Writable: true}, {Location: "/catalog", MountPoint: "/catalogue", Uncached: true}}
				var err error
				if path == "retained" {
					err = b.StartRetained(t.Context(), boot, slices.Clone(mounts))
				} else {
					err = b.Start(t.Context(), boot, slices.Clone(mounts), path == "stopped")
				}
				var want []string
				if tc.probe && path != "retained" {
					want = append(want, "blank")
					if tc.err != nil {
						if !errors.Is(err, tc.err) || !slices.Equal(r.events, want) {
							t.Fatalf("unknown blank state: %v, events %v", err, r.events)
						}
						return
					}
				}
				if path == "new" {
					want = append(want, "create")
				} else {
					want = append(want, "mounts", "disk")
				}
				want = append(want, "resources", "recheck", "boot")
				if err != nil || !slices.Equal(r.events, want) || r.disk != boot.DiskID ||
					r.format != (tc.format && path != "retained") || !slices.Equal(r.mounts, mounts) {
					t.Fatalf("boot: %+v, error %v, want %v", r, err, want)
				}
			})
		}
	}
}
