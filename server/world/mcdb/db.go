package mcdb

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/df-mc/goleveldb/leveldb"
	"github.com/df-mc/goleveldb/leveldb/opt"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/mcdb/leveldat"
)

// DB implements a world provider for the Minecraft world format, which
// is based on a leveldb database.
type DB struct {
	conf Config
	ldb  *leveldb.DB
	dir  string
	ldat *leveldat.Data
	lmu  sync.Mutex
	// wmu serialises the writes of level.dat, which happen outside lmu.
	// It is taken before lmu.
	wmu sync.Mutex
	// emu serialises column stores, which read the stored entity lists
	// and records of other chunks to decide what to delete.
	emu      sync.Mutex
	set      *world.Settings
	endFight map[string]any

	// cmu guards open, the commit open, if any (BeginCommit). A commit
	// holds it while it writes.
	cmu  sync.Mutex
	open *Commit
	// directWrite, if not nil, is called before each write to the
	// database outside a commit, for tests.
	directWrite func()
	// copiesTables is set once a snapshot could not hard-link a table and
	// copied it, which is logged once.
	copiesTables atomic.Bool
	// Close sets closed while holding the snapshot gate, wmu, cmu and lmu.
	closed bool
}

// Dir returns the folder of the world of the DB, which holds its level.dat
// and its database in db.
func (db *DB) Dir() string { return db.dir }

func worldDataKey(namespace string) []byte { return []byte("adamant:data:" + namespace) }

// Open creates a new provider reading and writing from/to files under the path
// passed using default options. If a world is present at the path, Open will
// parse its data and initialise the world with it. If the data cannot be
// parsed, an error is returned.
func Open(dir string) (*DB, error) {
	var conf Config
	return conf.Open(dir)
}

// SetBlockRegistry updates the block registry used for chunk and scheduled update encoding/decoding.
// It should be called before any columns are loaded or stored.
func (db *DB) SetBlockRegistry(br world.BlockRegistry) {
	if br == nil {
		br = world.DefaultBlockRegistry
	}
	br.Finalize()
	db.conf.Blocks = br
}

// Settings returns the world.Settings of the world loaded by the DB.
func (db *DB) Settings() *world.Settings {
	return db.set
}

// SaveSettings saves the world.Settings passed to the level.dat.
func (db *DB) SaveSettings(s *world.Settings) {
	s = s.Snapshot()
	db.lmu.Lock()
	defer db.lmu.Unlock()
	db.ldat.PutSettings(s)
}

// LoadWorldData reads an opaque Adamant-owned namespaced payload.
func (db *DB) LoadWorldData(namespace string) ([]byte, error) {
	db.lmu.Lock()
	defer db.lmu.Unlock()
	return db.ldb.Get(worldDataKey(namespace), nil)
}

// SaveWorldData writes an opaque Adamant-owned namespaced payload.
func (db *DB) SaveWorldData(namespace string, data []byte) error {
	db.lmu.Lock()
	defer db.lmu.Unlock()
	return db.putDirect(worldDataKey(namespace), data)
}

// NewColumnIterator returns a ColumnIterator that may be used to iterate over all
// position/chunk pairs in a database.
// An IteratorRange r may be passed to specify limits in terms of what chunks
// should be read. r may be set to nil to read all chunks from the DB.
func (db *DB) NewColumnIterator(r *IteratorRange) *ColumnIterator {
	if r == nil {
		r = &IteratorRange{}
	}
	return newColumnIterator(db, r)
}

// WriteSettings writes the settings last passed to SaveSettings to
// level.dat at once, atomically and keeping level.dat_old, as Close does,
// and the name of the world to levelname.txt. It implements
// world.SettingsWriter.
func (db *DB) WriteSettings() error {
	db.wmu.Lock()
	defer db.wmu.Unlock()
	if db.closed {
		return leveldb.ErrClosed
	}
	if db.readOnly() {
		return leveldb.ErrReadOnly
	}
	db.lmu.Lock()
	ldat, name, err := db.marshalLevelDat()
	db.lmu.Unlock()
	if err != nil {
		return fmt.Errorf("write settings: %w", err)
	}
	if err := db.writeLevelDat(ldat, name); err != nil {
		return fmt.Errorf("write settings: %w", err)
	}
	return nil
}

// marshalLevelDat encodes the level.dat held in memory, with the time it was
// last played set to now, and returns it with the name of the world. The
// caller holds lmu.
func (db *DB) marshalLevelDat() (*leveldat.LevelDat, string, error) {
	db.ldat.LastPlayed = time.Now().Unix()
	var ldat leveldat.LevelDat
	if err := ldat.Marshal(*db.ldat); err != nil {
		return nil, "", err
	}
	return &ldat, db.ldat.LevelName, nil
}

// writeLevelDat writes ldat to level.dat and name to levelname.txt. The
// caller holds wmu.
func (db *DB) writeLevelDat(ldat *leveldat.LevelDat, name string) error {
	if err := ldat.WriteFile(filepath.Join(db.dir, "level.dat")); err != nil {
		return err
	}
	if err := writeFileAtomicSimple(filepath.Join(db.dir, "levelname.txt"), []byte(name)); err != nil {
		return fmt.Errorf("write levelname.txt: %w", err)
	}
	return nil
}

func writeFileAtomicSimple(path string, data []byte) error {
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0644)
	if err != nil {
		return err
	}
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return syncDir(filepath.Dir(path))
}

func (db *DB) readOnly() bool {
	return db.conf.LDBOptions != nil && db.conf.LDBOptions.ReadOnly
}

func (db *DB) syncWAL() error {
	if db.readOnly() {
		return nil
	}
	return db.ldb.Delete([]byte("adamant:wal_sync"), &opt.WriteOptions{Sync: true})
}

// Close closes the provider, saving any file that might need to be saved, such as the level.dat.
func (db *DB) Close() error {
	gate := db.retainSnapshotGate()
	defer db.releaseSnapshotGate()
	gate.mu.Lock()
	defer gate.mu.Unlock()
	// Follow lock order wmu -> cmu -> lmu (Commit.Commit holds cmu -> lmu).
	db.wmu.Lock()
	defer db.wmu.Unlock()
	db.cmu.Lock()
	defer db.cmu.Unlock()
	db.lmu.Lock()
	defer db.lmu.Unlock()
	if db.closed {
		return nil
	}
	db.closed = true

	if old := db.open; old != nil {
		if !db.readOnly() {
			db.restorePlayers(old)
		}
		old.end()
	}

	var err error
	if !db.readOnly() {
		if syncErr := db.syncWAL(); syncErr != nil {
			err = fmt.Errorf("close: sync wal: %w", syncErr)
		}
		ldat, name, marshalErr := db.marshalLevelDat()
		if marshalErr != nil {
			err = errors.Join(err, fmt.Errorf("close: %w", marshalErr))
		} else if writeErr := db.writeLevelDat(ldat, name); writeErr != nil {
			err = errors.Join(err, fmt.Errorf("close: %w", writeErr))
		}
	}
	return errors.Join(err, db.ldb.Close())
}

// syncDir syncs the directory at dir, so that the files made in it reach
// the disk.
func syncDir(dir string) error {
	if runtime.GOOS == "windows" {
		// A directory cannot be opened for syncing on Windows, where NTFS
		// journals the files made itself.
		return nil
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	err = d.Sync()
	if cerr := d.Close(); err == nil {
		err = cerr
	}
	return err
}
