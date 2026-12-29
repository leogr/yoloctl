package agentbox

import (
	"bytes"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/leogr/yoloctl/internal/imagename"
	"github.com/leogr/yoloctl/internal/strictyaml"
)

const wantEphemeralSourceRefusal = "An ephemeral workdir cannot have a source: yoloctl always uses the box's own folder. Remove the source line under workdir. To use a host folder, set mode to host."

// c002090ed wrote both fixtures: "own" names the box's own folder, as every
// box it created does, "other" was edited to another one.
func storedEphemeral(t *testing.T, name string) []byte {
	t.Helper()
	raw, err := os.ReadFile("testdata/ephemeral-" + name + "-c002090ed.yaml")
	if err != nil {
		t.Fatal(err)
	}
	// Exercise the real v1 conversion before testing the current parser.
	current, err := upgradeSchema(raw)
	if err != nil {
		t.Fatal(err)
	}
	// The old base name is a reason of its own to rewrite a declaration.
	return bytes.Replace(current, []byte(imagename.OldBase), []byte(imagename.Base), 1)
}

func TestStoredEphemeralSourceIsIgnored(t *testing.T) {
	own, other := string(storedEphemeral(t, "own")), string(storedEphemeral(t, "other"))
	for name, tc := range map[string]struct{ raw, folder, ignored string }{
		"own folder":           {own, "/var/lib/yoloctl/agentboxes/own", ""},
		"own folder, unclean":  {strings.Replace(own, "agentboxes/own", "agentboxes//own/", 1), "/var/lib/yoloctl/agentboxes/own", ""},
		"other folder":         {other, "/var/lib/yoloctl/agentboxes/other", "/srv/elsewhere"},
		"relative":             {strings.Replace(other, "/srv/elsewhere", "elsewhere", 1), "/var/lib/yoloctl/agentboxes/other", "elsewhere"},
		"another box's folder": {strings.Replace(other, "/srv/elsewhere", "/var/lib/yoloctl/agentboxes/own", 1), "/var/lib/yoloctl/agentboxes/other", "/var/lib/yoloctl/agentboxes/own"},
		"canonical":            {strings.Replace(own, "    source:", "    canonical: /etc\n    source:", 1), "/var/lib/yoloctl/agentboxes/own", ""},
		"no source":            {strings.Replace(other, "    source: /srv/elsewhere\n", "", 1), "/var/lib/yoloctl/agentboxes/other", ""},
	} {
		t.Run(name, func(t *testing.T) {
			c, err := ParseManifest([]byte(tc.raw))
			if err != nil {
				t.Fatal(err)
			}
			if err := c.Validate(); err != nil {
				t.Fatal(err)
			}
			if c.Workdir != NewEphemeralWorkdir() || c.WorkdirSource() != tc.folder || c.IgnoredWorkdirSource() != tc.ignored {
				t.Fatalf("workdir %+v, folder %q, ignored %q", c.Workdir, c.WorkdirSource(), c.IgnoredWorkdirSource())
			}
			raw, err := strictyaml.Marshal(c)
			if err != nil || !strings.Contains(string(raw), "workdir:\n    mode: ephemeral\n") || strings.Contains(string(raw), "source:") || strings.Contains(string(raw), "canonical:") {
				t.Fatalf("next save (%v):\n%s", err, raw)
			}
			// The stored line alone is no reason for an upgrade to rewrite it.
			projection, err := ProjectUpgradeManifest([]byte(tc.raw), nil, false)
			if err != nil || projection.Changed || projection.Config.WorkdirSource() != tc.folder {
				t.Fatalf("upgrade projection %+v: %v", projection, err)
			}
			// The upgrade's tolerant decoder drops the path too.
			projection, err = ProjectUpgradeManifest([]byte(tc.raw+"retired_setting: true\n"), nil, false)
			if err != nil || !projection.Changed || projection.Config.Workdir != NewEphemeralWorkdir() || projection.Config.IgnoredWorkdirSource() != tc.ignored {
				t.Fatalf("tolerant upgrade projection %+v: %v", projection, err)
			}
		})
	}
}

