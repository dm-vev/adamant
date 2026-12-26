package world

import (
	"github.com/df-mc/goleveldb/leveldb"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world/chunk"
	"github.com/google/uuid"
	"io"
	"reflect"
	"slices"
	"sync"
	"sync/atomic"
)

// Provider represents a value that may provide world data to a World value. It usually does the reading and
// writing of the world data so that the World may use it.
type Provider interface {
	io.Closer
	// Settings loads the settings for a World and returns them.
	Settings() *Settings
	// SaveSettings saves the settings of a World.
	SaveSettings(*Settings)

	// LoadPlayerSpawnPosition loads the player spawn point if found, otherwise an error will be returned.
	LoadPlayerSpawnPosition(uuid uuid.UUID) (pos cube.Pos, exists bool, err error)
	// SavePlayerSpawnPosition saves the player spawn point. In vanilla, this can be done with beds in the overworld
	// or respawn anchors in the nether.
	SavePlayerSpawnPosition(uuid uuid.UUID, pos cube.Pos) error
	// LoadColumn reads a world.Column from the DB at a position and dimension
	// in the DB. If no column at that position exists, errors.Is(err,
	// leveldb.ErrNotFound) equals true.
	LoadColumn(pos ChunkPos, dim Dimension) (*chunk.Column, error)
	// StoreColumn stores a world.Column at a position and dimension in the DB.
	// An error is returned if storing was unsuccessful. Worlds that are not
	// Synchronous store columns from a background goroutine, one at a time,
	// while the world goroutine keeps loading columns at other positions, so
	// the two must be safe to call concurrently.
	StoreColumn(pos ChunkPos, dim Dimension, col *chunk.Column) error
}

// ActorStorer is a Provider that stores the actors of a column apart from
// its blocks: its entities, block entities, scheduled ticks and inhabited
// time, leaving its blocks, biomes and post-processing marks as it holds
// them. A world saves a column whose blocks did not change since it last
// stored them through it, sparing the write of the blocks, which take most
// of a column. The column passed has no Chunk. As StoreColumn, it is called
// from a background goroutine.
type ActorStorer interface {
	StoreColumnActors(pos ChunkPos, dim Dimension, col *chunk.Column) error
}

// SettingsWriter is a Provider that keeps the settings given to SaveSettings
// in memory, and writes them to disk only when it closes or when asked to
// with WriteSettings, as mcdb keeps level.dat. A server asks it once each of
// its checkpoints wrote the worlds and the players, so that the settings on
// disk are never those of a later instant than the rest.
type SettingsWriter interface {
	// WriteSettings writes the settings last saved to disk.
	WriteSettings() error
}

// WorldDataMemory stores provider-owned namespaced payloads in memory.
// It provides process-lifetime persistence only, as appropriate for NopProvider.
type WorldDataMemory struct {
	mu   sync.Mutex
	data map[string][]byte
}

func (m *WorldDataMemory) load(namespace string) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	data, ok := m.data[namespace]
	if !ok {
		return nil, leveldb.ErrNotFound
	}
	return slices.Clone(data), nil
}

func (m *WorldDataMemory) save(namespace string, data []byte) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.data == nil {
		m.data = make(map[string][]byte)
	}
	m.data[namespace] = slices.Clone(data)
}

// Committer is a Provider that saves a checkpoint of its worlds at once:
// BeginCommit opens a Commit, which holds the writes of a checkpoint until
// it writes them all together. A server commits each checkpoint so, when
// its worlds and players are saved through one Committer (mcdb.DB).
type Committer interface {
	Provider
	// BeginCommit opens a Commit of the provider.
	BeginCommit() Commit
}

// Commit holds the writes of one checkpoint: it is a Provider whose writes
// are held, and read back through it, until Commit writes them all, or
// none. The worlds captured for it (CaptureAllInto) write their columns,
// data, maps, settings and position tracking through it, and their ticks
// with SaveTick. A Commit is safe for use by several goroutines.
type Commit interface {
	Provider
	// SaveTick records the current tick of a dimension the checkpoint
	// saves.
	SaveTick(dim Dimension, tick int64)
	// Commit writes the writes held, as checkpoint number id, all together,
	// and syncs them to disk. If it fails, none was written.
	Commit(id uint64) error
	// Discard drops the writes held.
	Discard()
}

type positionTrackingProvider interface {
	LoadPositionTrackingData() (PositionTrackingData, error)
	SavePositionTrackingData(PositionTrackingData) error
}

