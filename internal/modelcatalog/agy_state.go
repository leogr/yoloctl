package modelcatalog

import (
	"encoding/json"
	"errors"
	"maps"
	"math"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/leogr/yoloctl/internal/safepath"
)

// AgyInstall identifies an installed version in one exact container.
// A declaration ID may be absent on an ordinary box. A zero version means
// a maintenance attempt has not proved its result.
type AgyInstall struct {
	Box         string `json:"box"`
	Declaration string `json:"declaration"`
	Container   string `json:"container"`
	Account     string `json:"account"`
	Version     string `json:"version,omitempty"`
	Revision    uint64 `json:"revision"`
}

// MatchesDeclaration allows the first ID assignment when the installation
// had no declaration ID. The caller must still check its exact container
// and account.
func (install AgyInstall) MatchesDeclaration(id string) bool {
	return install.Declaration == "" || install.Declaration == id
}

type agyCatalogRecord struct {
	Route  string     `json:"route,omitempty"`
	Models AgyCatalog `json:"models"`
}

type agyRecords struct {
	Installs map[string]AgyInstall       `json:"installs"`
	Catalogs map[string]agyCatalogRecord `json:"catalogs"`
}

// AgyState publishes immutable snapshots after durable writes. A launch
// sees the prior snapshot while a writer saves a new one.
type AgyState struct {
	writers sync.Mutex
	records atomic.Pointer[agyRecords]
	persist func([]byte) error
}

const agyRecordFile = "agy-model-resolution.json"

func OpenAgyState(root string) (*AgyState, error) {
	state := &AgyState{persist: func(raw []byte) error {
		return safepath.WriteFile(root, agyRecordFile, raw, 0o600)
	}}
	records := agyRecords{Installs: map[string]AgyInstall{}, Catalogs: map[string]agyCatalogRecord{}}
	// The controller owns this aggregate. The per-image metadata limit
	// applies to individual inputs, not to the total of published tables.
	raw, err := safepath.ReadFile(root, agyRecordFile, math.MaxInt64-1)
	if err == nil {
		if err := json.Unmarshal(raw, &records); err != nil {
			return nil, err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if records.Installs == nil {
		records.Installs = make(map[string]AgyInstall)
	}
	if records.Catalogs == nil {
		records.Catalogs = make(map[string]agyCatalogRecord)
	}
	state.records.Store(&records)
	return state, nil
}

func (s *AgyState) save(next agyRecords) error {
	raw, err := json.Marshal(next)
	if err != nil {
		return err
	}
	if err := s.persist(raw); err != nil {
		return err
	}
	s.records.Store(&next)
	return nil
}

// Install publishes a verified image or maintenance version for this
// container. An empty version invalidates the previous selection before a
// maintenance effect. Even reinstalling the same version supersedes a
// capture from before that update.
func (s *AgyState) Install(next AgyInstall) (AgyInstall, error) {
	if next.Box == "" || next.Container == "" || next.Account == "" ||
		next.Version != "" && !versionID.MatchString(next.Version) {
		return AgyInstall{}, errors.New("agy selection needs a box name, exact container and account")
	}
	s.writers.Lock()
	defer s.writers.Unlock()
	records := *s.records.Load()
	records.Installs = maps.Clone(records.Installs)
	next.Revision = records.Installs[next.Box].Revision + 1
	records.Installs[next.Box] = next
	if err := s.save(records); err != nil {
		return AgyInstall{}, err
	}
	return next, nil
}

func (s *AgyState) Selection(target AgyInstall) (AgyInstall, AgyCatalog) {
	records := s.records.Load()
	current := records.Installs[target.Box]
	if current.Container != target.Container || !current.MatchesDeclaration(target.Declaration) ||
		current.Account != target.Account || current.Version == "" {
		return AgyInstall{}, nil
	}
	return current, records.Catalogs[agyCatalogKey(current)].Models
}

// Publish records a listing only while its exact installed version still
// owns the selection. Listings from a replaced box or a superseded install
// are discarded without touching the previous account catalog.
func (s *AgyState) Publish(target AgyInstall, route string, catalog AgyCatalog) (bool, error) {
	if target.Version == "" || len(catalog) == 0 {
		return false, nil
	}
	s.writers.Lock()
	defer s.writers.Unlock()
	records := *s.records.Load()
	if records.Installs[target.Box] != target {
		return false, nil
	}
	records.Catalogs = maps.Clone(records.Catalogs)
	records.Catalogs[agyCatalogKey(target)] = agyCatalogRecord{Route: route, Models: slices.Clone(catalog)}
	if err := s.save(records); err != nil {
		return false, err
	}
	return true, nil
}

// ForgetAccount retires the captured tables and invalidates outstanding
// captures before the space can reuse the account name.
func (s *AgyState) ForgetAccount(account string) error {
	s.writers.Lock()
	defer s.writers.Unlock()
	previous := s.records.Load()
	records := *previous
	records.Installs = maps.Clone(records.Installs)
	records.Catalogs = maps.Clone(records.Catalogs)
	maps.DeleteFunc(records.Installs, func(_ string, install AgyInstall) bool {
		return install.Account == account
	})
	maps.DeleteFunc(records.Catalogs, func(key string, _ agyCatalogRecord) bool {
		return strings.HasPrefix(key, account+"\x00")
	})
	if len(records.Installs) == len(previous.Installs) && len(records.Catalogs) == len(previous.Catalogs) {
		return nil
	}
	return s.save(records)
}

func agyCatalogKey(install AgyInstall) string {
	return install.Account + "\x00" + install.Version
}
