package mcdb

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/df-mc/goleveldb/leveldb"
	"github.com/df-mc/goleveldb/leveldb/opt"
	"github.com/df-mc/goleveldb/leveldb/util"
	"github.com/dm-vev/adamant/net/nbt"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/chunk"
	"github.com/dm-vev/adamant/server/world/mcdb/leveldat"
	"github.com/google/uuid"
)

// store is where the writes of the DB go, read back through it: the
// database itself, at once (directStore), or a commit, all together.
type store interface {
	get(key []byte) ([]byte, error)
	put(key, value []byte)
	delete(key []byte)
	// keys calls f with each key the store holds with the prefix passed.
	keys(prefix []byte, f func(key []byte)) error
}

// ldbGetter reads the database itself.
type ldbGetter struct{ db *DB }

func (g ldbGetter) get(key []byte) ([]byte, error) { return g.db.ldb.Get(key, nil) }

// directStore collects writes in a batch, written at once by flush, and
// reads the database.
type directStore struct {
	ldbGetter
	batch *leveldb.Batch
}

func (db *DB) direct() *directStore {
	return &directStore{ldbGetter: ldbGetter{db}, batch: new(leveldb.Batch)}
}

func (s *directStore) put(key, value []byte) { s.batch.Put(key, value) }
func (s *directStore) delete(key []byte)     { s.batch.Delete(key) }
func (s *directStore) keys(prefix []byte, f func(key []byte)) error {
	return s.db.prefixKeys(prefix, f)
}

// flush writes the batch.
func (s *directStore) flush() error { return s.db.writeDirect(s.batch) }

// prefixKeys calls f with each key of the database with the prefix passed.
func (db *DB) prefixKeys(prefix []byte, f func(key []byte)) error {
	it := db.ldb.NewIterator(util.BytesPrefix(prefix), nil)
	defer it.Release()
	for it.Next() {
		f(slices.Clone(it.Key()))
	}
	return it.Error()
}

// writeDirect writes a batch to the database at once, outside any commit.
func (db *DB) writeDirect(b *leveldb.Batch) error {
	if h := db.directWrite; h != nil {
		h()
	}
	return db.ldb.Write(b, nil)
}

// putDirect writes one key to the database at once, outside any commit.
func (db *DB) putDirect(key, value []byte) error {
	b := new(leveldb.Batch)
	b.Put(key, value)
	return db.writeDirect(b)
}

// keyCheckpoint holds the record of the last checkpoint committed
// (checkpointRecord).
const keyCheckpoint = "adamant:checkpoint"

// levelDatCheckpointIDKey is the ExtraState (adamant:state) field in level.dat
// storing the ID of the last checkpoint committed.
const levelDatCheckpointIDKey = "checkpoint_id"

// commitBatchLimit is the size of the largest commit written as one
// leveldb.Batch. A larger one is written through a transaction, which
// goleveldb warns is costly for small writes.
var commitBatchLimit = 32 << 20

// commitHook, if not nil, is called by a commit written through a
// transaction once it wrote half of its writes, for tests that crash it
// there.
var commitHook func()

// transactionChunk is the size of the batches a commit writes its
// transaction in.
var transactionChunk = 4 << 20

// checkpointRecord is the record of a checkpoint the DB holds under
// keyCheckpoint, written in the same commit as the checkpoint: its number,
// the time it was committed, the current tick of each dimension it saved
// and of the settings, and the level.dat of its settings, header included,
// from which Open restores a level.dat older than it.
type checkpointRecord struct {
	ID          int64            `nbt:"id"`
	Time        int64            `nbt:"time"`
	CurrentTick int64            `nbt:"currentTick"`
	Dimensions  map[string]int64 `nbt:"dimensions"`
	LevelDat    []byte           `nbt:"levelDat"`
}

// commitOp is a write of a commit: a put of value, or a delete.
type commitOp struct {
	key, value []byte
	del        bool
}

