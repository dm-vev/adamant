package chunk

import (
	"bytes"
	"reflect"
	"slices"
	"sync"
	"sync/atomic"

	"github.com/dm-vev/adamant/net/nbt"
	"github.com/dm-vev/adamant/server/internal/gamedata"
)

const (
	diskDecodeCacheMask   = 8191
	diskStateEncCacheMask = 4095
)

type diskDecodeEntry struct {
	raw string
	rid uint32
}

type diskStateEncEntry struct {
	rid     uint32
	stateID uint32
	raw     []byte
}

type diskCodecCache struct {
	blockCount int
	enc        []atomic.Pointer[[]byte]
	stateEnc   [diskStateEncCacheMask + 1]atomic.Pointer[diskStateEncEntry]
	dec        [diskDecodeCacheMask + 1]atomic.Pointer[diskDecodeEntry]
}

var diskCodecCaches sync.Map

func diskCodecCacheFor(br BlockRegistry) *diskCodecCache {
	if br == nil {
		return nil
	}
	rt := reflect.TypeOf(br)
	if rt == nil || !rt.Comparable() {
		return nil
	}
	count := br.BlockCount()
	if v, ok := diskCodecCaches.Load(br); ok {
		c := v.(*diskCodecCache)
		if c.blockCount == count {
			return c
		}
	}
	c := &diskCodecCache{
		blockCount: count,
		enc:        make([]atomic.Pointer[[]byte], count),
	}
	if count == 0 {
		diskCodecCaches.Store(br, c)
		return c
	}
	actual, _ := diskCodecCaches.LoadOrStore(br, c)
	existing := actual.(*diskCodecCache)
	if existing.blockCount != count {
		diskCodecCaches.Store(br, c)
		return c
	}
	return existing
}

func fnv64a(b []byte) uint64 {
	var h uint64 = 14695981039346656037
	for _, c := range b {
		h ^= uint64(c)
		h *= 1099511628211
	}
	return h
}

func writeCachedBlockEntry(buf *bytes.Buffer, blocks BlockRegistry, cache *diskCodecCache, v uint32) {
	if cache != nil && v < uint32(len(cache.enc)) {
		if cached := cache.enc[v].Load(); cached != nil {
			_, _ = buf.Write(*cached)
			return
		}
		name, props, _ := blocks.RuntimeIDToState(v)
		entry := blockEntry{Name: name, State: props, Version: CurrentBlockVersion}
		var tmp bytes.Buffer
		tmp.Grow(64)
		if !writeFastBlockEntry(&tmp, entry) {
			_ = nbt.NewEncoderWithEncoding(&tmp, nbt.LittleEndian).Encode(entry)
		}
		encoded := slices.Clone(tmp.Bytes())
		cache.enc[v].Store(&encoded)
		_, _ = buf.Write(encoded)
		return
	}
	name, props, _ := blocks.RuntimeIDToState(v)
	entry := blockEntry{Name: name, State: props, Version: CurrentBlockVersion}
	if !writeFastBlockEntry(buf, entry) {
		_ = nbt.NewEncoderWithEncoding(buf, nbt.LittleEndian).Encode(entry)
	}
}

func tryDecodeCachedBlockEntry(buf *bytes.Buffer, blocks BlockRegistry, cache *diskCodecCache, scratch map[string]any) (uint32, map[string]any, bool) {
	if cache != nil {
		data := buf.Bytes()
		if end, ok := skipFastNBTCompound(data); ok {
			raw := data[:end]
			slot := fnv64a(raw) & diskDecodeCacheMask
			if entry := cache.dec[slot].Load(); entry != nil && entry.raw == string(raw) {
				buf.Next(end)
				return entry.rid, scratch, true
			}
			rid, nextScratch, decoded := tryDecodeFastBlockEntry(buf, blocks, scratch)
			if decoded {
				cache.dec[slot].Store(&diskDecodeEntry{raw: string(raw), rid: rid})
			}
			return rid, nextScratch, decoded
		}
	}
	return tryDecodeFastBlockEntry(buf, blocks, scratch)
}

func writeCachedBlockEntryWithState(buf *bytes.Buffer, blocks BlockRegistry, cache *diskCodecCache, v, stateID uint32) {
	slot := ((uint64(v) * 2654435761) ^ (uint64(stateID) * 2246822519)) & diskStateEncCacheMask
	if cache != nil {
		if cached := cache.stateEnc[slot].Load(); cached != nil && cached.rid == v && cached.stateID == stateID {
			_, _ = buf.Write(cached.raw)
			return
		}
	}
	name, props, _ := blocks.RuntimeIDToState(v)
	native := map[string]any{
		"name": name, "states": props, "version": CurrentBlockVersion,
	}
	if sName, sProps, found := gamedata.BlockStateFromID(stateID); found {
		native["adamant:state"] = map[string]any{"name": sName, "properties": sProps}
	}
	var tmp bytes.Buffer
	tmp.Grow(128)
	_ = nbt.NewEncoderWithEncoding(&tmp, nbt.LittleEndian).Encode(native)
	raw := slices.Clone(tmp.Bytes())
	if cache != nil {
		cache.stateEnc[slot].Store(&diskStateEncEntry{rid: v, stateID: stateID, raw: raw})
	}
	_, _ = buf.Write(raw)
}
