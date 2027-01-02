package world

import (
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dm-vev/adamant/server/block/cube"
)

const (
	// faultLogInterval is how long the log stays quiet about a key after a
	// line about it.
	faultLogInterval = time.Minute
	// faultLogKeys is how many keys the log of faults remembers at most.
	faultLogKeys = 256
)

// faultLogKey is what the log of faults limits the lines of.
type faultLogKey struct {
	kind FaultKind
	typ  string
}

// faultLogEntry is what the log of faults remembers of a key.
type faultLogEntry struct {
	// logged is when the last line about the key was logged.
	logged time.Time
	// suppressed counts the panics of the key since that were not logged.
	suppressed int
}

// quarantineKey is an offender in quarantine: an entity, the block entity
// at a position or a block at a position.
type quarantineKey struct {
	entity      *EntityHandle
	pos         cube.Pos
	name        string
	blockEntity bool
}

// faults is what a world keeps of the panics of its game: the rate-limited
// log and the offenders in quarantine. Region workers report faults at the
// same time, hence the lock.
type faults struct {
	mu          sync.Mutex
	now         func() time.Time
	entries     map[faultLogKey]*faultLogEntry
	quarantined map[quarantineKey]Fault
	// failed is set once the world failed: it reported a fatal fault.
	failed atomic.Bool
}

// faultLine is a line the log of faults is to log.
type faultLine struct {
	msg   string
	f     Fault
	stack bool
}

// record decides what to log about f, which happened at now, and returns
// the lines: none if the key of f logged less than faultLogInterval ago,
// one otherwise, after a summary of the key evicted to make room for it,
// if any.
func (l *faults) record(f Fault, now time.Time) []faultLine {
	key := faultLogKey{kind: f.Kind, typ: f.Type}
	e, ok := l.entries[key]
	if ok && now.Sub(e.logged) < faultLogInterval {
		e.suppressed++
		return nil
	}
	var lines []faultLine
	if !ok {
		if l.entries == nil {
			l.entries = make(map[faultLogKey]*faultLogEntry)
		}
		if len(l.entries) >= faultLogKeys {
			if line, evicted := l.evictOldest(); evicted {
				lines = append(lines, line...)
			}
		}
		e = &faultLogEntry{}
		l.entries[key] = e
	}
	msg := f.Kind.String() + " panicked"
	if e.suppressed > 0 {
		msg = summary(e.suppressed, f.Kind, f.Type, e.logged)
	}
	e.logged, e.suppressed = now, 0
	return append(lines, faultLine{msg: msg, f: f, stack: true})
}

// evictOldest forgets the key that logged longest ago, returning a summary
// of its panics not logged, if any.
func (l *faults) evictOldest() ([]faultLine, bool) {
	var (
		oldest faultLogKey
		entry  *faultLogEntry
	)
	for k, e := range l.entries {
		if entry == nil || e.logged.Before(entry.logged) {
			oldest, entry = k, e
		}
	}
	if entry == nil {
		return nil, false
	}
	delete(l.entries, oldest)
	if entry.suppressed == 0 {
		return nil, true
	}
	return []faultLine{{msg: summary(entry.suppressed, oldest.kind, oldest.typ, entry.logged), f: Fault{Kind: oldest.kind, Type: oldest.typ}}}, true
}

// summary is the line logged for n panics of a key not logged since a
// line about it at since.
func summary(n int, kind FaultKind, typ string, since time.Time) string {
	return fmt.Sprintf("%d more panics of %v %v since %v", n, kind, typ, since.Format(time.TimeOnly))
}

// log logs line through log.
func (line faultLine) log(log *slog.Logger) {
	f := line.f
	attrs := make([]any, 0, 16)
	if f.Type != "" {
		attrs = append(attrs, "type", f.Type)
	}
	if f.Entity != nil {
		attrs = append(attrs, "uuid", f.Entity.UUID().String())
	}
	if line.stack {
		attrs = append(attrs, "pos", f.Pos.String(), "count", f.Count)
		if f.Quarantined {
			attrs = append(attrs, "quarantined", true)
		}
		attrs = append(attrs, "panic", fmt.Sprint(f.Value), "stack", string(f.Stack))
	}
	log.Error(line.msg, attrs...)
}

// faultLog returns the logger of the faults of kind: that of generation for
// the panics of generator workers and light fills, the world's otherwise.
func (w *World) faultLog(kind FaultKind) *slog.Logger {
	if kind == FaultGeneration {
		return w.genLog
	}
	return w.log
}