// Commit holds the writes of one checkpoint to a DB and writes them all
// together: as one leveldb.Batch written with Sync, or, if they take more
// than 32 MiB, through a transaction, whose tables and manifest goleveldb
// syncs. A crash leaves the database with all of them or none. The writes
// made through a Commit are read back through it until it was committed.
// It implements world.Commit: the worlds of a checkpoint write their
// columns, data, maps, dragon fight and position tracking through it, and
// SaveSettings gives it the settings of the checkpoint. Players.Save puts
// the records of players in it too while it is open.
type Commit struct {
	db *DB

	mu       sync.Mutex
	ops      []commitOp
	index    map[string]int
	keySlabs [][]byte
	keySlab  []byte
	size     int
	// players holds the keys of must-survive (disconnect) player records
	// saved into the commit, which a failed or discarded commit writes again
	// at once. Checkpoint-captured online player writes saved via
	// SaveCheckpointPlayer are intentionally excluded so a failed commit does
	// not advance online players ahead of failed chunks.
	players   map[string]bool
	settings  *world.Settings
	ticks     map[world.Dimension]int64
	fight     map[string]any
	done      bool
	aborted   bool
	committed bool
	// ended is set with done, for writes to refuse a commit ended.
	ended atomic.Bool
}

const commitKeySlabSize = 64 << 10

// errCommitEnded is the error of a write into a commit committed or
// discarded.
var errCommitEnded = errors.New("commit: committed or discarded already")

var (
	_ world.Commit      = (*Commit)(nil)
	_ world.ActorStorer = (*Commit)(nil)
	_ world.ActorStorer = (*DB)(nil)
)

// BeginCommit opens a commit of the DB. Until it is committed or
// discarded, the records of players saved go into it. One commit is open
// at a time: BeginCommit discards one still open.
func (db *DB) BeginCommit() world.Commit {
	c := &Commit{db: db, index: map[string]int{}, players: map[string]bool{}, ticks: map[world.Dimension]int64{}}
	db.cmu.Lock()
	if old := db.open; old != nil {
		db.restorePlayers(old)
		old.end()
	}
	db.open = c
	db.cmu.Unlock()
	return c
}

func (c *Commit) get(key []byte) ([]byte, error) {
	c.mu.Lock()
	if c.aborted {
		c.mu.Unlock()
		return nil, errCommitEnded
	}
	i, ok := c.index[string(key)]
	var op commitOp
	if ok {
		op = c.ops[i]
	}
	c.mu.Unlock()
	if !ok {
		return c.db.ldb.Get(key, nil)
	}
	if op.del {
		return nil, leveldb.ErrNotFound
	}
	return slices.Clone(op.value), nil
}

// put records a write of key and value. Commit copies key into its internal slab;
// callers hand ownership of value to the commit (external entry points clone caller-owned buffers first).
func (c *Commit) put(key, value []byte) error {
	c.mu.Lock()
	err := c.add(commitOp{key: key, value: value})
	c.mu.Unlock()
	return err
}

// delete records a deletion of key. Commit copies key into its internal slab.
func (c *Commit) delete(key []byte) error {
	c.mu.Lock()
	err := c.add(commitOp{key: key, del: true})
	c.mu.Unlock()
	return err
}

// commitWrite adapts Commit to store while capturing any errCommitEnded
// returned by writes that race with Commit or Discard.
type commitWrite struct {
	c   *Commit
	err error
}

func (w *commitWrite) get(key []byte) ([]byte, error) { return w.c.get(key) }
func (w *commitWrite) put(key, value []byte) {
	if w.err == nil {
		w.err = w.c.put(key, value)
	}
}
func (w *commitWrite) delete(key []byte) {
	if w.err == nil {
		w.err = w.c.delete(key)
	}
}
func (w *commitWrite) keys(prefix []byte, f func(key []byte)) error { return w.c.keys(prefix, f) }

