package mcdb

import (
	"bytes"
	"cmp"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/df-mc/goleveldb/leveldb/util"
)

// The format of the logs of LevelDB, its journals and its manifests: blocks
// of logBlockSize bytes, each a sequence of chunks of a header and a payload.
// A record is one full chunk, or a first chunk, middle chunks and a last
// chunk, in consecutive blocks.
const (
	logBlockSize  = 32 << 10
	logHeaderSize = 7

	chunkFull   = 1
	chunkFirst  = 2
	chunkMiddle = 3
	chunkLast   = 4

	// batchHeaderLen is the length of the header of a batch of writes, the
	// record of a journal: its sequence number and its number of writes.
	batchHeaderLen = 12
)

// scanLog reads the log r of size bytes, writing it to w if not nil, and
// calls f with the first keep bytes of each record, all of them if keep is
// negative. It returns the length of the log up to the end of its last
// whole record. The end of the log is as LevelDB leaves it while appending:
// a record whose chunks are not all there, or a chunk not all there, ends
// it.
func scanLog(ctx context.Context, r io.Reader, size int64, w io.Writer, keep int, f func(rec []byte) error) (int64, error) {
	if size < 0 {
		return 0, errors.New("negative log size")
	}
	// Small manifests and empty journals need less than a full block.
	buf := make([]byte, min(logBlockSize, size))
	var (
		off, whole int64
		in         bool
		rec        []byte
	)
	for off < size {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		n := int(min(logBlockSize, size-off))
		if _, err := io.ReadFull(r, buf[:n]); err != nil {
			return 0, err
		}
		if w != nil {
			if written, err := w.Write(buf[:n]); err != nil {
				return 0, err
			} else if written != n {
				return 0, io.ErrShortWrite
			}
		}
		b := buf[:n]
		for i := 0; len(b)-i >= logHeaderSize; {
			sum := binary.LittleEndian.Uint32(b[i:])
			length := int(binary.LittleEndian.Uint16(b[i+4:]))
			typ := b[i+6]
			end := i + logHeaderSize + length
			if end > len(b) {
				if n < logBlockSize {
					// The chunk LevelDB is writing.
					return whole, nil
				}
				return 0, fmt.Errorf("chunk at %d overflows its block", off+int64(i))
			}
			if util.NewCRC(b[i+6:end]).Value() != sum {
				return 0, fmt.Errorf("checksum mismatch of the chunk at %d", off+int64(i))
			}
			payload := b[i+logHeaderSize : end]
			switch {
			case (typ == chunkFull || typ == chunkFirst) && !in:
				rec, in = rec[:0], true
			case (typ == chunkMiddle || typ == chunkLast) && in:
			default:
				return 0, fmt.Errorf("chunk of type %d at %d out of order", typ, off+int64(i))
			}
			if keep < 0 {
				rec = append(rec, payload...)
			} else if len(rec) < keep {
				rec = append(rec, payload[:min(len(payload), keep-len(rec))]...)
			}
			i = end
			if typ == chunkFull || typ == chunkLast {
				in = false
				if err := f(rec); err != nil {
					return 0, fmt.Errorf("record ending at %d: %w", off+int64(i), err)
				}
				whole = off + int64(i)
			}
		}
		off += int64(n)
	}
	return whole, nil
}

// manifestNum parses the name of a manifest, MANIFEST-NNNNNN.
func manifestNum(name string) (int64, bool) {
	num, ok := strings.CutPrefix(name, "MANIFEST-")
	if !ok {
		return 0, false
	}
	n, err := strconv.ParseInt(num, 10, 64)
	return n, err == nil && n >= 0
}

// manifestState is the state of a database its manifest records: the
// tables of its version, the journal its writes after them start in, and
// the sequence number of the last write in its tables.
type manifestState struct {
	tables      map[tableKey]int64
	journal     int64
	prevJournal int64
	seq         uint64
	hasJournal  bool
	hasSeq      bool
}

// tableKey is a table of a manifestState: its level and number.
type tableKey struct {
	level uint64
	num   int64
}

// manifestTable is a table of a manifestState with its size.
type manifestTable struct {
	num  int64
	size int64
}

// The fields of the records of a manifest, which goleveldb calls session
// records.
const (
	recComparer       = 1
	recJournalNum     = 2
	recNextFileNum    = 3
	recSeqNum         = 4
	recCompPtr        = 5
	recDelTable       = 6
	recAddTable       = 7
	recPrevJournalNum = 9
)

