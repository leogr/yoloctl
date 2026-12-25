//go:build linux

package observe

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// rotationSteps are the places in a read where the writer can start its next
// file and remove its oldest: after the listing, before a listed file is
// opened, and between a file's opening and its check.
var rotationSteps = []string{"after the listing", "before the opening", "while it is open"}

// rotateDuring calls rotate at one step of each read of file k.
func rotateDuring(t *testing.T, f *fakeRoot, step string, k uint64, rotate func()) {
	names, file := listEventNames, readEventsFile
	t.Cleanup(func() { listEventNames, readEventsFile = names, file })
	listEventNames = func(fd, limit int) ([]string, error) {
		listed, err := names(fd, limit)
		if step == rotationSteps[0] {
			rotate()
		}
		return listed, err
	}
	readEventsFile = func(root, rel string, limit int64) ([]byte, os.FileInfo, error) {
		due := filepath.Base(rel) == eventsName(k)
		if due && step == rotationSteps[1] {
			rotate()
		}
		if !due || step != rotationSteps[2] {
			return file(root, rel, limit)
		}
		open, err := os.Open(filepath.Join(root, rel))
		if err != nil {
			return nil, nil, err
		}
		defer func() { _ = open.Close() }()
		data, err := os.ReadFile(open.Name())
		if err != nil {
			return nil, nil, err
		}
		rotate()
		info, err := open.Stat()
		return data, info, err
	}
}

// A rotation in the middle of a read is no damage: the read starts over from
// the same position, and that clean read alone decides about a gap.
func TestARotationDuringAReadIsNoDamage(t *testing.T) {
	for _, step := range rotationSteps {
		for _, tc := range []struct {
			name   string
			saved  uint64 // the file that holds the saved position
			health Health
			lines  int
		}{{"position in the kept file", 1, HealthOK, 2}, {"position in the removed file", 0, HealthGap, 3}} {
			if step != rotationSteps[0] && tc.saved != 0 {
				continue // a file before the position is listed but not opened
			}
			t.Run(step+", "+tc.name, func(t *testing.T) {
				f := preparedGen(t, 1)
				for k := range tc.saved + 1 {
					writeEvents(t, f, 1, k, event("Stop", ""))
				}
				saved := read(t, f, 1, Cursor{}).Cursor
				writeEvents(t, f, 1, 1, event("Stop", ""))
				rotated := false
				rotateDuring(t, f, step, 0, func() {
					if !rotated {
						rotated = true
						writeEvents(t, f, 1, 2, event("Stop", ""))
						if tc.saved == 0 {
							writeEvents(t, f, 1, 2, event("Stop", ""))
						}
						if err := os.Remove(filepath.Join(f.dir, genName(1), eventsName(0))); err != nil {
							t.Fatal(err)
						}
					}
				})
				res := read(t, f, 1, saved)
				if !rotated || res.Health != tc.health || len(res.Observations) != tc.lines || res.Rejected != 0 || res.Cursor.K != 2 {
					t.Fatalf("rotated %v: %+v, want %s and %d lines", rotated, res, tc.health, tc.lines)
				}
			})
		}
	}
}

// If each try meets a rotation, there is no result that could be saved.
func TestReadsThatKeepMeetingARotationGiveNoResult(t *testing.T) {
	for _, step := range rotationSteps {
		t.Run(step, func(t *testing.T) {
			f := preparedGen(t, 1)
			path := writeEvents(t, f, 1, 0, event("Stop", ""))
			tries := 0
			rotateDuring(t, f, step, 0, func() {
				tries++
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			})
			list := listEventNames
			listEventNames = func(fd, limit int) ([]string, error) {
				writeEvents(t, f, 1, 0, event("Stop", ""))
				return list(fd, limit)
			}
			res, err := Read(f.dir, 1, Cursor{}, os.Getuid(), time.Unix(100, 0))
			if !errors.Is(err, ErrUnavailable) || len(res.Observations) != 0 || res.Cursor != (Cursor{Generation: 1}) || tries != 2 {
				t.Fatalf("after %d tries: %+v %v", tries, res, err)
			}
		})
	}
}