// allocKey copies key into an immutable slab owned by c and returns both the
// slice and a string view sharing those immutable bytes. The caller holds mu.
func (c *Commit) allocKey(key []byte) ([]byte, string) {
	if len(key) > commitKeySlabSize {
		cp := slices.Clone(key)
		return cp, unsafe.String(unsafe.SliceData(cp), len(cp))
	}
	if len(c.keySlab)+len(key) > cap(c.keySlab) {
		c.keySlab = make([]byte, 0, commitKeySlabSize)
		c.keySlabs = append(c.keySlabs, c.keySlab)
	}
	start := len(c.keySlab)
	c.keySlab = append(c.keySlab, key...)
	k := c.keySlab[start : start+len(key) : start+len(key)]
	return k, unsafe.String(unsafe.SliceData(k), len(k))
}

// add records op, overwriting an earlier write of the same key in place so
// ops contains each key at most once. The caller holds mu.
func (c *Commit) add(op commitOp) error {
	if c.ended.Load() || c.index == nil {
		return errCommitEnded
	}
	if i, ok := c.index[string(op.key)]; ok {
		old := c.ops[i]
		c.size -= len(old.key) + len(old.value)
		op.key = old.key
		c.ops[i] = op
		c.size += len(op.key) + len(op.value)
		return nil
	}
	keySlice, keyStr := c.allocKey(op.key)
	op.key = keySlice
	c.index[keyStr] = len(c.ops)
	c.ops = append(c.ops, op)
	c.size += len(op.key) + len(op.value)
	return nil
}

func (c *Commit) keys(prefix []byte, f func(key []byte)) error {
	c.mu.Lock()
	if c.aborted {
		c.mu.Unlock()
		return errCommitEnded
	}
	if c.committed || c.index == nil {
		c.mu.Unlock()
		return c.db.prefixKeys(prefix, f)
	}
	c.mu.Unlock()
	held := map[string]bool{}
	err := c.db.prefixKeys(prefix, func(key []byte) {
		held[string(key)] = true
	})
	if err != nil {
		return err
	}
	pfx := string(prefix)
	c.mu.Lock()
	if c.aborted {
		c.mu.Unlock()
		return errCommitEnded
	}
	if c.committed || c.index == nil {
		// Commit.Commit succeeded while we scanned pre-commit keys; re-scan
		// so the caller sees committed additions and deletions.
		c.mu.Unlock()
		return c.db.prefixKeys(prefix, f)
	}
	for key, i := range c.index {
		if strings.HasPrefix(key, pfx) {
			held[key] = !c.ops[i].del
		}
	}
	c.mu.Unlock()
	keys := make([]string, 0, len(held))
	for key, ok := range held {
		if ok {
			keys = append(keys, key)
		}
	}
	slices.Sort(keys)
	for _, key := range keys {
		f([]byte(key))
	}
	return nil
}

// Size returns the bytes of the writes held.
func (c *Commit) Size() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.size
}

// Settings returns the settings of the DB.
func (c *Commit) Settings() *world.Settings { return c.db.Settings() }

// SaveSettings sets the settings the commit saves: the DB takes them once
// it committed, and level.dat is written with them by WriteSettings.
func (c *Commit) SaveSettings(s *world.Settings) {
	s = s.Snapshot()
	c.mu.Lock()
	if !c.ended.Load() {
		c.settings = s
	}
	c.mu.Unlock()
}

// SaveTick records the current tick of a dimension the commit saves, in the
// record of the checkpoint.
func (c *Commit) SaveTick(dim world.Dimension, tick int64) {
	c.mu.Lock()
	if !c.ended.Load() && c.ticks != nil {
		c.ticks[dim] = tick
	}
	c.mu.Unlock()
}

// LoadColumn reads a column as the commit leaves it.
func (c *Commit) LoadColumn(pos world.ChunkPos, dim world.Dimension) (*chunk.Column, error) {
	col, err := c.db.column(c, dbKey{pos: pos, dim: dim})
	if err != nil {
		return nil, fmt.Errorf("load column %v (%v): %w", pos, dim, err)
	}
	return col, nil
}

