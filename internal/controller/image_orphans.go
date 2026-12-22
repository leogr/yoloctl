package controller

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"regexp"
	"strings"

	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/logging"
	"github.com/leogr/yoloctl/internal/safepath"
	"github.com/leogr/yoloctl/pkg/prettylog"
)

type ImageOrphan struct {
	DiskID  string     `json:"disk_id"`
	Phase   ImagePhase `json:"image"`
	Outcome string     `json:"execution_outcome"`
}

var writeImageOrphan = safepath.WriteFile

// writerTempName is the temporary file safepath's writers create beside a
// target before renaming it: ".yoloctl-", 32 lowercase hex digits, ".tmp"
// (internal/safepath/safepath_test.go pins that format). It is matched here
// so that the writer itself, which the OpenShell helper and the VM start
// program link, stays unchanged.
var writerTempName = regexp.MustCompile(`^\.yoloctl-[0-9a-f]{32}\.tmp$`)

// WriterLeftover reports the regular temporary file of a safepath writer that
// was killed before its rename. It was never published, so a reader that knows
// every name in its folder skips it.
func WriterLeftover(entry fs.DirEntry) bool {
	return entry.Type().IsRegular() && writerTempName.MatchString(entry.Name())
}

func (s Receipts) SaveImageOrphan(r Receipt) error {
	if r.Image == nil || !r.abandonedImage() || !r.Image.Residual {
		return errors.New("orphan requires abandoned private image evidence")
	}
	dir, err := PrivateDir(s.Dir, "image-orphans")
	if err != nil {
		return err
	}
	fact := ImageOrphan{DiskID: r.DiskID, Phase: *r.Image, Outcome: "unknown"}
	fact.Phase.OrphanRecorded = true
	raw, err := json.Marshal(fact)
	if err != nil {
		return err
	}
	if err = writeImageOrphan(dir, r.ID+".json", raw, 0600); err != nil {
		return err
	}
	logging.L().Warn(fmt.Sprintf("image preparation %s abandoned: slot released; leftover build work may still use CPU, memory or disk; no acknowledgment required", r.ID), prettylog.Actor(logging.Builder))
	return nil
}
func (s Receipts) ImageOrphans() ([]ImageOrphan, error) {
	dir := s.Dir + "/image-orphans"
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var facts []ImageOrphan
	for _, entry := range entries {
		if WriterLeftover(entry) {
			// A SaveImageOrphan killed before its rename leaves this regular
			// file; the receipt list skips the same leftovers among the
			// receipts. Any other entry stays refused.
			continue
		}
		if !strings.HasSuffix(entry.Name(), ".json") {
			return nil, errors.New("unexpected image orphan entry")
		}
		raw, err := safepath.ReadFile(dir, entry.Name(), MaxDocument)
		if err != nil {
			return nil, err
		}
		var fact ImageOrphan
		if err := decodeStrict(bytes.TrimSpace(raw), &fact); err != nil {
			return nil, err
		}
		p := fact.Phase
		if layout.ValidateIdentity(fact.DiskID) != nil || p.PrivateVersion != 1 || p.JobID+".json" != entry.Name() || p.AbandonedAt.IsZero() || !p.Residual || fact.Outcome != "unknown" {
			return nil, errors.New("invalid image orphan evidence")
		}
		r := Receipt{ID: p.JobID, Method: "image.job", ProofVersion: 2, Scope: &Scope{Writes: []Resource{inputResource(p.StableInput), {Kind: ResourceImages, Name: p.PreparedRef}}}}
		if err := p.validate(r); err != nil {
			return nil, err
		}
		facts = append(facts, fact)
	}
	return facts, nil
}

// RemoveEndedImageOrphans removes the records of earlier VM starts: no build
// work survives one. A record of this start, of another disk or without a
// valid boot identity stays, and an unreadable one is an error.
func (s *Server) RemoveEndedImageOrphans(boot string) error {
	if !imageBootIdentity(boot) {
		return errors.New("verified image boot identity unavailable")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	facts, err := s.Receipts.ImageOrphans()
	if err != nil {
		return err
	}
	for _, fact := range facts {
		if fact.DiskID != s.DiskID || !imageBootIdentity(fact.Phase.Incarnation) || fact.Phase.Incarnation == boot {
			continue
		}
		if err := safepath.RemoveFile(s.Receipts.Dir+"/image-orphans", fact.Phase.JobID+".json"); err != nil {
			return err
		}
	}
	return nil
}
