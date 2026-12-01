package hostdefinitions

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"

	"github.com/leogr/yoloctl/internal/boxtemplate"
	"github.com/leogr/yoloctl/internal/hostcatalog"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/safepath"
)

const receiptDirectory = ".host-imports"

type itemIdentity struct {
	Key
	SHA256 string `json:"sha256"`
}

type publication struct {
	Key
	Previous string `json:"previous_sha256,omitempty"`
	Incoming string `json:"incoming_sha256"`
	Stage    string `json:"stage"`
	Status   string `json:"status"`
}

const (
	pending    = "pending"
	publishing = "publishing"
	published  = "published"
	restoring  = "restoring"
	restored   = "restored"
	preserved  = "preserved"
)

type Receipt struct {
	Version      int            `json:"version"`
	Space        string         `json:"space"`
	Scope        string         `json:"scope_sha256"`
	ID           string         `json:"id"`
	DiskID       string         `json:"disk_id"`
	State        string         `json:"state"`
	Plan         Plan           `json:"plan"`
	Local        []itemIdentity `json:"local"`
	Publications []publication  `json:"publications"`
}

func receiptPath(space string) string { return filepath.Join(receiptDirectory, space+".json") }

func (r *Receipt) Path(root string) string { return filepath.Join(root, receiptPath(r.Space)) }

func (r *Receipt) Pending() bool { return r.State == pending || r.State == restoring }

func (r *Receipt) stagePath(i int, loc location) string {
	name := ".yoloctl-host-import-" + r.ID + "-" + strconv.Itoa(i)
	return filepath.Join(filepath.Dir(loc.path), name)
}

// LoadReceipt reads one host receipt without following a receipt symlink.
func LoadReceipt(root, space string) (*Receipt, error) {
	if err := layout.ValidateName("space", space); err != nil {
		return nil, err
	}
	raw, err := safepath.ReadFile(root, receiptPath(space), maxDefinitions)
	if err != nil {
		return nil, err
	}
	var r Receipt
	if err := Decode(raw, &r); err != nil {
		return nil, fmt.Errorf("invalid host import receipt: %w", err)
	}
	if err := r.validate(space); err != nil {
		return nil, err
	}
	return &r, nil
}

func (r *Receipt) validate(space string) error {
	if r.Version != 1 || r.Space != space || layout.ValidateName("space", space) != nil || !isDigest(r.Scope) ||
		layout.ValidateName("host import", r.ID) != nil || layout.ValidateIdentity(r.DiskID) != nil ||
		!isDigest(r.Plan.ReviewSHA256) {
		return errors.New("invalid host import receipt identity")
	}
	switch r.State {
	case pending, restoring, "imported", "kept", "abandoned":
	default:
		return errors.New("invalid host import receipt state")
	}
	seen := map[Key]bool{}
	for i, p := range r.Publications {
		loc, err := liveLocation(p.Key)
		if err != nil || seen[p.Key] || p.Stage != r.stagePath(i, loc) ||
			!isDigest(p.Incoming) || p.Previous != "" && !isDigest(p.Previous) || p.Previous == p.Incoming {
			return errors.New("invalid host import publication record")
		}
		seen[p.Key] = true
		switch p.Status {
		case pending, publishing, published, restoring, restored, preserved:
		default:
			return errors.New("invalid host import publication state")
		}
	}
	return nil
}