// StoreColumn stores a column in the commit.
func (c *Commit) StoreColumn(pos world.ChunkPos, dim world.Dimension, col *chunk.Column) error {
	if c.ended.Load() {
		return fmt.Errorf("store column %v (%v): %w", pos, dim, errCommitEnded)
	}
	w := &commitWrite{c: c}
	if err := c.db.storeColumn(w, dbKey{pos: pos, dim: dim}, col); err != nil {
		return fmt.Errorf("store column %v (%v): %w", pos, dim, err)
	}
	if w.err != nil {
		return fmt.Errorf("store column %v (%v): %w", pos, dim, w.err)
	}
	return nil
}

// StoreColumnActors stores the entities, block entities, scheduled ticks and
// inhabited time of a column in the commit, leaving its blocks as the DB
// holds them, or as the commit does if it stored them.
func (c *Commit) StoreColumnActors(pos world.ChunkPos, dim world.Dimension, col *chunk.Column) error {
	if c.ended.Load() {
		return fmt.Errorf("store the actors of column %v (%v): %w", pos, dim, errCommitEnded)
	}
	w := &commitWrite{c: c}
	if err := c.db.storeActors(w, dbKey{pos: pos, dim: dim}, col); err != nil {
		return fmt.Errorf("store the actors of column %v (%v): %w", pos, dim, err)
	}
	if w.err != nil {
		return fmt.Errorf("store the actors of column %v (%v): %w", pos, dim, w.err)
	}
	return nil
}

// LoadPlayerSpawnPosition reads the spawn point of a player from the DB:
// spawn points are written at once, outside commits.
func (c *Commit) LoadPlayerSpawnPosition(id uuid.UUID) (cube.Pos, bool, error) {
	return c.db.LoadPlayerSpawnPosition(id)
}

// SavePlayerSpawnPosition saves the spawn point of a player to the DB at
// once, as the DB does.
func (c *Commit) SavePlayerSpawnPosition(id uuid.UUID, pos cube.Pos) error {
	return c.db.SavePlayerSpawnPosition(id, pos)
}

// LoadWorldData reads namespaced world data as the commit leaves it.
func (c *Commit) LoadWorldData(namespace string) ([]byte, error) {
	return c.get(worldDataKey(namespace))
}

// SaveWorldData stores namespaced world data in the commit.
func (c *Commit) SaveWorldData(namespace string, data []byte) error {
	if c.ended.Load() {
		return errCommitEnded
	}
	return c.put(worldDataKey(namespace), slices.Clone(data))
}

// SaveCheckpointPlayer records a checkpoint-captured online player snapshot in
// the commit without marking it for direct LevelDB restoration on failure. If
// the commit fails, the player stays online to be captured again with the
// failed chunks in the next checkpoint.
func (c *Commit) SaveCheckpointPlayer(id uuid.UUID, record []byte) error {
	if c.ended.Load() {
		return errCommitEnded
	}
	return c.put(playerKey(id), slices.Clone(record))
}

// LoadMap reads a map as the commit leaves it.
func (c *Commit) LoadMap(id int64) (world.MapData, error) {
	return c.db.loadMap(&commitWrite{c: c}, id)
}

// StoreMap stores a map in the commit.
func (c *Commit) StoreMap(data world.MapData) error {
	if c.ended.Load() {
		return errCommitEnded
	}
	w := &commitWrite{c: c}
	if err := c.db.storeMap(w, data); err != nil {
		return err
	}
	return w.err
}

// AllocateMapID reserves a map ID in the DB at once, as the DB does.
func (c *Commit) AllocateMapID() (int64, error) { return c.db.AllocateMapID() }

// JavaMapID returns the Java ID of a map, reserving one in the DB at once,
// as the DB does.
func (c *Commit) CanonicalMapID(nativeID int64) (int32, error) { return c.db.CanonicalMapID(nativeID) }