// reportFault reports the fault f of the world: it is logged, rate-limited
// by kind and type, and passed to Config.Fault. A fault with Quarantined
// set lists its offender, of key, as quarantined.
func (w *World) reportFault(f Fault, key quarantineKey) {
	f.World = w
	w.logFault(f, key)
	if hook := w.conf.Fault; hook != nil {
		w.callFaultHook("Config.Fault", hook, f)
	}
}

// A plugin reporting a fault can itself panic. Record that panic at its
// own recovery site without calling the failing hook again.
func (w *World) callFaultHook(name string, hook func(Fault), f Fault) {
	defer func() {
		if r := recover(); r != nil {
			g := newFault(FaultTransaction, r)
			g.World, g.Type = w, name
			w.logFault(g, quarantineKey{})
		}
	}()
	hook(f)
}

func (w *World) logFault(f Fault, key quarantineKey) {
	f.check()
	l := &w.faults
	l.mu.Lock()
	lines := l.record(f, l.clock()())
	if f.Quarantined {
		if l.quarantined == nil {
			l.quarantined = make(map[quarantineKey]Fault)
		}
		// Neither the callback nor a reader of Quarantined owns this copy.
		f.Stack = slices.Clone(f.Stack)
		l.quarantined[key] = f
	}
	l.mu.Unlock()
	for _, line := range lines {
		line.log(w.faultLog(line.f.Kind))
	}
}

// clock returns the clock of the log of faults.
func (l *faults) clock() func() time.Time {
	if l.now != nil {
		return l.now
	}
	return time.Now
}

// release takes the offender of key out of quarantine, as when it leaves
// the world or is replaced.
func (w *World) release(key quarantineKey) {
	l := &w.faults
	l.mu.Lock()
	delete(l.quarantined, key)
	l.mu.Unlock()
}

// releaseChunk takes the blocks and block entities of the chunk at pos out
// of quarantine, as when it unloads.
func (w *World) releaseChunk(pos ChunkPos) {
	l := &w.faults
	l.mu.Lock()
	defer l.mu.Unlock()
	for key := range l.quarantined {
		if key.entity == nil && chunkPosFromBlockPos(key.pos) == pos {
			delete(l.quarantined, key)
		}
	}
}

// Quarantined returns the faults that quarantined the offenders of the
// world still in quarantine: entities, block entities and blocks that
// panicked FaultLimit times within FaultWindow ticks. They no longer tick,
// but are still saved. It is ordered by kind, type and position, and may be
// called from any goroutine.
func (w *World) Quarantined() []Fault {
	l := &w.faults
	l.mu.Lock()
	out := make([]Fault, 0, len(l.quarantined))
	for _, f := range l.quarantined {
		f.Stack = slices.Clone(f.Stack)
		out = append(out, f)
	}
	l.mu.Unlock()
	slices.SortFunc(out, func(a, b Fault) int {
		if a.Kind != b.Kind {
			return int(a.Kind) - int(b.Kind)
		}
		if a.Type != b.Type {
			if a.Type < b.Type {
				return -1
			}
			return 1
		}
		for i := range a.Pos {
			if a.Pos[i] != b.Pos[i] {
				return a.Pos[i] - b.Pos[i]
			}
		}
		return 0
	})
	return out
}

// fail fails the world for the fault f, which nothing could be blamed for:
// it marks the world failed and reports f, logging it and passing it to
// Config.Fatal. A failed world no longer simulates: its ticks only have the
// controllers of its players act, so that their clients can leave it and be
// saved. Its transactions still run, and closing it still saves it. Once
// failed, a world logs the faults it fails for again as other faults,
// rate-limited, and calls Config.Fatal no more.
func (w *World) fail(f Fault) {
	f.Kind, f.World = FaultFatal, w
	f.check()
	l := &w.faults
	if !l.failed.CompareAndSwap(false, true) {
		l.mu.Lock()
		lines := l.record(f, l.clock()())
		l.mu.Unlock()
		for _, line := range lines {
			line.log(w.log)
		}
		return
	}
	faultLine{msg: "world failed", f: f, stack: true}.log(w.log)
	if hook := w.conf.Fatal; hook != nil {
		w.callFaultHook("Config.Fatal", hook, f)
	}
}