// Begin stages the complete items beside their destination and publishes the
// receipt before any definition becomes live.
func Begin(ctx context.Context, lock *hostcatalog.Lock, space, diskID, scope string, plan Plan, local Library, changes []Change) (_ *Receipt, result error) {
	r := &Receipt{Version: 1, Space: space, DiskID: diskID, Scope: scope, ID: rand.Text(), State: pending, Plan: plan}
	for _, item := range local.Items {
		r.Local = append(r.Local, itemIdentity{Key: item.Key, SHA256: item.SHA256})
	}
	for i, change := range changes {
		key := change.After.Key
		live, err := liveLocation(key)
		if err != nil {
			return nil, err
		}
		r.Publications = append(r.Publications, publication{
			Key: key, Previous: change.Before.SHA256, Incoming: change.After.SHA256,
			Stage: r.stagePath(i, live), Status: pending,
		})
	}
	if err := r.validate(space); err != nil {
		return nil, err
	}
	var staged []string
	receiptAttempted := false
	defer func() {
		if result == nil || receiptAttempted {
			return
		}
		for _, path := range staged {
			result = errors.Join(result, os.RemoveAll(filepath.Join(lock.Root(), path)))
		}
	}()
	for i, p := range r.Publications {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		loc, err := liveLocation(p.Key)
		if err != nil {
			return nil, err
		}
		stage := location{path: p.Stage, grouped: loc.grouped}
		if err := materializeItem(lock.Root(), stage, changes[i].After); err != nil {
			return nil, fmt.Errorf("stage %s: %w", p.Key, err)
		}
		staged = append(staged, stage.path)
		if err := syncDirectory(lock.Root(), filepath.Dir(stage.path)); err != nil {
			return nil, err
		}
	}
	receiptAttempted = true // a failed directory sync can follow a committed write
	if err := r.save(lock); err != nil {
		return nil, err
	}
	return r, nil
}

func (r *Receipt) save(lock *hostcatalog.Lock) error {
	raw, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	if len(raw) > maxDefinitions {
		return errors.New("host import receipt exceeds the 64 MiB comparison budget")
	}
	return safepath.WriteFile(lock.Root(), receiptPath(r.Space), append(raw, '\n'), 0600)
}

// ResumePlan returns the recorded decisions for a matching pending import.
// Prospect must still verify the receipt and catalogs under the writer lock.
func (r *Receipt) ResumePlan(scope string) (Plan, error) {
	if r.State != pending {
		return Plan{}, errors.New("host import is being abandoned; resume with --abandon=restore")
	}
	if r.Scope != scope {
		return Plan{}, errors.New("pending host import uses a different archive or import options")
	}
	return r.Plan, nil
}

// Prospect resumes the previously approved decisions against the same
// destination scope. It detects any edit to the reviewed catalog, accounting
// for items already published by this receipt.
func (r *Receipt) Prospect(lock *hostcatalog.Lock, plan Plan, scope string, incoming, current Library) ([]Item, error) {
	approved, err := r.ResumePlan(scope)
	if err != nil {
		return nil, err
	}
	if approved.ReviewSHA256 != plan.ReviewSHA256 {
		return nil, errors.New("pending host import uses a different review")
	}
	// A repeated import uses the original decisions, even if a different plan
	// with the same review digest is supplied afterwards.
	if len(plan.Decisions) != len(approved.Decisions) {
		return nil, errors.New("pending host import uses different decisions")
	}
	stored := make(map[Key]Choice, len(approved.Decisions))
	for _, decision := range approved.Decisions {
		stored[decision.Key] = decision.Choice
	}
	used := make(map[Key]bool, len(plan.Decisions))
	for _, decision := range plan.Decisions {
		if used[decision.Key] || stored[decision.Key] != decision.Choice {
			return nil, errors.New("pending host import uses different decisions")
		}
		used[decision.Key] = true
	}
	items := indexItems(current.Items)
	wanted := make(map[Key]string, len(r.Local))
	for _, item := range r.Local {
		wanted[item.Key] = item.SHA256
	}
	for i := range r.Publications {
		p := &r.Publications[i]
		if err := r.reconcile(lock, p); err != nil {
			return nil, err
		}
		if p.Status == published {
			wanted[p.Key] = p.Incoming
		}
	}
	for key, digest := range wanted {
		if items[key].SHA256 != digest {
			return nil, fmt.Errorf("host definition %s changed after review", key)
		}
	}
	if len(items) != len(wanted) {
		return nil, errors.New("host catalog inventory changed after review")
	}
	archived := indexItems(incoming.Items)
	for _, p := range r.Publications {
		item := archived[p.Key]
		if item.SHA256 != p.Incoming {
			return nil, fmt.Errorf("host definition %s differs from the reviewed archive", p.Key)
		}
		items[p.Key] = item
	}
	result := make([]Item, 0, len(items))
	for _, item := range items {
		result = append(result, item)
	}
	sortItems(result)
	return result, nil
}