// NativeMapID returns the native ID of a map from the DB.
func (c *Commit) NativeMapID(canonicalID int32) (int64, error) { return c.db.NativeMapID(canonicalID) }

// LoadDragonFightData reads the dragon fight of the DB.
func (c *Commit) LoadDragonFightData() (world.DragonFightData, bool, error) {
	return c.db.LoadDragonFightData()
}

// SaveDragonFightData stores the dragon fight in the commit.
func (c *Commit) SaveDragonFightData(d world.DragonFightData) error {
	if c.ended.Load() {
		return errCommitEnded
	}
	w := &commitWrite{c: c}
	root, err := c.db.encodeDragonFight(w, d)
	if err != nil {
		return err
	}
	if w.err != nil {
		return w.err
	}
	c.mu.Lock()
	if c.ended.Load() {
		c.mu.Unlock()
		return errCommitEnded
	}
	c.fight = root
	c.mu.Unlock()
	return nil
}

// LoadPositionTrackingData reads the position tracking data as the commit
// leaves it.
func (c *Commit) LoadPositionTrackingData() (world.PositionTrackingData, error) {
	return c.db.loadPositionTracking(&commitWrite{c: c})
}

// SavePositionTrackingData stores the position tracking data in the commit.
func (c *Commit) SavePositionTrackingData(data world.PositionTrackingData) error {
	if c.ended.Load() {
		return errCommitEnded
	}
	w := &commitWrite{c: c}
	if err := c.db.savePositionTracking(w, data); err != nil {
		return err
	}
	return w.err
}

// Close discards the commit.
func (c *Commit) Close() error {
	c.Discard()
	return nil
}

// Discard drops the writes of the commit, which then holds no more. The
// records of players saved into it are written at once.
func (c *Commit) Discard() {
	c.db.cmu.Lock()
	defer c.db.cmu.Unlock()
	if !c.done {
		c.db.restorePlayers(c)
		c.end()
	}
}

// end ends the commit as aborted. The caller holds cmu.
func (c *Commit) end() {
	c.endState(true)
}

// endState ends the commit, marking it aborted when aborted is true so reads
// fail with errCommitEnded rather than falling through to the database. The
// caller holds cmu.
func (c *Commit) endState(aborted bool) {
	c.done = true
	c.mu.Lock()
	c.ended.Store(true)
	if aborted {
		c.aborted = true
	} else {
		c.committed = true
	}
	c.ops = nil
	c.index = nil
	c.keySlabs = nil
	c.keySlab = nil
	c.mu.Unlock()
	if c.db.open == c {
		c.db.open = nil
	}
}

// Commit writes the writes of the commit to the DB, all together, with the
// record of checkpoint id (keyCheckpoint), and syncs them to disk. The DB
// then takes the settings saved; WriteSettings writes them to level.dat.
// Saves of players wait for it. If it fails, nothing of it was written, and
// the records of players saved into it are written again at once.
func (c *Commit) Commit(id uint64) error {
	db := c.db
	db.cmu.Lock()
	defer db.cmu.Unlock()
	if c.done {
		return errCommitEnded
	}
	aborted := true
	defer func() { c.endState(aborted) }()

	db.lmu.Lock()
	ldat := *db.ldat
	c.mu.Lock()
	settings := c.settings
	c.mu.Unlock()
	if settings != nil {
		ldat.PutSettings(settings)
	}
	ldat.LastPlayed = time.Now().Unix()
	extra := maps.Clone(ldat.ExtraState)
	if extra == nil {
		extra = make(map[string]any, 1)
	}
	extra[levelDatCheckpointIDKey] = int64(id)
	ldat.ExtraState = extra
	db.lmu.Unlock()
	record, err := c.record(id, &ldat)
	if err != nil {
		db.restorePlayers(c)
		return fmt.Errorf("commit: %w", err)
	}
	if err := c.put([]byte(keyCheckpoint), record); err != nil {
		db.restorePlayers(c)
		return fmt.Errorf("commit: %w", err)
	}

	c.mu.Lock()
	c.ended.Store(true)
	fight := c.fight
	playerOps := c.collectPlayerOpsLocked()
	ops := c.ops
	size := c.size
	c.mu.Unlock()
	if size <= commitBatchLimit {
		if len(ops) > 1024 {
			ops = slices.Clone(ops)
			sortCommitOps(ops)
		}
		err = db.ldb.Write(batchOf(ops, size), &opt.WriteOptions{Sync: true})
	} else {
		ops = slices.Clone(ops)
		err = db.commitTransaction(ops)
	}
	if err != nil {
		db.restorePlayersOps(playerOps)
		return fmt.Errorf("commit: %w", err)
	}
	db.lmu.Lock()
	*db.ldat = ldat
	db.lmu.Unlock()
	if fight != nil {
		db.lmu.Lock()
		db.endFight = fight
		db.lmu.Unlock()
	}
	aborted = false
	return nil
}

