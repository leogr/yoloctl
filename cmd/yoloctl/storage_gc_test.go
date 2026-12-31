package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/leogr/yoloctl/internal/agentboximage"
	"github.com/leogr/yoloctl/internal/storagegc"
	"github.com/leogr/yoloctl/internal/vm/guest"
)

func TestAutomaticImageReferencesWithoutMedia(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	seedSetBox(t)
	declared, err := declaredImageReferences("default")
	if err != nil {
		t.Fatal(err)
	}
	for _, extra := range [][]string{nil, {"local/input:one", "local/output:two"}} {
		want := append([]string(nil), declared...)
		want = append(want, extra...)
		got, err := automaticImageReferences(t.Context(), "default", extra, guest.SeedImageIDs)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("references %v, %v, want exactly %v", got, err, want)
		}
	}
}

func TestAutomaticCleanupBeforeFirstDeclaration(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	defer bindCLITestLogger(t, io.Discard)()
	const repo = agentboximage.ComposedImageRepo
	for _, seeded := range []bool{false, true} {
		f := imageGCFixture()
		f.boxes = nil
		f.images = f.images[:2]
		seedIDs := guest.SeedImageIDs
		if seeded {
			seedIDs = func(context.Context) ([]string, error) { return []string{f.images[0].ID}, nil }
		}
		c := storageCollector{
			disk: func() (storagegc.Disk, error) { return storagegc.Disk{Total: 100, Available: 80}, nil },
			images: func(ctx context.Context, extra []string) (int, error) {
				refs, err := automaticImageReferences(ctx, "default", extra, seedIDs)
				if err != nil {
					return 0, err
				}
				return collectImages(ctx, f, refs, io.Discard, false, slog.LevelDebug)
			},
			cache: func(context.Context, uint64) error { return nil },
		}
		want := []string{repo + ":actual"}
		if !seeded {
			want = append(want, repo+":desired")
		}
		if n, err := c.collect(t.Context(), nil); err != nil || n != len(want) || !reflect.DeepEqual(f.removed, want) {
			t.Fatalf("seeded=%t: removed %d %v, %v, want %v", seeded, n, f.removed, err, want)
		}
	}
}

func TestStorageBeforeBuild(t *testing.T) {
	for _, test := range []struct {
		name               string
		initial, recovered uint64
		inventoryErr       bool
		wantErr            bool
		wantCleanup        bool
	}{
		{"healthy", 40, 40, false, false, false},
		{"reclaimed", 5, 30, false, false, true},
		{"shared cache did not free disk", 5, 5, false, true, true},
		{"uncertain inventory", 5, 40, true, true, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				defer bindCLITestLogger(t, io.Discard)()
				start := time.Now()
				available := test.initial
				cleaned, pruned := false, false
				refs := []string{"local/from:latest", "local/output:latest"}
				c := storageCollector{
					disk: func() (storagegc.Disk, error) { return storagegc.Disk{Total: 100, Available: available}, nil },
					images: func(ctx context.Context, extra []string) (int, error) {
						cleaned = true
						if !reflect.DeepEqual(extra, refs) {
							t.Fatal("lost build inputs", extra)
						}
						if _, ok := ctx.Deadline(); ok {
							t.Fatal("cleanup invented a deadline")
						}
						if test.inventoryErr {
							return 0, errors.New("uncertain")
						}
						return 2, nil
					},
					cache: func(_ context.Context, keep uint64) error {
						if keep != 0 {
							t.Fatal("pressure retained unused cache")
						}
						pruned = true
						available = test.recovered
						return nil
					},
				}
				err := c.beforeBuild(t.Context(), refs, io.Discard)
				if (err != nil) != test.wantErr || cleaned != test.wantCleanup {
					t.Fatalf("cleanup=%v, error=%v", cleaned, err)
				}
				if test.inventoryErr && pruned {
					t.Fatal("pruned despite uncertain inventory")
				}
				if test.name == "shared cache did not free disk" && (time.Since(start) != 2*time.Minute || !strings.Contains(err.Error(), "20%")) {
					t.Fatal(time.Since(start), err)
				}
			})
		})
	}
}