func (p publication) observe(lock *hostcatalog.Lock) (location, string, string, error) {
	live, err := liveLocation(p.Key)
	if err != nil {
		return location{}, "", "", err
	}
	current, err := itemDigestAt(lock.Root(), p.Key, live)
	if err != nil {
		return live, "", "", err
	}
	staged, err := itemDigestAt(lock.Root(), p.Key, location{path: p.Stage, grouped: live.grouped})
	return live, current, staged, err
}

func itemDigestAt(root string, key Key, loc location) (string, error) {
	item, err := readItem(root, key, loc, maxDefinitions)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	return item.SHA256, err
}

func (r *Receipt) reconcile(lock *hostcatalog.Lock, p *publication) error {
	if p.Status != publishing && p.Status != restoring {
		return nil
	}
	live, current, staged, err := p.observe(lock)
	if err != nil {
		return err
	}
	wantLive, wantStage := p.Incoming, p.Previous
	if p.Status == restoring {
		wantLive, wantStage = p.Previous, p.Incoming
	}
	switch {
	case current == wantLive && staged == wantStage:
		if err := syncDirectory(lock.Root(), filepath.Dir(live.path)); err != nil {
			return err
		}
		p.Status = published
		if wantLive == p.Previous {
			p.Status = restored
		}
	case current == wantStage && staged == wantLive:
		// The attempted rename has not affected either copy.
		return nil
	default:
		return fmt.Errorf("host definition %s or its staged copy changed during publication", p.Key)
	}
	return r.save(lock)
}

// Apply publishes a pending receipt under the same lock as its review check.
func (r *Receipt) Apply(ctx context.Context, lock *hostcatalog.Lock, output io.Writer) error {
	for i := range r.Publications {
		if err := ctx.Err(); err != nil {
			return err
		}
		p := &r.Publications[i]
		if err := r.reconcile(lock, p); err != nil {
			return err
		}
		if p.Status == published {
			_, _ = fmt.Fprintf(output, "%s: published %s\n", p.Key, p.Incoming)
			continue
		}
		live, current, staged, err := p.observe(lock)
		if err != nil {
			return err
		}
		if current != p.Previous || staged != p.Incoming {
			return fmt.Errorf("host definition %s or its stage changed after review", p.Key)
		}
		p.Status = publishing
		if err := r.save(lock); err != nil {
			return err
		}
		_, current, staged, err = p.observe(lock)
		if err != nil {
			return err
		}
		if current != p.Previous || staged != p.Incoming {
			return fmt.Errorf("host definition %s or its stage changed before publication", p.Key)
		}
		if err := publishDefinition(lock, p.Key, live, p.Stage, p.Previous); err != nil {
			return fmt.Errorf("publish %s: %w", p.Key, err)
		}
		if err := r.reconcile(lock, p); err != nil {
			return err
		}
		if p.Status != published {
			return fmt.Errorf("host definition %s publication was not confirmed", p.Key)
		}
		_, _ = fmt.Fprintf(output, "%s: published %s\n", p.Key, p.Incoming)
	}
	return nil
}

// Abandon keeps the current host definitions or restores prior versions that
// this receipt can still identify. A new local edit is left in place.
func (r *Receipt) Abandon(ctx context.Context, lock *hostcatalog.Lock, choice string, output io.Writer) error {
	if choice != "keep" && choice != "restore" {
		return errors.New("host import abandon requires keep or restore")
	}
	if r.State != pending && (r.State != restoring || choice != "restore") {
		return errors.New("host import has no matching pending abandon action")
	}
	if choice == "restore" && r.State != restoring {
		r.State = restoring
		if err := r.save(lock); err != nil {
			return err
		}
	}
	for i := range r.Publications {
		if err := ctx.Err(); err != nil {
			return err
		}
		p := &r.Publications[i]
		if err := r.reconcile(lock, p); err != nil {
			_, _ = fmt.Fprintf(output, "%s: preserved, publication could not be reconciled\n", p.Key)
			p.Status = preserved
		}
		if choice == "keep" {
			_, _ = fmt.Fprintf(output, "%s: %s, current definition kept\n", p.Key, p.Status)
			continue
		}
		if p.Status == published || p.Status == restoring {
			if err := r.restoreOne(lock, p); err != nil {
				return err
			}
		}
		_, _ = fmt.Fprintf(output, "%s: %s\n", p.Key, p.Status)
		if err := r.save(lock); err != nil {
			return err
		}
	}
	if choice == "keep" {
		return r.finish(lock, "kept")
	}
	return r.finish(lock, "abandoned")
}