// sortCommitOps sorts deduplicated commit ops in ascending LevelDB key order so
// transaction flushes produce disjoint-key L0 tables with minimal L1 overlap.
func sortCommitOps(ops []commitOp) {
	slices.SortFunc(ops, func(a, b commitOp) int { return bytes.Compare(a.key, b.key) })
}

// record encodes the record of checkpoint id, with the level.dat ldat.
func (c *Commit) record(id uint64, ldat *leveldat.Data) ([]byte, error) {
	var l leveldat.LevelDat
	if err := l.Marshal(*ldat); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if err := l.Write(&buf); err != nil {
		return nil, err
	}
	r := checkpointRecord{ID: int64(id), Time: ldat.LastPlayed, CurrentTick: ldat.CurrentTick, Dimensions: map[string]int64{}, LevelDat: buf.Bytes()}
	c.mu.Lock()
	for dim, tick := range c.ticks {
		if n, ok := world.DimensionID(dim); ok {
			r.Dimensions[fmt.Sprint(n)] = tick
		}
	}
	c.mu.Unlock()
	return nbt.MarshalEncoding(r, nbt.LittleEndian)
}

// batchOf returns the batch of the writes passed, in order, pre-sized to avoid
// repeated buffer growth inside leveldb.Batch.
func batchOf(ops []commitOp, size int) *leveldb.Batch {
	b := leveldb.MakeBatch(size + len(ops)*16)
	for _, op := range ops {
		if op.del {
			b.Delete(op.key)
		} else {
			b.Put(op.key, op.value)
		}
	}
	return b
}

// commitTransaction writes the writes passed through a transaction, in sorted
// key order and in reused batches of up to transactionChunk bytes, and commits it.
func (db *DB) commitTransaction(ops []commitOp) error {
	sortCommitOps(ops)
	tr, err := db.ldb.OpenTransaction()
	if err != nil {
		return err
	}
	batch := leveldb.MakeBatch(transactionChunk + 64<<10)
	written, half := 0, len(ops)/2
	for start := 0; start < len(ops); {
		end, size := start, 0
		batch.Reset()
		for end < len(ops) && (end == start || size < transactionChunk) {
			op := ops[end]
			if op.del {
				batch.Delete(op.key)
			} else {
				batch.Put(op.key, op.value)
			}
			size += len(op.key) + len(op.value)
			end++
		}
		if err := tr.Write(batch, nil); err != nil {
			tr.Discard()
			return err
		}
		if written < half && end >= half && commitHook != nil {
			commitHook()
		}
		written, start = end, end
	}
	if err := tr.Commit(); err != nil {
		tr.Discard()
		return err
	}
	return nil
}

// collectPlayerOpsLocked returns non-deleted player ops stored in c. The caller holds c.mu.
func (c *Commit) collectPlayerOpsLocked() []commitOp {
	if len(c.players) == 0 {
		return nil
	}
	ops := make([]commitOp, 0, len(c.players))
	for key := range c.players {
		if i, ok := c.index[key]; ok {
			if op := c.ops[i]; !op.del {
				ops = append(ops, op)
			}
		}
	}
	return ops
}

