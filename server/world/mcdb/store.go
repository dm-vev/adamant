package mcdb

import (
	"slices"

	"github.com/df-mc/goleveldb/leveldb"
	"github.com/df-mc/goleveldb/leveldb/util"
)

// getter reads the database or a commit. The key is borrowed for the call.
type getter interface {
	get(key []byte) ([]byte, error)
}

// store reads the DB and writes directly or through a commit. It copies
// each key before returning and takes ownership of the value.
type store interface {
	getter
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
