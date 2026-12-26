package container

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// The labels with the place's number say which folder it stands for. Without a
// record nothing is guessed.
func TestAPlaceHasItsFolderOnTheLabel(t *testing.T) {
	const folder = "/home/me/a project, called: mounts=1\n\xff,yoloctl.account=other"
	long := strings.Repeat("/"+strings.Repeat("n", 250), 15)
	labels := map[string]string{"yoloctl.mount.7.a": "L2E", "yoloctl.mount.8.b": "L2E", "yoloctl.mount.9.a": "L2", "yoloctl.mount.9.b": "%"}
	for number, name := range []string{folder, folder + "/sub", "relative", "/not/../clean", long} {
		for _, label := range (Place{Folder: name, number: number}).labels() {
			key, value, _ := strings.Cut(label, "=")
			if labels[key] = value; len(label) > 4096 || strings.ContainsAny(value, ", \n") {
				t.Errorf("the label %s=%.40s… has %d bytes", key, value, len(label))
			}
		}
	}
	for source, want := range map[string]string{placesRoot + "/lower/0": folder, placesRoot + "/lower/1": folder + "/sub", placesRoot + "/mounts/0": folder, placesRoot + "/lower/4": long} {
		if place := recordedPlace(source, labels); place == nil || place.Folder != want || place.path() != source {
			t.Errorf("%s stands for %+v", source, place)
		}
	}
	for _, other := range []string{"", folder, placesRoot, placesRoot + "x/lower/0"} {
		if place := recordedPlace(other, labels); place != nil {
			t.Errorf("%q was read as the place %+v", other, place)
		}
	}
	for _, lost := range []string{"/lower", "/lower/2", "/lower/3", "/lower/5", "/lower/7", "/lower/8", "/lower/9", "/lower/x", "/lower/00", "/lower/0/home/me/project"} {
		if place := recordedPlace(placesRoot+lost, labels); place != nil {
			t.Errorf("%q has no record, but was read as %+v", lost, place)
		}
	}
}

// stubPlaces records the mounts and gives failures by folder.
func stubPlaces(t *testing.T, failures map[string]error) *[]string {
	t.Helper()
	mountPlaces, clearPlaces, own := MountPlacesFn, ClearPlacesFn, ownMounts
	t.Cleanup(func() { MountPlacesFn, ClearPlacesFn, ownMounts = mountPlaces, clearPlaces, own })
	var events []string
	MountPlacesFn = func(_ context.Context, space string, places []Place, spare func(Place) bool) error {
		for _, place := range places {
			folder := place.Folder
			err := failures[folder]
			if err == nil {
				events = append(events, "mount "+folder+" of "+space)
			} else if spare == nil || !spare(place) {
				return err
			}
		}
		return nil
	}
	ClearPlacesFn = func(box string) error { events = append(events, "clear "+box); return nil }
	ownMounts = func(do func() error) error {
		events = append(events, "own mounts")
		return do()
	}
	return &events
}

func boxRecord(id string, mounts ...string) string {
	entries := make([]string, len(mounts))
	for i, mount := range mounts {
		source, target, _ := strings.Cut(mount, ">")
		entries[i] = fmt.Sprintf(`{"Type":"bind","Source":%q,"Destination":%q,"RW":true}`, source, target)
	}
	record := strings.Replace(string(inspectArray(nerdctlEntry(id, "lower", "", ""))), `"Mounts":[]`, `"Mounts":[`+strings.Join(entries, ",")+`]`, 1)
	var labels strings.Builder
	for number, folder := range []string{"/home/me/project", "/home/me/other"} {
		for _, label := range (Place{Folder: folder, number: number}).labels() {
			key, value, _ := strings.Cut(label, "=")
			fmt.Fprintf(&labels, "%q:%q,", key, value)
		}
	}
	return strings.Replace(record, `"Labels":{`, `"Labels":{`+labels.String(), 1)
}

const firstPlace, secondPlace = "/run/yoloctl/controller/mounts/lower/0", "/run/yoloctl/controller/mounts/lower/1"