// restorePlayers writes at once the records of players saved into c, which
// failed to commit. The caller holds cmu.
func (db *DB) restorePlayers(c *Commit) {
	c.mu.Lock()
	ops := c.collectPlayerOpsLocked()
	c.mu.Unlock()
	db.restorePlayersOps(ops)
}

func (db *DB) restorePlayersOps(ops []commitOp) {
	if len(ops) == 0 {
		return
	}
	b := new(leveldb.Batch)
	for _, op := range ops {
		b.Put(op.key, op.value)
	}
	if err := db.writeDirect(b); err != nil {
		db.conf.Log.Error("save players of a failed commit: " + err.Error())
	}
}

// lastCheckpoint reads the record of the last checkpoint committed. ok is
// false if the DB holds none.
func (db *DB) lastCheckpoint() (r checkpointRecord, ok bool, err error) {
	b, err := db.ldb.Get([]byte(keyCheckpoint), nil)
	if errors.Is(err, leveldb.ErrNotFound) {
		return r, false, nil
	} else if err != nil {
		return r, false, err
	}
	if err := nbt.UnmarshalEncoding(b, &r, nbt.LittleEndian); err != nil {
		return r, false, fmt.Errorf("decode %s: %w", keyCheckpoint, err)
	}
	return r, true, nil
}

// levelDatCheckpointID returns the checkpoint ID stored in d's ExtraState, if present.
func levelDatCheckpointID(d *leveldat.Data) (int64, bool) {
	extra := d.ExtraState
	if len(extra) == 0 {
		extra = d.LegacyExtraState
	}
	if extra == nil {
		return 0, false
	}
	id, ok := extra[levelDatCheckpointIDKey].(int64)
	return id, ok
}

// reconcile takes the settings of the last checkpoint the DB committed if
// level.dat is older than it, as a crash between the commit and the write
// of level.dat leaves it: level.dat is written after each commit. found
// reports whether a level.dat was read; if not, the checkpoint's settings
// are taken whenever there is one.
func (db *DB) reconcile(found bool) (bool, error) {
	r, ok, err := db.lastCheckpoint()
	if err != nil || !ok {
		return found, err
	}
	ldatID, hasID := levelDatCheckpointID(db.ldat)
	if found {
		if hasID {
			if r.ID <= ldatID {
				return found, nil
			}
		} else if r.CurrentTick < db.ldat.CurrentTick {
			return found, nil
		}
	}
	l, err := leveldat.Read(bytes.NewReader(r.LevelDat))
	if err != nil {
		return found, fmt.Errorf("read the level.dat of %s: %w", keyCheckpoint, err)
	}
	var data leveldat.Data
	if err := l.Unmarshal(&data); err != nil {
		return found, fmt.Errorf("decode the level.dat of %s: %w", keyCheckpoint, err)
	}
	if found && !hasID && r.CurrentTick == db.ldat.CurrentTick {
		if _, cpHasID := levelDatCheckpointID(&data); !cpHasID {
			return found, nil
		}
	}
	if found {
		if hasID {
			db.conf.Log.Warn("level.dat is older than the last checkpoint: its settings are taken from the checkpoint.", "checkpoint", r.ID, "level.dat checkpoint", ldatID, "level.dat tick", db.ldat.CurrentTick, "checkpoint tick", r.CurrentTick)
		} else {
			db.conf.Log.Warn("level.dat is older than the last checkpoint: its settings are taken from the checkpoint.", "checkpoint", r.ID, "level.dat tick", db.ldat.CurrentTick, "checkpoint tick", r.CurrentTick)
		}
	} else {
		db.conf.Log.Warn("level.dat is missing: the settings are taken from the last checkpoint.", "checkpoint", r.ID)
	}
	*db.ldat = data
	return true, nil
}
