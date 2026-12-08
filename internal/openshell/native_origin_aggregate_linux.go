package openshell

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"sync"

	"golang.org/x/sys/unix"
)

const (
	nativeOriginAggregateGenerations  = 4096
	nativeOriginAggregateDescriptors  = 32768
	nativeOriginAggregateBytes        = 128 << 20 //retained raw bytes; NOT total RSS
	nativeOriginAggregateHistoryBytes = 64 << 20
)

type nativeOriginHistoryKey struct{ qualification, helper string }
type nativeOriginHistoryBinding struct {
	origin   containerOrigin
	document *nativeHistoricalRelease
}
type nativeOriginHistoryCache struct {
	mu                    sync.Mutex
	lifetime              context.Context
	selection             nativeOriginCatalogSelection
	capture               func(containerOrigin) (*nativeHistoricalRelease, error) //actual wrapper fixes source/boundary
	bindings              map[string]nativeOriginHistoryBinding
	documents             map[nativeOriginHistoryKey]*nativeHistoricalRelease
	order                 []*nativeHistoricalRelease
	descriptors, rawBytes int
	sealed, closed        bool
	failure, closeErr     error
}

func (c *nativeOriginHistoryCache) usable() error {
	if c == nil || c.closed || c.capture == nil || c.lifetime == nil {
		return errors.New("original history cache expired/incomplete")
	}
	if c.failure != nil {
		return c.failure
	}
	return nativeHistoricalContextError(c.lifetime)
}
func (c *nativeOriginHistoryCache) validate(origin containerOrigin) (result error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	defer func() {
		if result != nil {
			c.failure = result
		}
	}()
	if err := c.usable(); err != nil {
		return err
	}
	if origin.Space != c.selection.space || origin.DiskID != c.selection.diskID || origin.DiskUUID != c.selection.diskUUID {
		return errors.New("history origin differs from ORIGINAL native selection")
	}
	if binding, ok := c.bindings[origin.Incarnation]; ok {
		if binding.origin != origin {
			return errors.New("original incarnation changed its recorded history binding")
		}
		return binding.document.Check(c.lifetime)
	}
	if c.sealed || len(c.bindings) >= nativeOriginCatalogLimit {
		return errors.New("history cache refuses new/unbounded incarnation after original capture")
	}
	key := nativeOriginHistoryKey{origin.Qualification, origin.HelperSHA256}
	document, exists := c.documents[key]
	if !exists {
		// Reserve worst one-document raw+manifest bytes BEFORE acquisition. Source
		// has fixed six-FD production chain; no broad current mount restriction.
		if len(c.order) >= nativeOriginCatalogLimit || c.rawBytes > nativeOriginAggregateHistoryBytes-2*nativeHistoricalManifestLimit {
			return errors.New("aggregate historical-document budget")
		}
		var err error
		document, err = c.capture(origin)
		if document != nil {
			c.documents[key] = document
			c.order = append(c.order, document) //OWN before fallible checks
			c.descriptors += len(document.nodes)
			c.rawBytes += len(document.raw) + len(document.release.manifest)
		}
		if err != nil {
			return err
		}
		if document == nil {
			return errors.New("historical capture returned no original document")
		}
		if c.rawBytes > nativeOriginAggregateHistoryBytes || c.descriptors > nativeOriginAggregateDescriptors {
			return errors.New("aggregate historical source exceeds budget")
		}
	} else if err := document.Check(c.lifetime); err != nil {
		return err
	}
	if err := nativeOriginRecordRelease(origin, document.release); err != nil {
		return err
	}
	// Sharing is ONLY immutable document observation. Every actual origin keeps
	// its OWN exact seven-field binding; document.original origin is never edited.
	c.bindings[origin.Incarnation] = nativeOriginHistoryBinding{origin, document}
	return nil
}
func (c *nativeOriginHistoryCache) closeOwned() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return c.closeErr
	}
	c.closed = true
	for i := len(c.order) - 1; i >= 0; i-- {
		c.closeErr = errors.Join(c.closeErr, c.order[i].Close())
	}
	return c.closeErr
}