func TestCreateAndRunHandOverPlaces(t *testing.T) {
	id := strings.Repeat("a", 64)
	opts := RunOptions{Name: "lower", Image: "image", Mounts: []Mount{
		{Source: "/home/me/project", Destination: "/workdir/home/me/project", Opened: true},
		{Source: "/etc/policy", Destination: "/policy", ReadOnly: true},
		{Source: "/home/me/project/sub", Destination: "/sub", ReadOnly: true, Opened: true},
	}}
	engines := map[string]func(*Client) error{
		"run":    func(c *Client) error { return c.Run(t.Context(), opts) },
		"create": func(c *Client) error { _, err := c.Create(t.Context(), opts); return err },
	}
	for name, engine := range engines {
		for _, exit := range []string{"0", "19"} {
			t.Run(name+"/"+exit, func(t *testing.T) {
				c, log := nameTargetFixture(t, boxRecord(id))
				t.Setenv("YOLOCTL_TEST_OPERATION_EXIT", exit)
				events := stubPlaces(t, nil)
				err := engine(c)
				if exit != "0" && err == nil {
					t.Fatal("the engine's failure was lost")
				}
				want := []string{"mount /home/me/project of fixture", "mount /home/me/project/sub of fixture", "clear lower"}
				if !slices.Equal(*events, want) {
					t.Fatalf("events %q", *events)
				}
				calls := targetCalls(t, log)
				for _, spec := range []string{
					"--label yoloctl.mount.0.a=L2hvbWUvbWU --label yoloctl.mount.0.b=vcHJvamVjdA -v /run/yoloctl/controller/mounts/lower/0:/workdir/home/me/project ",
					"-v /etc/policy:/policy:ro ",
					"--label yoloctl.mount.1.a=L2hvbWUvbWUvc --label yoloctl.mount.1.b=HJvamVjdC9zdWI -v /run/yoloctl/controller/mounts/lower/1:/sub:ro ",
				} {
					if !strings.Contains(calls, spec) {
						t.Errorf("no %q in %s", spec, calls)
					}
				}
			})
		}
	}
}

func TestStartMountsWhatTheRecordNames(t *testing.T) {
	id := strings.Repeat("a", 64)
	const workdir = firstPlace + ">/workdir/home/me/project"
	for name, test := range map[string]struct {
		record  string
		failure error
		events  []string
		message string
	}{
		"new box": {boxRecord(id, workdir, "/etc/policy>/policy"), nil,
			[]string{"mount /home/me/project of fixture", "clear lower"}, ""},
		"box made before": {boxRecord(id, "/home/me/project>/workdir/home/me/project"), nil, nil, ""},
		"link": {boxRecord(id, workdir), &FolderError{Path: "/home/me/project", Link: "/home/me/project", Target: "/private/project", Share: "/home/me"}, []string{"clear lower"},
			"box lower: the symlink /home/me/project points to \"/private/project\". yoloctl follows only relative symlinks that stay inside the shared folder /home/me. Put the folder back in its place.\n  If you moved the project and the box still has the old path saved, update it for the next start with: yoloctl box edit lower --space fixture"},
		"gone": {boxRecord(id, workdir), &FolderError{Path: "/home/me/project"}, []string{"clear lower"},
			"box lower: \"/home/me/project\" is unavailable in space fixture. Check that it's in place on the computer.\n  If you moved the project and the box still has the old path saved, update it for the next start with: yoloctl box edit lower --space fixture\n  If you replaced or restored the shared folder itself while the space was running, restart the space on the computer when it's safe to stop all its boxes: yoloctl space stop fixture && yoloctl space start fixture"},
		"another failure": {boxRecord(id, workdir), errors.New("mount /home/me/project: out of memory"), []string{"clear lower"},
			"mount /home/me/project: out of memory"},
	} {
		t.Run(name, func(t *testing.T) {
			c, log := nameTargetFixture(t, test.record)
			events := stubPlaces(t, map[string]error{"/home/me/project": test.failure})
			calls := &EngineCalls{}
			err := c.Start(WithEngineCalls(t.Context(), calls), "lower")
			if !slices.Equal(*events, test.events) {
				t.Errorf("events %q, want %q", *events, test.events)
			}
			started := strings.Contains(targetCalls(t, log), "nerdctl start "+id)
			if refused := test.message != ""; started == refused || calls.Started() == refused {
				t.Errorf("container started %v, recorded %v", started, calls.Started())
			}
			if err == nil && test.message == "" {
				return
			}
			if err == nil || err.Error() != test.message {
				t.Errorf("message %v", err)
			}
		})
	}
}

// Every view, the drift check and an operator's paths read the folder itself.
func TestDetailsShowTheFolderInsteadOfThePlace(t *testing.T) {
	c, _ := nameTargetFixture(t, boxRecord(strings.Repeat("a", 64), secondPlace+">/lib", "/etc/policy>/policy", firstPlace+">/data", placesRoot+"/lower/7>/lost"))
	d, err := c.Inspect(t.Context(), "lower")
	if err != nil {
		t.Fatal(err)
	}
	var sources []string
	for _, m := range d.Mounts {
		sources = append(sources, m.Source)
	}
	// The place's number counts, not the order of the mounts.
	if want := []string{"/home/me/other", "/etc/policy", "/home/me/project", placesRoot + "/lower/7"}; !reflect.DeepEqual(sources, want) {
		t.Fatalf("sources %q", sources)
	}
}

