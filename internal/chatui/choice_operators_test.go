package chatui

import (
	"errors"
	"slices"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

func TestChoiceOperatorCatalogCoalescesAndScopesResults(t *testing.T) {
	m, _ := yourCallModel(t)
	var reads []ChoiceOperatorsRequest
	m.opts.LoadChoiceOperators = func(req ChoiceOperatorsRequest) tea.Cmd {
		reads = append(reads, req)
		return nil
	}
	catalog := CatalogMsg{Read: CatalogRead{Link: 1}, Generation: 1, RoomID: "room", DiskID: "disk", Default: "#space",
		Channels: []ChannelInfo{{Name: "#space", ID: "main"}, {Name: "#build", ID: "build"}}}
	m.Update(catalog)
	catalog.Read.Sequence = 1
	m.Update(catalog) // same-generation refresh while the first read is pending
	catalog.Read.Sequence++
	m.Update(catalog)
	if len(reads) != 1 {
		t.Fatalf("concurrent choice operator reads: %v", reads)
	}
	first := reads[0]
	result := func(req ChoiceOperatorsRequest, accounts map[string][]string, err error) ChoiceOperatorsMsg {
		return ChoiceOperatorsMsg{Read: req.Read, RoomID: req.RoomID, DiskID: req.DiskID, Accounts: accounts, Err: err}
	}
	m.Update(result(first, map[string][]string{"main": {"stale"}}, nil))
	if len(reads) != 2 || reads[1].Read.Sequence != first.Read.Sequence+2 || len(m.choiceOperators.accounts) != 0 {
		t.Fatalf("stale result or missed coalescing: %v, %v", reads, m.choiceOperators.accounts)
	}
	m.Update(result(reads[1], map[string][]string{"main": {"coord"}, "build": {"builder"}}, nil))
	q := Message{Account: "worker"}
	if !m.mayClose("#space", q, "coord") || m.mayClose("#space", q, "builder") || m.mayClose("#space", q, "replacement") {
		t.Fatal("account or channel boundary lost")
	}

	catalog.Read.Sequence++
	m.Update(catalog)
	failure := errors.New("optional history unavailable")
	m.Update(result(reads[2], nil, failure))
	if !m.mayClose("#space", q, "coord") {
		t.Fatal("optional failure removed verified history")
	}

	catalog.Read.Sequence++
	m.Update(catalog)
	m.Update(RefreshLinkMsg{Link: 2})
	catalog.Read = CatalogRead{Link: 2}
	m.Update(catalog)
	foreign := result(reads[4], map[string][]string{"main": {"foreign"}}, nil)
	foreign.DiskID = "elsewhere"
	m.Update(result(reads[3], map[string][]string{"main": {"stale"}}, nil))
	m.Update(foreign)
	if !m.mayClose("#space", q, "coord") || m.mayClose("#space", q, "stale") || m.mayClose("#space", q, "foreign") {
		t.Fatal("reconnect applied the wrong link or disk")
	}
	catalog.Channels[1].ID = "replacement-build"
	catalog.Deleted = []string{"build"}
	m.Update(catalog)
	m.Update(result(reads[5], map[string][]string{"build": {"builder"}}, nil))
	if m.mayClose("#build", q, "builder") {
		t.Fatal("replacement channel inherited deleted authority")
	}
	catalog.RoomID = "other"
	m.Update(catalog)
	if m.mayClose("#space", q, "coord") {
		t.Fatal("new room kept the previous room's authority")
	}
}

func TestChoiceOperatorsReopenScannedHistory(t *testing.T) {
	m, requests := holeModel(t)
	var pending ChoiceOperatorsRequest
	m.opts.LoadChoiceOperators = func(req ChoiceOperatorsRequest) tea.Cmd {
		pending = req
		return nil
	}
	m.Update(CatalogMsg{RoomID: "room", DiskID: "disk", Read: CatalogRead{Link: 9}, Generation: 1,
		Default: "#space", Channels: []ChannelInfo{{Name: "#space", ID: "main"}}})
	key := questionKey{"#space", "q"}
	close := Message{ID: "close", Account: "coord", Nick: "coordinator", Text: doneFor("q"), Time: t0.Add(time.Minute)}
	live := m.views["#space"].liveMessages()[0]
	m.loadNewer(key)
	old := (*requests)[len(*requests)-1]
	m.Update(WindowPageMsg{ID: old.ID, Channel: key.channel, Messages: []Message{close, live}})
	if !m.scanCovers(key) || !slices.Contains(rowIDs(m), "#space/q") {
		t.Fatal("unverified mark changed the first scan")
	}
	m.Update(ChoiceOperatorsMsg{Read: pending.Read, RoomID: "room", DiskID: "disk", Accounts: map[string][]string{"main": {"coord"}}})
	if m.scanCovers(key) {
		t.Fatal("verified history did not reopen the earlier scan")
	}
	m.loadNewer(key)
	read := (*requests)[len(*requests)-1]
	if read.ID == old.ID || read.After != key.id {
		t.Fatalf("retry = %+v after %+v", read, old)
	}
	m.Update(WindowPageMsg{ID: read.ID, Channel: key.channel, Messages: []Message{close, live}})
	if slices.Contains(rowIDs(m), "#space/q") || m.yourCallClosed[key].account != "coord" {
		t.Fatal("explicit reread did not retain the now-verified close")
	}
}