func TestStorageBeforeBuildDelayedReclamation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		defer bindCLITestLogger(t, io.Discard)()
		start := time.Now()
		measures := 0
		c := storageCollector{
			disk: func() (storagegc.Disk, error) {
				measures++
				free := uint64(5)
				if time.Since(start) >= 3250*time.Millisecond {
					free = 30
				}
				return storagegc.Disk{Total: 100, Available: free}, nil
			},
			images: func(context.Context, []string) (int, error) { return 1, nil },
			cache:  func(context.Context, uint64) error { return nil },
		}
		if err := c.beforeBuild(t.Context(), nil, io.Discard); err != nil {
			t.Fatal(err)
		}
		if measures < 5 || time.Since(start) != 3300*time.Millisecond {
			t.Fatalf("did not remeasure delayed recovery: %d reads in %s", measures, time.Since(start))
		}
	})
}

func TestStorageBeforeBuildInheritsCallerDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		defer bindCLITestLogger(t, io.Discard)()
		c := storageCollector{
			disk: func() (storagegc.Disk, error) { return storagegc.Disk{Total: 100, Available: 5}, nil },
			images: func(ctx context.Context, _ []string) (int, error) {
				<-ctx.Done()
				return 0, errors.New("signal: killed")
			},
			cache: func(context.Context, uint64) error { t.Fatal("pruned incomplete inventory"); return nil },
		}
		caller, stop := context.WithTimeout(t.Context(), 45*time.Second)
		defer stop()
		start := time.Now()
		err := c.beforeBuild(caller, nil, io.Discard)
		if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) != 45*time.Second {
			t.Fatal(time.Since(start), err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if err := c.beforeBuild(ctx, nil, io.Discard); !errors.Is(err, context.Canceled) || strings.Contains(err.Error(), "budget") {
			t.Fatalf("user cancellation reported as shortage: %v", err)
		}
	})
}

func TestStorageIdleCleanupKeepsBudget(t *testing.T) {
	for _, removed := range []int{0, 1} {
		pruned := false
		c := storageCollector{
			disk:   func() (storagegc.Disk, error) { return storagegc.Disk{Total: 100, Available: 40}, nil },
			images: func(context.Context, []string) (int, error) { return removed, nil },
			cache: func(_ context.Context, keep uint64) error {
				pruned = true
				if keep != 10 {
					t.Fatal(keep)
				}
				return nil
			},
		}
		if n, err := c.collect(t.Context(), nil); n != removed || err != nil || pruned != (removed > 0) {
			t.Fatalf("removed=%d, pruned=%v, %v", n, pruned, err)
		}
	}
}

func TestStorageCleanupReportsPartialRemovalOnEachFailure(t *testing.T) {
	for _, phase := range []struct {
		name, causeLine string
	}{
		{"image", "storage cleanup stopped: remove image B: context canceled"},
		{"cache", "prune unused build cache: context canceled"},
		{"disk", "context canceled"},
	} {
		t.Run(phase.name, func(t *testing.T) {
			for _, removed := range []int{0, 1, 2} {
				read := 0
				c := storageCollector{
					disk: func() (storagegc.Disk, error) {
						read++
						if phase.name == "disk" && read == 2 {
							return storagegc.Disk{}, context.Canceled
						}
						return storagegc.Disk{Total: 100, Available: 5}, nil
					},
					images: func(context.Context, []string) (int, error) {
						if phase.name == "image" {
							return removed, fmt.Errorf("remove image B: %w", context.Canceled)
						}
						return removed, nil
					},
					cache: func(context.Context, uint64) error {
						if phase.name == "cache" {
							return context.Canceled
						}
						return nil
					},
				}
				want := phase.causeLine
				switch removed {
				case 1:
					want += " (1 image already removed)"
				case 2:
					want += " (2 images already removed)"
				}
				n, err := c.collect(t.Context(), nil)
				if n != removed || !errors.Is(err, context.Canceled) || err.Error() != want {
					t.Errorf("removed %d: collect returned %d and %v, want %q wrapping cancellation", removed, n, err, want)
				}
			}
		})
	}
}

