package agentbox

import (
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/leogr/yoloctl/internal/boxskills"
	"github.com/leogr/yoloctl/internal/safepath"
)

// ReadPromptRecord distinguishes a pending role from an installed pair. A
// record without its corresponding text is repairable by the same selection.
func ReadPromptRecord(c *Config) (PromptRecord, error) {
	return readPromptRecord(boxskills.Root, c)
}

func readPromptRecord(root string, c *Config) (PromptRecord, error) {
	p, err := loadPromptText(root, c)
	if err != nil || p == nil {
		return PromptRecord{}, err
	}
	_, err = verifyPromptText(c, p)
	p.record.mismatched = err != nil
	return p.record, nil
}

// StagedPrompt is held by the box lock across session retirement. Stage both
// files before touching a running session and publish the record first.
type StagedPrompt struct {
	root         string
	record, text string
}

func StagePromptRole(c *Config) (*StagedPrompt, error) {
	return stagePromptRole(boxskills.Root, c)
}

func stagePromptRole(root string, c *Config) (*StagedPrompt, error) {
	p, err := loadPromptText(root, c)
	if err != nil {
		return nil, err
	}
	if p == nil {
		return nil, promptTextDamaged(c)
	}
	body, err := renderPrompt(p.inputs, c)
	if err != nil {
		return nil, err
	}
	p.record.selectRole(c, body)
	record, err := json.Marshal(p.record)
	if err != nil {
		return nil, err
	}
	s := &StagedPrompt{root: root, record: filepath.Join(p.rel, promptTextRecordFile), text: p.guestRel(boxskills.PromptLeaf)}
	if err = p.writeFile(s.record+".next", record, 0o600); err == nil {
		err = p.writeFile(s.text+".next", body, 0o644)
	}
	if err != nil {
		s.Discard()
		return nil, err
	}
	return s, nil
}

func (s *StagedPrompt) Discard() {
	for _, rel := range []string{s.record, s.text} {
		_ = safepath.RemoveFile(s.root, rel+".next")
	}
}

func (s *StagedPrompt) Publish() error {
	for _, rel := range []string{s.record, s.text} {
		name := filepath.Join(s.root, rel)
		if err := os.Rename(name+".next", name); err != nil {
			return err
		}
		if err := syncPromptTextDirectory(filepath.Dir(name)); err != nil {
			return err
		}
	}
	return nil
}
