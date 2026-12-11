package managedchat

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCaseCollisionNicknamesRemainUnique(t *testing.T) {
	checkCaseCollisionNicknames(t, &Room{
		Human: Member{ID: NewID(), Name: "person"},
		Members: []Member{
			{ID: NewID(), Name: "PERSON"},
			{ID: NewID(), Name: "Opus"},
			{ID: NewID(), Name: "opus"},
		},
	})
}

func TestCaseCollisionEnrollmentRemainsRenderable(t *testing.T) {
	s, i := fixture(t)
	// Enrollment needs the separate box-data directories that the guest's
	// native disk provides. Test nickname allocation on every filesystem.
	if err := os.Mkdir(filepath.Join(s.Disk, "CaseProbe"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(s.Disk, "caseprobe"), 0o700); os.IsExist(err) {
		t.Skip("enrollment needs a case-sensitive filesystem for box-data/Opus and box-data/opus")
	} else if err != nil {
		t.Fatal(err)
	}
	r := ensure(t, s, i)
	var err error
	r, err = s.EnableRuntime(r.Generation, i)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"PERSON", "Opus", "opus"} {
		id := NewID()
		i.Declarations[name] = id
		r, err = s.Enroll(Box{Name: name, ID: id}, r.Generation, i)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = s.Render(r); err != nil {
			t.Fatal("accepted enrollment poisoned room", name, err)
		}
		if _, err = s.Expected(r); err != nil {
			t.Fatal("status cannot inspect accepted room", err)
		}
	}
	checkCaseCollisionNicknames(t, r)
}

func checkCaseCollisionNicknames(t *testing.T, r *Room) {
	t.Helper()
	nicks, err := RoomNicknames(r)
	if err != nil {
		t.Fatal(err)
	}
	if nicks[r.Human.ID] != "person" || nicks[r.Members[1].ID] != "Opus" {
		t.Fatal("later enrollment stole earlier display identity", nicks)
	}
	for _, m := range []Member{r.Members[0], r.Members[2]} {
		a, _ := AuthAccount(m.ID)
		if nicks[m.ID] != a {
			t.Fatal("no immutable fallback", nicks)
		}
	}
	used := map[string]bool{}
	for _, nick := range nicks {
		folded := strings.ToLower(nick)
		if used[folded] {
			t.Fatal("duplicate nick", nick)
		}
		used[folded] = true
	}
}

func TestDisplayNameCannotOccupyAnotherImmutableFallback(t *testing.T) {
	a, b := Member{ID: NewID(), Name: "human"}, Member{ID: NewID(), Name: "9-invalid-nick"}
	a.Name, _ = AuthAccount(b.ID)
	r := &Room{Human: a, Members: []Member{b}}
	nicks, err := RoomNicknames(r)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range []Member{a, b} {
		account, _ := AuthAccount(m.ID)
		if nicks[m.ID] != account {
			t.Fatal("reserved immutable account was occupied", nicks)
		}
	}
}