type nativeOriginAggregate struct {
	mu                                  sync.Mutex
	lifetime                            context.Context
	checkBoundary                       func() error //actual pure original boundary method; never storage callback
	history                             *nativeOriginHistoryCache
	source                              *nativeOriginScope         //BORROWED; scope wrapper alone closes
	catalog                             *nativeOriginCatalog       //same borrowed original or nil for qualified prefix
	entries                             []nativeOriginCatalogEntry //copied raw/scalars, same BORROWED original FDs
	scaffold                            *nativeNamespaceScaffolds  //OWN
	records                             []*nativeOriginRecords     //OWN
	payloads                            []*nativeNamespacePayload  //OWN
	namespaceView                       nativeNamespaceScaffoldView
	attached, ready, finalizing, closed bool
	failure, closeErr                   error
}

func (a *nativeOriginAggregate) attachScope(source *nativeOriginScope) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed || a.attached || source == nil || a.source != nil {
		return errors.New("aggregate cannot replace original scope")
	}
	a.source = source
	a.attached = true
	return nil
}
func (a *nativeOriginAggregate) usable(ctx context.Context, reading bool) error {
	if a == nil || a.closed || !a.attached || a.source == nil || a.history == nil || a.checkBoundary == nil {
		return errors.New("aggregate expired/incomplete")
	}
	if a.failure != nil {
		return a.failure
	}
	if reading && (!a.ready || a.finalizing) {
		return errors.New("aggregate read outside original callback")
	}
	if err := nativeHistoricalContextError(a.lifetime); err != nil {
		return err
	}
	if err := nativeHistoricalContextError(ctx); err != nil {
		return err
	}
	return a.checkBoundary()
}

// Owned children are private and a.mu serializes creation/check/Close; these
// static resource counts do not touch borrowed FDs or invoke any callback.
// Initial scaffold capture may retain 1+5*1024 nodes before this budget check.
// During later record/payload capture, one in-progress child can transiently
// add <=1024 rows/4096 FDs/32MiB before rejection. Cache reserves the
// worst document BEFORE acquisition.
func (a *nativeOriginAggregate) budget() error {
	descriptors, rawBytes, rows := 0, 0, 0
	a.history.mu.Lock()
	descriptors += a.history.descriptors
	rawBytes += a.history.rawBytes
	bindings := len(a.history.bindings)
	a.history.mu.Unlock()
	if len(a.entries) > nativeOriginCatalogLimit || bindings != len(a.entries) {
		return errors.New("aggregate origin/history collection budget/scope")
	}
	descriptors += len(a.source.ancestry.nodes)
	if a.catalog != nil {
		descriptors += 2 + 2*len(a.entries)
	}
	for _, entry := range a.entries {
		rawBytes += 2 * len(entry.raw)
	} //catalog retained+copied frozen raw
	if a.scaffold != nil {
		descriptors += len(a.scaffold.nodes)
	}
	for _, r := range a.records {
		rows += len(r.values)
		descriptors += 3 + 2*len(r.values)
		rawBytes += len(r.entry.raw) + len(r.current.raw)
		for _, value := range r.values {
			rawBytes += len(value.value.raw)
		}
	}
	for _, p := range a.payloads {
		descriptors += len(p.nodes)
		rawBytes += p.storedBytes
	}
	if rows > nativeOriginAggregateGenerations || descriptors > nativeOriginAggregateDescriptors || rawBytes > nativeOriginAggregateBytes {
		return errors.New("aggregate retained generation/descriptor/raw-byte budget exceeded")
	}
	return nil
}