func TestStorageBeforeBuildKeepsKnownRemovalsOnCallerCancellation(t *testing.T) {
	for _, test := range []struct {
		name      string
		removed   int
		during    string
		cancelRun bool
		want      string
	}{
		{"second image", 1, "image", true, "context canceled (1 image already removed)"},
		{"cache after a removal", 1, "cache", true, "context canceled (1 image already removed)"},
		{"first image", 0, "image", true, "context canceled"},
		{"live caller", 1, "image", false, "storage cleanup stopped: remove image B: signal: killed (1 image already removed)"},
	} {
		t.Run(test.name, func(t *testing.T) {
			defer bindCLITestLogger(t, io.Discard)()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			killed := errors.New("signal: killed")
			stop := func() error {
				if test.cancelRun {
					cancel()
				}
				return killed
			}
			c := storageCollector{
				disk: func() (storagegc.Disk, error) {
					return storagegc.Disk{Total: 100, Available: 5}, nil
				},
				images: func(context.Context, []string) (int, error) {
					if test.during == "image" {
						return test.removed, fmt.Errorf("remove image B: %w", stop())
					}
					return test.removed, nil
				},
				cache: func(context.Context, uint64) error {
					if test.during != "cache" {
						t.Fatal("pruned after image removal failed")
					}
					return stop()
				},
			}
			err := c.beforeBuild(ctx, nil, io.Discard)
			wantCause := killed
			if test.cancelRun {
				wantCause = context.Canceled
			}
			if !errors.Is(err, wantCause) || err.Error() != test.want {
				t.Fatalf("preflight error = %v, want %q wrapping %v", err, test.want, wantCause)
			}
			var stderr bytes.Buffer
			if status := controllerInternalStatus(&stderr, err); status != exitRuntime || stderr.String() != "Error: "+test.want+"\n" {
				t.Fatalf("worker status = %d, stderr = %q", status, stderr.String())
			}
		})
	}
}

// Cancellation during reclamation and just as it succeeds must preserve the
// completed image removals in the worker's error.
func TestStorageBeforeBuildKeepsKnownRemovalsDuringReclamation(t *testing.T) {
	for _, tc := range []struct {
		name      string
		removed   int
		reclaimed bool
		want      string
	}{
		{name: "after two removals", removed: 2, want: "context canceled (2 images already removed)"},
		{name: "no removals", want: "context canceled"},
		{name: "after reclamation", removed: 1, reclaimed: true, want: "context canceled (1 image already removed)"},
		{name: "after reclamation without removals", reclaimed: true, want: "context canceled"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				defer bindCLITestLogger(t, io.Discard)()
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				start := time.Now()
				cleaned, pruned := false, false
				c := storageCollector{
					disk: func() (storagegc.Disk, error) {
						free := uint64(5)
						// The initial and cleanup measurements happen at time zero.
						// Cancel on the first delayed read and optionally report
						// sufficient space to leave the wait via its condition.
						if time.Since(start) >= 100*time.Millisecond {
							cancel()
							if tc.reclaimed {
								free = 30
							}
						}
						return storagegc.Disk{Total: 100, Available: free}, nil
					},
					images: func(context.Context, []string) (int, error) {
						cleaned = true
						return tc.removed, nil
					},
					cache: func(context.Context, uint64) error {
						pruned = true
						return nil
					},
				}
				err := c.beforeBuild(ctx, nil, io.Discard)
				if !cleaned || !pruned || time.Since(start) != 100*time.Millisecond {
					t.Fatalf("did not cancel during reclamation: cleaned=%v pruned=%v time=%s", cleaned, pruned, time.Since(start))
				}
				if !errors.Is(err, context.Canceled) || err.Error() != tc.want {
					t.Fatalf("preflight error = %v, want %q", err, tc.want)
				}
				var stderr bytes.Buffer
				if status := controllerInternalStatus(&stderr, err); status != exitRuntime || stderr.String() != "Error: "+tc.want+"\n" {
					t.Fatalf("worker status = %d, stderr = %q", status, stderr.String())
				}
			})
		})
	}
}