func TestEditedEphemeralWorkdirRefusesAnySource(t *testing.T) {
	own := string(storedEphemeral(t, "own"))
	const line = "    source: /var/lib/yoloctl/agentboxes/own\n"
	host := "    mode: host\n    source: /project\n    canonical: /project\n"
	for name, raw := range map[string]string{
		"own folder":        own,
		"other folder":      string(storedEphemeral(t, "other")),
		"empty":             strings.Replace(own, line, "    source: \"\"\n", 1),
		"null":              strings.Replace(own, line, "    source:\n", 1),
		"host to ephemeral": strings.Replace(own, "    mode: ephemeral\n"+line, strings.Replace(host, "mode: host", "mode: ephemeral", 1), 1),
		"alias":             strings.Replace(own, "    mode: ephemeral\n"+line, "    <<: {source: /etc}\n    mode: ephemeral\n", 1),
	} {
		t.Run(name, func(t *testing.T) {
			_, err := ParseEditedManifest([]byte(raw))
			if !errors.As(err, new(EphemeralSourceError)) || err.Error() != wantEphemeralSourceRefusal {
				t.Fatalf("got %v", err)
			}
		})
	}
	for name, raw := range map[string]string{
		"mode only":                 strings.Replace(own, line, "", 1),
		"source removed after host": strings.Replace(own, line, "    canonical: /project\n", 1),
		"host":                      strings.Replace(own, "    mode: ephemeral\n"+line, host, 1),
	} {
		t.Run(name, func(t *testing.T) {
			c, err := ParseEditedManifest([]byte(raw))
			if err != nil {
				t.Fatal(err)
			}
			if !c.Workdir.IsHost() && c.Workdir != NewEphemeralWorkdir() || c.Workdir.IsHost() && c.WorkdirSource() != "/project" {
				t.Fatalf("workdir %+v", c.Workdir)
			}
		})
	}
}

// The editor's copy differs from the stored bytes by the one line an edit may
// not hold, whether or not the rest can be read.
func TestEditableManifestLeavesOutOnlyTheEphemeralSource(t *testing.T) {
	own := string(storedEphemeral(t, "own"))
	const line = "    source: /var/lib/yoloctl/agentboxes/own\n"
	unreadable := "# kept\n" + own + "retired_setting: true\n"
	for raw, want := range map[string]string{
		own:        strings.Replace(own, line, "", 1),
		unreadable: strings.Replace(unreadable, line, "", 1),
		strings.Replace(own, "    mode: ephemeral\n"+line, line+"    mode: ephemeral\n", 1): strings.Replace(own, line, "", 1),
	} {
		if got := string(EditableManifest([]byte(raw))); got != want || got == raw {
			t.Errorf("%q\nbecame\n%q", raw, got)
		}
	}
	for _, raw := range []string{
		"name: [", "", "workdir:\n",
		strings.Replace(own, line, "", 1),
		strings.Replace(own, "    mode: ephemeral\n"+line, "    mode: host\n    source: /p\n    canonical: /p\n", 1),
		strings.Replace(own, line, "", 1) + "mounts:\n    - source: /p\n      target: /q\n",
	} {
		if got := string(EditableManifest([]byte(raw))); got != raw {
			t.Errorf("%q\nbecame\n%q", raw, got)
		}
	}
}

// yoloctl never wrote these forms, a person's file can hold them.
func TestEditableManifestReadsEveryFormOfASource(t *testing.T) {
	own := string(storedEphemeral(t, "own"))
	const stored = "    mode: ephemeral\n    source: /var/lib/yoloctl/agentboxes/own\n"
	for name, workdir := range map[string]string{
		"one line":       "workdir: {mode: ephemeral, source: /srv/old}\n",
		"block":          "workdir:\n    mode: ephemeral\n    source: |-\n        /srv/old\n        folder\n",
		"several lines":  "workdir:\n    source: /srv/old\n        folder\n    mode: ephemeral\n",
		"quoted":         "workdir:\n    mode: ephemeral\n    source: \"/srv/old\"\n",
		"with a comment": "workdir:\n    mode: ephemeral\n    source: /srv/old # mine\n",
		"no value":       "workdir:\n    mode: ephemeral\n    source:\n",
	} {
		t.Run(name, func(t *testing.T) {
			raw := strings.Replace(own, "workdir:\n"+stored, workdir, 1)
			if raw == own {
				t.Fatal("the fixture has another workdir")
			}
			copied := string(EditableManifest([]byte(raw + "retired_setting: true\n")))
			if !strings.Contains(copied, "retired_setting: true\n") {
				t.Fatalf("lost another setting:\n%s", copied)
			}
			got, err := ParseEditedManifest([]byte(strings.Replace(copied, "retired_setting: true\n", "unconfined_network: true\n", 1)))
			if err != nil {
				t.Fatalf("%v:\n%s", err, copied)
			}
			want, err := ParseManifest([]byte(own))
			if err != nil {
				t.Fatal(err)
			}
			want.UnconfinedNetwork = true
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("got %+v\nwant %+v", got, want)
			}
		})
	}
}