// Caller a.mu; source local access takes ONLY source.mu->catalog OR ancestry.
// Child Close is impossible until a.mu released. Individual record/scaffold/
// payload phases hold their own required source lifetime locks across FDs.
func (a *nativeOriginAggregate) sourceLocal(ctx context.Context) error {
	s := a.source
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.usable(); err != nil {
		return err
	}
	if s.catalog != a.catalog {
		return errors.New("aggregate original catalog object changed")
	}
	if err := s.finalAncestryMappings(ctx); err != nil {
		return err
	}
	if a.catalog != nil {
		c := a.catalog
		c.mu.Lock()
		err := func() error {
			if c.closed || !c.complete || c.failure != nil || len(c.entries) != len(a.entries) || c.selection != s.selection || c.rootID != s.original.control || c.collectionID != s.original.containers {
				return errors.Join(errors.New("aggregate catalog no longer bound original source"), c.failure)
			}
			if err := c.checkDirectories(); err != nil {
				return err
			}
			names, err := nativeOriginCatalogNames(ctx, c.collection)
			if err != nil || !slices.Equal(names, c.names) {
				return errors.Join(errors.New("aggregate origin roster changed"), err)
			}
			for i, expected := range a.entries {
				entry := &c.entries[i]
				if entry.origin != expected.origin || entry.file != expected.file || entry.directory != expected.directory || entry.fileID != expected.fileID || entry.directoryID != expected.directoryID || !bytes.Equal(entry.raw, expected.raw) {
					return errors.New("aggregate original origin entry replaced")
				}
				if err := c.checkMemberDirectory(entry); err != nil {
					return err
				}
				id, err := pinIdentity(int(entry.file.Fd()), c.uid, c.gid, false)
				if err != nil || id != entry.fileID {
					return errors.Join(errors.New("aggregate original origin FD changed"), err)
				}
				raw, err := readNativeCatalogOrigin(entry.file)
				if err != nil || !bytes.Equal(raw, expected.raw) {
					return errors.Join(errors.New("aggregate original origin bytes changed"), err)
				}
				if got, err := decodeNativeCatalogOrigin(raw, expected.origin.Incarnation, c.selection); err != nil || got != expected.origin {
					return errors.Join(errors.New("aggregate origin closed metadata changed"), err)
				}
				fd, err := unix.Openat2(int(entry.directory.Fd()), "origin.json", &unix.OpenHow{Flags: unix.O_RDONLY | unix.O_NONBLOCK | unix.O_CLOEXEC, Resolve: unix.RESOLVE_BENEATH | unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_NO_XDEV})
				if err != nil {
					return err
				}
				named, idErr := pinIdentity(fd, c.uid, c.gid, false)
				closeErr := unix.Close(fd)
				if idErr != nil || closeErr != nil || named != entry.fileID {
					return errors.Join(errors.New("aggregate original named origin changed"), idErr, closeErr)
				}
			}
			names, err = nativeOriginCatalogNames(ctx, c.collection)
			if err != nil || !slices.Equal(names, c.names) {
				return errors.Join(errors.New("aggregate origin roster changed across bytes"), err)
			}
			return c.checkDirectories()
		}()
		c.mu.Unlock()
		if err != nil {
			return err
		}
	} else if len(a.entries) != 0 {
		return errors.New("missing-prefix aggregate acquired origin entries")
	}
	return s.finalAncestryMappings(ctx)
}
func (a *nativeOriginAggregate) scaffoldLocal(ctx context.Context) error {
	p, s := a.scaffold, a.source
	p.mu.Lock()
	defer p.mu.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.usable(); err != nil {
		return err
	}
	if p.closed || !p.complete || p.failure != nil || p.scope != s {
		return errors.Join(errors.New("aggregate original scaffold unavailable"), p.failure)
	}
	if p.view.prefix != a.namespaceView.prefix || p.view.collectionMissing != a.namespaceView.collectionMissing || !slices.Equal(p.view.entries, a.namespaceView.entries) {
		return errors.New("aggregate original scaffold view changed")
	}
	if p.control != nil {
		id, err := pinIdentity(int(p.control.Fd()), p.uid, p.gid, true)
		if err != nil || id != p.controlID {
			return errors.Join(errors.New("aggregate scaffold original control changed"), err)
		}
		if p.view.collectionMissing {
			var st unix.Stat_t
			if err := unix.Fstatat(int(p.control.Fd()), "namespace-pins", &st, unix.AT_SYMLINK_NOFOLLOW); !errors.Is(err, unix.ENOENT) {
				return errors.Join(errors.New("aggregate namespace collection absence changed/unavailable"), err)
			}
		}
	}
	for pass := 0; pass < 2; pass++ {
		for _, node := range p.nodes {
			if err := p.checkNode(node); err != nil {
				return err
			}
		}
		used := 0
		for _, roster := range p.rosters {
			if roster.node < 0 || roster.node >= len(p.nodes) {
				return errors.New("aggregate scaffold roster selector changed")
			}
			names, members, err := nativeNamespaceScaffoldNames(ctx, p.nodes[roster.node].file, &used)
			if err != nil {
				return err
			}
			if !slices.Equal(names, roster.names) || !nativeOriginAggregateMembersEqual(members, roster.members) {
				return errors.New("aggregate full original scaffold roster changed")
			}
		}
	}
	return s.finalAncestryMappings(ctx)
}
func nativeOriginAggregateMembersEqual(a, b map[string]namespaceInventoryMember) bool {
	if len(a) != len(b) {
		return false
	}
	for key, value := range a {
		other, ok := b[key]
		if !ok || other != value {
			return false
		}
	}
	return true
}
func (a *nativeOriginAggregate) local(ctx context.Context) error {
	if err := a.usable(ctx, false); err != nil {
		return err
	}
	if !a.ready {
		return errors.New("aggregate incomplete")
	}
	if err := a.budget(); err != nil {
		return err
	}
	for pass := 0; pass < 2; pass++ {
		if err := a.sourceLocal(ctx); err != nil {
			return err
		}
		a.history.mu.Lock()
		err := func() error {
			if err := a.history.usable(); err != nil {
				return err
			}
			if !a.history.sealed || len(a.history.bindings) != len(a.entries) {
				return errors.New("aggregate original history binding set changed")
			}
			for _, entry := range a.entries {
				binding, ok := a.history.bindings[entry.origin.Incarnation]
				if !ok || binding.origin != entry.origin || binding.document == nil {
					return errors.New("aggregate original origin/history relation changed")
				}
			}
			for _, doc := range a.history.order {
				if err := doc.CheckOriginal(ctx); err != nil {
					return err
				}
			}
			return nil
		}()
		a.history.mu.Unlock()
		if err != nil {
			return err
		}
		for _, r := range a.records {
			r.mu.Lock()
			r.source.mu.Lock()
			err := r.checkLocal(ctx)
			r.source.mu.Unlock()
			r.mu.Unlock()
			if err != nil {
				return err
			}
		}
		if err := a.scaffoldLocal(ctx); err != nil {
			return err
		}
		for _, p := range a.payloads {
			if err := p.CheckOriginal(ctx); err != nil {
				return err
			}
		}
		if err := a.sourceLocal(ctx); err != nil {
			return err
		}
	}
	return a.usable(ctx, false) //pure original context/layout; NO external verifier
}
func (a *nativeOriginAggregate) beginFinalization() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := a.usable(a.lifetime, true); err != nil {
		return err
	}
	a.finalizing = true //expire ALL escaped read handles BEFORE final external check
	return nil
}
func (a *nativeOriginAggregate) finalOriginal(ctx context.Context) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.finalizing {
		return errors.New("aggregate missing original finalization phase")
	}
	err := a.local(ctx)
	if err != nil {
		a.failure = err
	}
	return err
}
func (a *nativeOriginAggregate) closeOwned() error {
	if a == nil {
		return nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed {
		return a.closeErr
	}
	a.finalizing, a.closed = true, true
	for i := len(a.payloads) - 1; i >= 0; i-- {
		a.closeErr = errors.Join(a.closeErr, a.payloads[i].Close())
	}
	for i := len(a.records) - 1; i >= 0; i-- {
		a.closeErr = errors.Join(a.closeErr, a.records[i].Close())
	}
	if a.scaffold != nil {
		a.closeErr = errors.Join(a.closeErr, a.scaffold.Close())
	}
	if a.history != nil {
		a.closeErr = errors.Join(a.closeErr, a.history.closeOwned())
	}
	// Never Close source/catalog/ancestry or any copied borrowed entry handle.
	return a.closeErr
}
