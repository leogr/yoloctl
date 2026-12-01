package chatstream

import (
	"errors"
	"testing"

	"github.com/leogr/yoloctl/internal/managedchat"
)

func TestChannelArchiveRefusesRequestsAndRestoreRequiresJoin(t *testing.T) {
	d, events, requests := deletionFixture(t)
	if err := d.action(Action{ID: "part", Kind: "part", Channel: "#build"}); err != nil {
		t.Fatal(err)
	}
	active := normalizedHeader(d.catalog)
	archived := normalizedHeader(active)
	archived.Generation++
	archived.ArchivedChannels = []managedchat.Channel{archived.Channels[1]}
	archived.Channels = archived.Channels[:1]
	if err := d.refreshCatalog(Catalog{Header: archived}); err != nil {
		t.Fatal(err)
	}
	if err := d.record(selfRecord(d, "PART", "#build", "part")); err != nil {
		t.Fatal(err)
	}
	result, _ := lastEvent(*events, "control")
	if d.control != nil || result.ID != "part" || result.State != "confirmed" || !d.channels["#build"].archived {
		t.Fatalf("late PART did not settle on an archived channel: %+v", result)
	}
	before := len(*requests)
	if err := d.send(Send{ID: "send", Channel: "#build", Text: "closed"}); err != nil {
		t.Fatal(err)
	}
	delivery, _ := lastEvent(*events, "delivery")
	if !errors.Is(delivery.Err, errChannelArchived) {
		t.Fatal("send to archived channel did not receive a definite refusal", delivery)
	}
	d.requestHistory(HistoryRequest{ID: "page", Channel: "#build", Before: "old"}, false)
	page, _ := lastEvent(*events, "history-page")
	if !errors.Is(page.Err, errChannelArchived) {
		t.Fatal("history of archived channel was not refused", page)
	}
	if err := d.action(Action{ID: "pre-restore", Kind: "join", Channel: "#build"}); err != nil {
		t.Fatal(err)
	}
	if len(*requests) != before {
		t.Fatal("requests for archived channel reached the wire")
	}
	active.Generation = archived.Generation + 1
	if err := d.refreshCatalog(Catalog{Header: active}); err != nil {
		t.Fatal(err)
	}
	if got := d.channels["#build"]; got.archived || got.deleted || got.membership != "left" || len(*requests) != before {
		t.Fatalf("restore forgot archive identity or joined automatically: %+v", got)
	}
	if err := d.action(Action{ID: "after-restore", Kind: "join", Channel: "#build"}); err != nil {
		t.Fatal(err)
	}
	if len(*requests) != before+1 || (*requests)[before].Op != "join" {
		t.Fatal("explicit join did not target the restored channel")
	}
}
