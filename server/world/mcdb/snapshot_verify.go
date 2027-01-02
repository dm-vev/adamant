package mcdb

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/df-mc/goleveldb/leveldb"
	"github.com/df-mc/goleveldb/leveldb/opt"
	"github.com/dm-vev/adamant/net/nbt"
	"github.com/dm-vev/adamant/server/world/mcdb/leveldat"
)

// VerifyBackup verifies the copy of a world in the folder dir, as Snapshot
// makes one, and returns the record of the last checkpoint it holds, whose
// ID is 0 if it holds none, as a world that was never checkpointed:
//
//  1. the manifest named by db/CURRENT is read whole; every table it names
//     is there, of the size it records; the journals it needs follow it
//     without a missing write, and end with a whole record;
//  2. the database is opened read-only, the journals replayed with every
//     checksum checked, and the record adamant:checkpoint is read and
//     decoded, with the level.dat it holds and the world's level.dat;
//  3. if full, every key of the database is read, checking the checksum of
//     every block of its tables.
func VerifyBackup(dir string, full bool) (CheckpointRecord, error) {
	dbDir := filepath.Join(dir, "db")
	if err := verifyFiles(dbDir); err != nil {
		return CheckpointRecord{}, err
	}
	ldb, err := leveldb.OpenFile(dbDir, &opt.Options{ReadOnly: true, Strict: opt.StrictAll})
	if err != nil {
		return CheckpointRecord{}, fmt.Errorf("open the database: %w", err)
	}
	defer ldb.Close()
	var rec CheckpointRecord
	b, err := ldb.Get([]byte(keyCheckpoint), nil)
	switch {
	case errors.Is(err, leveldb.ErrNotFound):
	case err != nil:
		return CheckpointRecord{}, fmt.Errorf("read %s: %w", keyCheckpoint, err)
	default:
		var r checkpointRecord
		if err := nbt.UnmarshalEncoding(b, &r, nbt.LittleEndian); err != nil {
			return CheckpointRecord{}, fmt.Errorf("decode %s: %w", keyCheckpoint, err)
		}
		if r.ID <= 0 {
			return CheckpointRecord{}, fmt.Errorf("%s has ID %d", keyCheckpoint, r.ID)
		}
		l, err := leveldat.Read(bytes.NewReader(r.LevelDat))
		if err == nil {
			err = l.Unmarshal(&leveldat.Data{})
		}
		if err != nil {
			return CheckpointRecord{}, fmt.Errorf("decode the level.dat of %s: %w", keyCheckpoint, err)
		}
		rec = recordOf(r)
	}
	if err := decodeLevelDat(filepath.Join(dir, "level.dat"), "level.dat", &leveldat.Data{}); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return CheckpointRecord{}, err
	}
	if full {
		it := ldb.NewIterator(nil, &opt.ReadOptions{DontFillCache: true, Strict: opt.StrictAll | opt.StrictOverride})
		for it.Next() {
		}
		it.Release()
		if err := it.Error(); err != nil {
			return CheckpointRecord{}, fmt.Errorf("read the database: %w", err)
		}
	}
	return rec, nil
}

// verifyFiles checks the files of the database in the folder dir: the
// manifest CURRENT names, read whole, the tables it names, of the sizes it
// records, and the journals after it, each whole and following it.
func verifyFiles(dir string) error {
	current, err := os.ReadFile(filepath.Join(dir, "CURRENT"))
	if err != nil {
		return err
	}
	manifest := strings.TrimSuffix(string(current), "\n")
	if _, ok := manifestNum(manifest); !ok || len(current) == len(manifest) {
		return fmt.Errorf("CURRENT names no manifest: %q", current)
	}
	var m manifestState
	if err := scanWhole(filepath.Join(dir, manifest), -1, m.apply); err != nil {
		return fmt.Errorf("read %v: %w", manifest, err)
	}
	if !m.hasJournal || !m.hasSeq {
		return fmt.Errorf("%v names no journal or sequence number", manifest)
	}
	for _, t := range m.sortedTables() {
		name, err := tableName(dir, t.num)
		if err != nil {
			return err
		}
		fi, err := os.Stat(filepath.Join(dir, name))
		if errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("the table %v that %v names is missing", name, manifest)
		} else if err != nil {
			return err
		}
		if fi.Size() != t.size {
			return fmt.Errorf("the table %v is %d bytes, %v says %d", name, fi.Size(), manifest, t.size)
		}
	}
	journals, err := listJournals(dir, &m)
	if err != nil {
		return err
	}
	if !slices.Contains(journals, m.journal) {
		return fmt.Errorf("the journal %06d.log that %v names is missing", m.journal, manifest)
	}
	seq := sequence{next: m.seq + 1}
	for _, num := range journals {
		seq.allowPrev = m.prevJournal != 0 && num == m.prevJournal
		name := fmt.Sprintf("%06d.log", num)
		if err := scanWhole(filepath.Join(dir, name), batchHeaderLen, seq.follow); err != nil {
			return fmt.Errorf("read %v: %w", name, err)
		}
	}
	return nil
}

// scanWhole reads the log at path with scanLog and checks that it ends with
// a whole record.
func scanWhole(path string, keep int, f func(rec []byte) error) error {
	in, err := os.Open(path)
	if err != nil {
		return err
	}
	defer in.Close()
	fi, err := in.Stat()
	if err != nil {
		return err
	}
	n, err := scanLog(context.Background(), in, fi.Size(), nil, keep, f)
	if err != nil {
		return err
	}
	// Nothing follows the last record but, at most, the padding of its
	// block.
	if rest := fi.Size() - n; rest != 0 && (rest >= logHeaderSize || n%logBlockSize+rest != logBlockSize) {
		return fmt.Errorf("%d bytes after its last whole record", rest)
	}
	return nil
}