func (r *Receipt) restoreOne(lock *hostcatalog.Lock, p *publication) error {
	live, current, staged, err := p.observe(lock)
	if err != nil || current != p.Incoming || staged != p.Previous {
		p.Status = preserved
		return nil
	}
	p.Status = restoring
	if err := r.save(lock); err != nil {
		return err
	}
	_, current, staged, err = p.observe(lock)
	if err != nil || current != p.Incoming || staged != p.Previous {
		p.Status = preserved
		return nil
	}
	from, to := p.Stage, live.path
	if p.Previous == "" {
		from, to = to, from // move the added item back to the private stage
	}
	if live.grouped && p.Previous != "" {
		err = publishDefinition(lock, p.Key, live, p.Stage, p.Incoming)
	} else {
		err = publish(lock, from, to, p.Previous != "")
	}
	if err != nil {
		return fmt.Errorf("restore %s: %w", p.Key, err)
	}
	return r.reconcile(lock, p)
}

// Complete closes the receipt after native restore has succeeded.
func (r *Receipt) Complete(lock *hostcatalog.Lock) error { return r.finish(lock, "imported") }

func (r *Receipt) finish(lock *hostcatalog.Lock, state string) error {
	r.State = state
	if err := r.save(lock); err != nil {
		return err
	}
	for _, p := range r.Publications {
		live, err := liveLocation(p.Key)
		if err != nil {
			return err
		}
		stage := location{path: p.Stage, grouped: live.grouped}
		digest, err := itemDigestAt(lock.Root(), p.Key, stage)
		if err != nil {
			return err
		}
		if digest == "" || digest != p.Incoming && digest != p.Previous {
			continue // retain a changed or unrecognized stage for inspection
		}
		if err := os.RemoveAll(filepath.Join(lock.Root(), stage.path)); err != nil {
			return err
		}
		if err := syncDirectory(lock.Root(), filepath.Dir(stage.path)); err != nil {
			return err
		}
	}
	return nil
}

func publishDefinition(lock *hostcatalog.Lock, key Key, live location, stage, expected string) error {
	if !live.grouped {
		return publish(lock, stage, live.path, expected != "")
	}
	ownerKey := boxtemplate.Key{Kind: key.Kind, Name: key.Name}
	var ownerDigest string
	if expected != "" {
		current, err := boxtemplate.ReadItem(lock.Root(), ownerKey)
		if err != nil {
			return err
		}
		if fromGroupedItem(current).SHA256 != expected {
			return errors.New("grouped host definition changed after review")
		}
		ownerDigest = current.Digest
	}
	_, err := boxtemplate.PublishItem(lock, ownerKey, ownerDigest, filepath.Base(stage))
	return err
}

func publish(lock *hostcatalog.Lock, from, to string, exchange bool) error {
	parent := filepath.Dir(to)
	if parent != filepath.Dir(from) {
		return errors.New("host definition stage must be beside the destination")
	}
	dir, err := openDirectory(lock.Root(), parent)
	if err != nil {
		return err
	}
	defer func() { _ = dir.Close() }()
	if err := renameItem(int(dir.Fd()), filepath.Base(from), filepath.Base(to), exchange); err != nil {
		return err
	}
	return dir.Sync()
}

func syncDirectory(root, relative string) error {
	dir, err := openDirectory(root, relative)
	if err != nil {
		return err
	}
	return errors.Join(dir.Sync(), dir.Close())
}