// errBadRecord is the error of a record of a manifest that cannot be
// decoded.
var errBadRecord = errors.New("manifest record cannot be decoded")

// recordReader decodes the fields of a record of a manifest. Its first
// error stays.
type recordReader struct {
	r   *bytes.Reader
	err error
}

func (d *recordReader) uvarint() uint64 {
	if d.err != nil {
		return 0
	}
	x, err := binary.ReadUvarint(d.r)
	if err != nil {
		d.err = errBadRecord
	}
	return x
}

func (d *recordReader) num() int64 {
	x := int64(d.uvarint())
	if x < 0 {
		d.err = errBadRecord
	}
	return x
}

func (d *recordReader) skipBytes() {
	if n := d.uvarint(); d.err == nil && n > uint64(d.r.Len()) {
		d.err = errBadRecord
	} else if d.err == nil {
		_, _ = d.r.Seek(int64(n), io.SeekCurrent)
	}
}

// apply applies a record of the manifest: its deleted tables, then its
// added tables, as LevelDB does.
func (m *manifestState) apply(rec []byte) error {
	d := &recordReader{r: bytes.NewReader(rec)}
	var deleted []tableKey
	var added []tableKey
	var sizes []int64
	for d.err == nil && d.r.Len() > 0 {
		switch d.uvarint() {
		case recComparer:
			d.skipBytes()
		case recJournalNum:
			m.journal, m.hasJournal = d.num(), true
		case recPrevJournalNum:
			m.prevJournal = d.num()
		case recNextFileNum:
			d.num()
		case recSeqNum:
			m.seq, m.hasSeq = d.uvarint(), true
			if m.seq+1 == 0 {
				return errBadRecord
			}
		case recCompPtr:
			d.uvarint()
			d.skipBytes()
		case recDelTable:
			deleted = append(deleted, tableKey{level: d.uvarint(), num: d.num()})
		case recAddTable:
			added = append(added, tableKey{level: d.uvarint(), num: d.num()})
			sizes = append(sizes, d.num())
			d.skipBytes()
			d.skipBytes()
		default:
			d.err = errBadRecord
		}
	}
	if d.err != nil {
		return d.err
	}
	if m.tables == nil {
		m.tables = map[tableKey]int64{}
	}
	for _, k := range deleted {
		delete(m.tables, k)
	}
	for i, k := range added {
		m.tables[k] = sizes[i]
	}
	return nil
}

// sortedTables returns the tables of m, by number.
func (m *manifestState) sortedTables() []manifestTable {
	tables := make([]manifestTable, 0, len(m.tables))
	for k, size := range m.tables {
		tables = append(tables, manifestTable{num: k.num, size: size})
	}
	slices.SortFunc(tables, func(a, b manifestTable) int { return cmp.Compare(a.num, b.num) })
	return tables
}

// listJournals returns the numbers of the journals in the folder dir that a
// database recorded by m replays when opened, in order: those from its
// journal on.
func listJournals(dir string, m *manifestState) ([]int64, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var nums []int64
	for _, e := range entries {
		num, ok := strings.CutSuffix(e.Name(), ".log")
		if !ok {
			continue
		}
		n, err := strconv.ParseInt(num, 10, 64)
		if err != nil {
			continue
		}
		if n >= m.journal || (m.prevJournal != 0 && n == m.prevJournal) {
			nums = append(nums, n)
		}
	}
	slices.Sort(nums)
	return nums, nil
}

// sequence checks that the batches of writes of the journals follow each
// other: LevelDB numbers each write of a batch, one after the other, from
// the number after the last write of its tables.
type sequence struct {
	next      uint64
	allowPrev bool
}

// follow checks the batch whose header is rec.
func (s *sequence) follow(rec []byte) error {
	if len(rec) < batchHeaderLen {
		return errors.New("batch header too short")
	}
	seq, n := binary.LittleEndian.Uint64(rec), binary.LittleEndian.Uint32(rec[8:])
	end := seq + uint64(n)
	if end < seq {
		return errors.New("journal batch sequence overflows")
	}
	if seq < s.next {
		if s.allowPrev {
			if end > s.next {
				s.next = end
			}
			return nil
		}
		return raced("journal batch sequence %d precedes expected %d", seq, s.next)
	}
	if seq != s.next {
		if seq == 0 {
			return raced("journal batch sequence 0, expected %d", s.next)
		}
		return raced("the writes from %d to %d are missing", s.next, seq-1)
	}
	s.next = end
	return nil
}