// YAML also counts a lone CR and three Unicode characters as line breaks, and
// reads UTF-16.
func TestEditableManifestReadsEveryLineBreak(t *testing.T) {
	own := string(storedEphemeral(t, "own"))
	want, err := ParseManifest([]byte(own))
	if err != nil {
		t.Fatal(err)
	}
	utf16le := "\xff\xfe"
	for _, unit := range utf16.Encode([]rune(strings.ReplaceAll(own, "\n", "\u2028"))) {
		utf16le += string([]byte{byte(unit), byte(unit >> 8)})
	}
	for name, raw := range map[string]string{
		"UTF-16":  utf16le,
		"CR":      strings.ReplaceAll(own, "\n", "\r"),
		"CRLF":    strings.ReplaceAll(own, "\n", "\r\n"),
		"mixed":   "# a\r# b\n" + own,
		"unicode": "# a\u2028# b\u2029# c\u0085# d\n" + own,
	} {
		t.Run(name, func(t *testing.T) {
			copied := EditableManifest([]byte(raw))
			got, err := ParseEditedManifest(copied)
			if err != nil || !reflect.DeepEqual(got, want) {
				t.Fatalf("got %+v (%v)\nwant %+v\ncopy %q", got, err, want, copied)
			}
		})
	}
}

// A path that reaches a Config without the decoder selects nothing either.
func TestEphemeralBindUsesOnlyTheBoxFolder(t *testing.T) {
	c := &Config{Name: "coder", Space: "default", Image: "img:1", Agent: "none", Account: "none",
		Workdir: Workdir{Mode: WorkdirModeEphemeral, Source: "/srv/elsewhere", Canonical: "/srv/canonical"}}
	mounts, err := buildMounts(c)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, m := range mounts {
		if strings.HasPrefix(m.Source, "/srv/") {
			t.Fatalf("a declared path is bound: %+v", m)
		}
		found = found || m.Source == "/var/lib/yoloctl/agentboxes/coder" && m.Destination == "/workdir"
	}
	if !found {
		t.Fatalf("own folder is not bound: %+v", mounts)
	}
}

// A container created with another folder keeps it until it is replaced: the
// change still asks for a recreate.
func TestEphemeralDriftFromAnotherFolderNeedsRecreate(t *testing.T) {
	c, err := ParseManifest(storedEphemeral(t, "other"))
	if err != nil {
		t.Fatal(err)
	}
	actual := ActualState{Exists: true, Image: c.Image, WorkdirSource: "/srv/elsewhere", WorkdirDest: "/workdir"}
	if got := causeReason(Diff(c, actual, c.Image, nil).RecreateCauses, "workdir-source"); got != "workdir source: /srv/elsewhere -> /var/lib/yoloctl/agentboxes/other" {
		t.Fatalf("reason %q", got)
	}
	actual.WorkdirSource = "/var/lib/yoloctl/agentboxes/other"
	if got := causeReason(Diff(c, actual, c.Image, nil).RecreateCauses, "workdir-source"); got != "" {
		t.Fatalf("a box in its own folder drifts: %q", got)
	}
}

// An edit can save a workdir with a path and no mode. The launch refuses it;
// its path must not reach a mount on any other way either.
func TestWorkdirWithoutAModeSelectsNoFolder(t *testing.T) {
	c := &Config{Name: "own", Workdir: Workdir{Source: "/srv/elsewhere", Canonical: "/srv/elsewhere"}}
	if got := c.WorkdirSource(); got != "" {
		t.Fatalf("WorkdirSource = %q", got)
	}
	c.Workdir.Mode = WorkdirModeHost
	if got := c.WorkdirSource(); got != "/srv/elsewhere" {
		t.Fatalf("host WorkdirSource = %q", got)
	}
}
