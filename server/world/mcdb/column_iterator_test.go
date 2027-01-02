package mcdb

import (
	"errors"
	"testing"

	"github.com/df-mc/goleveldb/leveldb/iterator"
	"github.com/df-mc/goleveldb/leveldb/util"
)

type failingKeyIter struct {
	nonChunkRemaining int
	err               error
	released          bool
}

func (f *failingKeyIter) Next() bool {
	if f.nonChunkRemaining > 0 {
		f.nonChunkRemaining--
		return true
	}
	return false
}
func (f *failingKeyIter) Key() []byte                 { return []byte("non-chunk-key") }
func (f *failingKeyIter) Value() []byte               { return nil }
func (f *failingKeyIter) Error() error                { return f.err }
func (f *failingKeyIter) Release()                    { f.released = true }
func (f *failingKeyIter) First() bool                 { return false }
func (f *failingKeyIter) Last() bool                  { return false }
func (f *failingKeyIter) Seek([]byte) bool            { return false }
func (f *failingKeyIter) Prev() bool                  { return false }
func (f *failingKeyIter) Valid() bool                 { return f.nonChunkRemaining > 0 }
func (f *failingKeyIter) SetReleaser(util.Releaser)   {}
func (f *failingKeyIter) ReleaseSetter(util.Releaser) {}

var _ iterator.Iterator = (*failingKeyIter)(nil)

func TestColumnIteratorLoopAndErrorPropagation(t *testing.T) {
	wantErr := errors.New("leveldb scan failure")
	// 150000 non-chunk keys would risk stack overflow under recursion.
	mock := &failingKeyIter{nonChunkRemaining: 150000, err: wantErr}
	it := &ColumnIterator{
		dbIter: mock,
		r:      &IteratorRange{},
		seen:   make(map[dbKey]struct{}),
	}
	if it.Next() {
		t.Fatal("expected Next() to return false on EOF/error")
	}
	if !errors.Is(it.Error(), wantErr) {
		t.Fatalf("Error() = %v, want %v", it.Error(), wantErr)
	}
	it.Release()
	if !mock.released {
		t.Fatal("expected underlying iterator to be released")
	}
}
