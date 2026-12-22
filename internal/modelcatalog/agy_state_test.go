package modelcatalog

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
)

func TestAgySelectionFollowsAccountVersionAndContainer(t *testing.T) {
	root := t.TempDir()
	state, err := OpenAgyState(root)
	if err != nil {
		t.Fatal(err)
	}
	install := func(id, cid, account, version string) AgyInstall {
		t.Helper()
		got, err := state.Install(AgyInstall{Box: id, Declaration: id, Container: cid, Account: account, Version: version})
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	publish := func(target AgyInstall, catalog AgyCatalog, want bool) {
		t.Helper()
		if ok, err := state.Publish(target, "native account", catalog); err != nil || ok != want {
			t.Fatalf("Publish(%+v) = %t, %v, want %t", target, ok, err, want)
		}
	}
	assertModel := func(target AgyInstall, version, want string) {
		t.Helper()
		got, catalog := state.Selection(target)
		if model, ok := catalog.ResolveAgyModel("neon"); !ok || model != want || got.Version != version {
			t.Fatalf("Selection(%+v) = %+v with %q, want %q at %q", target, got, model, want, version)
		}
	}

	const seed = "gemini-4-neon"
	first := install("one", "one-old", "working", "1.5.25")
	sibling := install("two", "two-old", "working", "1.5.25")
	otherAccount := install("three", "three", "separate", "1.5.25")
	assertModel(first, "1.5.25", seed)
	publish(first, AgyCatalog{{ID: "gemini-5-neon"}}, true)
	assertModel(sibling, "1.5.25", "gemini-5-neon")
	assertModel(otherAccount, "1.5.25", seed)

	for _, id := range []string{"", "different-declaration"} {
		other := first
		other.Declaration = id
		assertModel(other, "", seed)
	}

	// A maintenance attempt invalidates the version before installation.
	install("one", "one-old", "working", "")
	assertModel(first, "", seed)
	publish(first, AgyCatalog{{ID: "gemini-9-neon"}}, false)
	updated := install("one", "one-old", "working", "1.5.26")
	assertModel(updated, "1.5.26", seed)
	publish(updated, AgyCatalog{{ID: "gemini-6-neon"}}, true)

	// A sibling recreated from its original image still selects V1.
	recreated := install("two", "two-new", "working", "1.5.25")
	assertModel(recreated, "1.5.25", "gemini-5-neon")
	assertModel(sibling, "", seed)
	publish(sibling, AgyCatalog{{ID: "gemini-9-neon"}}, false)

	state, err = OpenAgyState(root)
	if err != nil {
		t.Fatal(err)
	}
	assertModel(updated, "1.5.26", "gemini-6-neon")
	assertModel(recreated, "1.5.25", "gemini-5-neon")
	assertModel(otherAccount, "1.5.25", seed)

	// An empty or superseded capture leaves the last good table alone.
	reinstalled := install("one", "one-old", "working", "1.5.26")
	publish(updated, AgyCatalog{{ID: "gemini-9-neon"}}, false)
	publish(reinstalled, nil, false)
	assertModel(reinstalled, "1.5.26", "gemini-6-neon")

	if err := state.ForgetAccount("working"); err != nil {
		t.Fatal(err)
	}
	publish(reinstalled, AgyCatalog{{ID: "gemini-9-neon"}}, false)
	freshAccount := install("four", "four", "working", "1.5.25")
	assertModel(freshAccount, "1.5.25", seed)

}

func TestAgySelectionDoesNotWaitForPersistence(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		state, err := OpenAgyState(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		first, err := state.Install(AgyInstall{Box: "first", Container: "one", Account: "owner", Version: "1.5.25"})
		if err != nil {
			t.Fatal(err)
		}
		sibling, err := state.Install(AgyInstall{Box: "sibling", Container: "two", Account: "owner", Version: first.Version})
		if err != nil {
			t.Fatal(err)
		}
		if ok, err := state.Publish(first, "fixture", AgyCatalog{{ID: "gemini-5-neon"}}); err != nil || !ok {
			t.Fatal(ok, err)
		}
		persist := state.persist
		entered, release := make(chan struct{}), make(chan struct{})
		state.persist = func(raw []byte) error {
			close(entered)
			<-release
			return persist(raw)
		}
		published := make(chan error, 1)
		go func() {
			ok, err := state.Publish(first, "fixture", AgyCatalog{{ID: "gemini-6-neon"}})
			if !ok && err == nil {
				err = fmt.Errorf("publish refused the current install")
			}
			published <- err
		}()
		<-entered
		defer func() {
			close(release)
			if err := <-published; err != nil {
				t.Error(err)
			}
			_, catalog := state.Selection(sibling)
			if got, _ := catalog.ResolveAgyModel("neon"); got != "gemini-6-neon" {
				t.Errorf("published model = %q", got)
			}
		}()
		read := make(chan string, 1)
		go func() {
			_, catalog := state.Selection(sibling)
			model, _ := catalog.ResolveAgyModel("neon")
			read <- model
		}()
		synctest.Wait()
		select {
		case got := <-read:
			if got != "gemini-5-neon" {
				t.Errorf("model during persistence = %q", got)
			}
		default:
			t.Error("warm selection waited for persistence")
		}
	})
}

func TestAgyStateRestoresAggregateLargerThanImageMetadata(t *testing.T) {
	root := t.TempDir()
	state, err := OpenAgyState(root)
	if err != nil {
		t.Fatal(err)
	}
	catalog := AgyCatalog{{ID: "gemini-5-neon"}}
	for i := range 15000 {
		catalog = append(catalog, AgyEntry{ID: fmt.Sprintf("gemini-%d-%s", i, strings.Repeat("h", 64))})
	}
	var target AgyInstall
	for version := 1; version <= 16; version++ {
		target, err = state.Install(AgyInstall{Box: "box", Container: "same-cid", Account: "owner", Version: fmt.Sprint(version)})
		if err != nil {
			t.Fatal(err)
		}
		if ok, err := state.Publish(target, "fixture", catalog); err != nil || !ok {
			t.Fatal(ok, err)
		}
	}
	info, err := os.Stat(filepath.Join(root, agyRecordFile))
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() <= ImageMetadataLimit {
		t.Fatalf("aggregate of %d bytes did not cross the old limit", info.Size())
	}
	state, err = OpenAgyState(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, model := range []string{"gemini-5-neon", "gemini-6-neon"} {
		installed, models := state.Selection(target)
		if got, _ := models.ResolveAgyModel("neon"); got != model || installed != target {
			t.Fatalf("restored %q at %+v, want %q at %+v", got, installed, model, target)
		}
		if ok, err := state.Publish(target, "refresh", AgyCatalog{{ID: "gemini-6-neon"}}); err != nil || !ok {
			t.Fatal(ok, err)
		}
	}
}