// worldDataProvider stores opaque namespaced world-owned state. Namespaces
// must be stable and distinct for each persisted subsystem.
type worldDataProvider interface {
	LoadWorldData(namespace string) ([]byte, error)
	SaveWorldData(namespace string, data []byte) error
}

type providerKey struct{ provider Provider }

type providerRef struct {
	key     providerKey
	refs    int
	shared  bool
	closed  bool
	closing chan struct{}

	trackerMu      sync.Mutex
	tracker        *PositionTracker
	trackerValid   atomic.Bool
	trackerVersion atomic.Uint64
	trackerSaved   atomic.Uint64
	writable       atomic.Bool
	providerClosed bool

	// staging holds the writes of the data saved beside the columns of the
	// worlds of the provider until their next capture.
	staging Staging

	// structures holds the structure templates saved or loaded through the
	// provider, shared by the dimensions it stores, as Java's
	// StructureTemplateManager.
	structureMu sync.Mutex
	structures  map[string]*StructureTemplate
}

func newProviderRef(provider Provider, writable bool) *providerRef {
	_, tracksPositions := provider.(positionTrackingProvider)
	r := &providerRef{refs: 1, tracker: NewPositionTracker()}
	r.trackerValid.Store(!tracksPositions)
	r.writable.Store(writable)
	return r
}

func (r *providerRef) positionTracker() *PositionTracker {
	return r.tracker
}

func (r *providerRef) loadPositionTracker(provider Provider) error {
	r.trackerMu.Lock()
	defer r.trackerMu.Unlock()
	return r.loadPositionTrackerLocked(provider)
}

func (r *providerRef) loadPositionTrackerLocked(provider Provider) error {
	if r.trackerValid.Load() {
		return nil
	}
	p, ok := provider.(positionTrackingProvider)
	if !ok {
		r.trackerValid.Store(true)
		return nil
	}
	data, err := p.LoadPositionTrackingData()
	if err != nil {
		return err
	}
	r.tracker.load(data)
	r.trackerValid.Store(true)
	return nil
}

// positionTrackingCapture is the position tracking data of a provider as a
// save captured it, and the version of the tracker it was taken at.
type positionTrackingCapture struct {
	version uint64
	data    PositionTrackingData
}

// capturePositionTracker captures the position tracking data for a save,
// loading it first if it was never loaded, so that the save does not replace
// what the provider holds with nothing. It returns nil if the provider keeps
// no such data or was closed.
func (r *providerRef) capturePositionTracker(provider Provider) (*positionTrackingCapture, error) {
	if _, ok := provider.(positionTrackingProvider); !ok {
		return nil, nil
	}
	r.trackerMu.Lock()
	defer r.trackerMu.Unlock()
	if r.providerClosed {
		return nil, nil
	}
	if err := r.loadPositionTrackerLocked(provider); err != nil {
		return nil, err
	}
	return &positionTrackingCapture{version: r.trackerVersion.Load(), data: r.tracker.data()}, nil
}

// writePositionTracker writes the position tracking data captured, unless
// the provider was closed or data captured later was written already. For a
// Commit, trackerSaved is advanced only when Checkpoint.Committed(nil) runs.
func (r *providerRef) writePositionTracker(provider Provider, c *positionTrackingCapture) error {
	r.trackerMu.Lock()
	defer r.trackerMu.Unlock()
	if r.providerClosed || c.version < r.trackerSaved.Load() {
		return nil
	}
	if err := provider.(positionTrackingProvider).SavePositionTrackingData(c.data); err != nil {
		return err
	}
	if _, isCommit := provider.(Commit); !isCommit {
		r.trackerSaved.Store(c.version)
	}
	return nil
}

// markPositionTrackerSaved advances trackerSaved once a Commit succeeds.
func (r *providerRef) markPositionTrackerSaved(version uint64) {
	for {
		cur := r.trackerSaved.Load()
		if version <= cur || r.trackerSaved.CompareAndSwap(cur, version) {
			return
		}
	}
}

func (r *providerRef) savePositionTrackerLocked(provider Provider) error {
	p, ok := provider.(positionTrackingProvider)
	if !ok {
		return nil
	}
	if err := r.loadPositionTrackerLocked(provider); err != nil {
		return err
	}
	version, data := r.trackerVersion.Load(), r.tracker.data()
	if err := p.SavePositionTrackingData(data); err != nil {
		return err
	}
	r.trackerSaved.Store(version)
	return nil
}