func TestCopyArchiveMountsTheBoxFolders(t *testing.T) {
	id := strings.Repeat("a", 64)
	record := boxRecord(id, firstPlace+">/workdir/home/me/project",
		secondPlace+">/workdir/home/me/project/other", "/etc/policy>/policy")
	mounted := []string{"own mounts", "mount /home/me/project of fixture", "mount /home/me/other of fixture"}
	link := &FolderError{Path: "/home/me/other", Link: "/home/me/other", Target: "/x\x1b[2J", Share: "/home/me"}
	for name, test := range map[string]struct {
		record, source string
		failures       map[string]error
		events         []string
		message        string
	}{
		"box made before": {boxRecord(id, "/home/me/project>/data"), "/data", nil, nil, ""},
		"all there":       {record, "/workdir/home/me/project/a", nil, mounted, ""},
		"another folder's link is left out": {record, "/workdir/home/me/project/otherwise", map[string]error{"/home/me/other": link},
			mounted[:2], ""},
		"link": {record, "/workdir/home/me/project/other/a", map[string]error{"/home/me/other": link}, mounted[:2],
			"box lower: the symlink /home/me/other points to \"/x\\x1b[2J\". yoloctl follows only relative symlinks that stay inside the shared folder /home/me. Put the folder back in its place.\n  If you moved the project and the box still has the old path saved, update it for the next start with: yoloctl box edit lower --space fixture"},
		"gone": {record, "/workdir/home/me/project/other", map[string]error{"/home/me/other": &FolderError{Path: "/home/me/other"}}, mounted[:2],
			"box lower: \"/home/me/other\" is unavailable in space fixture. Check that it's in place on the computer.\n  If you moved the project and the box still has the old path saved, update it for the next start with: yoloctl box edit lower --space fixture\n  If you replaced or restored the shared folder itself while the space was running, restart the space on the computer when it's safe to stop all its boxes: yoloctl space stop fixture && yoloctl space start fixture"},
	} {
		t.Run(name, func(t *testing.T) {
			c, log := nameTargetFixture(t, test.record)
			events := stubPlaces(t, test.failures)
			d, err := c.Inspect(t.Context(), "lower")
			if err != nil {
				t.Fatal(err)
			}
			err = c.CopyArchive(t.Context(), d, test.source, &bytes.Buffer{})
			if !slices.Equal(*events, test.events) {
				t.Errorf("events %q, want %q", *events, test.events)
			}
			copied := strings.Contains(targetCalls(t, log), "nerdctl cp -- "+id+":"+test.source+" -")
			if test.message == "" && (err != nil || !copied) {
				t.Errorf("copied %v: %v", copied, err)
			}
			if test.message != "" && (err == nil || err.Error() != test.message || copied) {
				t.Errorf("copied %v, message %v", copied, err)
			}
		})
	}
}

// The sentences that a person reads before a box exists, and for a share that
// the VM did not get.
func TestFolderErrorSentences(t *testing.T) {
	for want, err := range map[string]*FolderError{
		"box web: \"/code/\\x1b[2J\" is unavailable in space work. Check that it's in place on the computer.\n  If you moved the project and the box still has the old path saved, update it for the next start with: yoloctl box edit web --space work\n  If you replaced or restored the shared folder itself while the space was running, restart the space on the computer when it's safe to stop all its boxes: yoloctl space stop work && yoloctl space start work": {Path: "/code/\x1b[2J"},
		"box web: \"/code/lib\" is unavailable in space work. Check that it's in place on the computer.\n  If you moved the project and the box still has the old path saved, update it for the next start with: yoloctl box edit web --space work\n  If you replaced or restored the shared folder itself while the space was running, restart the space on the computer when it's safe to stop all its boxes: yoloctl space stop work && yoloctl space start work":      {Path: "/code/lib"},
		"mount (/code/app) is shared with space work, but the shared folder /code/lib isn't in the VM. Check that /code/lib is a real folder on this computer, then restart the space: yoloctl space stop work && yoloctl space start work":                                                                                                                                                                                                                               {Path: "/code/app", Share: "/code/lib", NotLive: true},
	} {
		if got := RefuseFolder(err, "work", "web", "mount").Error(); got != want {
			t.Errorf("got  %s\nwant %s", got, want)
		}
	}
}

// resolvedTempDir is a temporary folder with no link in its path, as on macOS.
func resolvedTempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}