func (r *providerRef) closeProvider(provider Provider) (saveErr, closeErr error) {
	if r.shared {
		defer r.finishClose()
	}
	r.trackerMu.Lock()
	defer r.trackerMu.Unlock()
	if r.providerClosed {
		return nil, nil
	}
	if r.writable.Load() && r.trackerVersion.Load() != r.trackerSaved.Load() {
		saveErr = r.savePositionTrackerLocked(provider)
	}
	r.providerClosed = true
	closeErr = provider.Close()
	return
}

var providerRefs = struct {
	sync.Mutex
	m map[providerKey]*providerRef
}{m: make(map[providerKey]*providerRef)}

func retainProvider(provider Provider, writable bool) *providerRef {
	key, ok := providerIdentity(provider)
	if !ok {
		return newProviderRef(provider, writable)
	}
	providerRefs.Lock()
	if ref := providerRefs.m[key]; ref != nil {
		if ref.closed {
			providerRefs.Unlock()
			panic("world: provider is closed")
		}
		if ref.closing != nil {
			closing := ref.closing
			providerRefs.Unlock()
			<-closing
			panic("world: provider is closed")
		}
		ref.refs++
		if writable {
			ref.writable.Store(true)
		}
		providerRefs.Unlock()
		return ref
	}
	ref := newProviderRef(provider, writable)
	ref.key, ref.shared = key, true
	providerRefs.m[key] = ref
	providerRefs.Unlock()
	return ref
}

func releaseProvider(ref *providerRef) bool {
	if !ref.shared {
		return true
	}
	providerRefs.Lock()
	defer providerRefs.Unlock()
	ref.refs--
	if ref.refs != 0 {
		return false
	}
	ref.closing = make(chan struct{})
	return true
}

func (r *providerRef) finishClose() {
	r.trackerMu.Lock()
	if r.tracker != nil {
		r.tracker.mu.Lock()
		r.tracker.byHandle = nil
		r.tracker.byPosition = nil
		r.tracker.inactive = nil
		r.tracker.mu.Unlock()
	}
	r.trackerMu.Unlock()
	r.staging.mu.Lock()
	r.staging.cur = nil
	r.staging.taken = nil
	r.staging.mu.Unlock()
	r.staging.writeMu.Lock()
	r.staging.written = nil
	r.staging.writeMu.Unlock()
	r.structureMu.Lock()
	r.structures = nil
	r.structureMu.Unlock()

	providerRefs.Lock()
	r.closed = true
	close(r.closing)
	providerRefs.Unlock()
}

func providerIdentity(provider Provider) (providerKey, bool) {
	value := reflect.ValueOf(provider)
	if !value.IsValid() {
		return providerKey{}, false
	}
	if value.Kind() != reflect.Pointer || value.IsNil() {
		return providerKey{}, false
	}
	return providerKey{provider: provider}, true
}

// Compile time check to make sure NopProvider implements Provider.
var _ Provider = (*NopProvider)(nil)

// NopProvider implements a Provider that does not perform disk I/O. It
// generates values dynamically and stores namespaced world data in memory for
// the process lifetime. A Settings pointer may be passed to share world state;
// when WorldData is nil, the in-memory world data store is owned by Settings.
type NopProvider struct {
	Set       *Settings
	WorldData *WorldDataMemory
}

func (n NopProvider) LoadWorldData(namespace string) ([]byte, error) {
	store := n.WorldData
	if store == nil && n.Set != nil {
		store = &n.Set.worldData
	}
	if store == nil {
		return nil, leveldb.ErrNotFound
	}
	return store.load(namespace)
}

func (n NopProvider) SaveWorldData(namespace string, data []byte) error {
	store := n.WorldData
	if store == nil && n.Set != nil {
		store = &n.Set.worldData
	}
	if store == nil {
		return nil
	}
	store.save(namespace, data)
	return nil
}

func (n NopProvider) Settings() *Settings {
	if n.Set == nil {
		return defaultSettings()
	}
	return n.Set
}
func (NopProvider) SaveSettings(*Settings) {}
func (NopProvider) LoadColumn(ChunkPos, Dimension) (*chunk.Column, error) {
	return nil, leveldb.ErrNotFound
}
func (NopProvider) StoreColumn(ChunkPos, Dimension, *chunk.Column) error { return nil }
func (NopProvider) LoadPlayerSpawnPosition(uuid.UUID) (cube.Pos, bool, error) {
	return cube.Pos{}, false, nil
}
func (NopProvider) SavePlayerSpawnPosition(uuid.UUID, cube.Pos) error { return nil }
func (NopProvider) Close() error                                      { return nil }
