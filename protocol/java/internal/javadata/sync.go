package javadata

import "slices"

// KnownPack identifies a data pack exchanged via Clientbound/ServerboundSelectKnownPacks.
type KnownPack struct {
	Namespace string
	ID        string
	Version   string
}

// RegistryEntry represents one packed entry sent inside ClientboundRegistryDataPacket.
// When omitted due to a matching known pack, Data is nil; otherwise Data holds raw
// NbtIo.writeAnyTag network NBT bytes (tag byte + payload, no root name).
type RegistryEntry struct {
	Name string
	Data []byte
}

// SynchronizedRegistry holds one network-synchronized registry in protocol order.
type SynchronizedRegistry struct {
	Name    string
	Entries []RegistryEntry
}

type syncEntryData struct {
	name        string
	knownCore   bool
	fallbackNBT []byte
}

type syncRegistryData struct {
	name    string
	entries []syncEntryData
}

func loadSyncRegistries(dir string) ([]syncRegistryData, map[string]*registryIndex, error) {
	r, err := readGzipAsset(dir+"/syncregistries.bin.gz", "JAVASYN1\x00")
	if err != nil {
		return nil, nil, err
	}
	count, err := r.uvarint()
	if err != nil {
		return nil, nil, err
	}
	regs := make([]syncRegistryData, count)
	idxMap := make(map[string]*registryIndex, count)
	for i := range count {
		sr, idx, err := readOneSyncRegistry(r)
		if err != nil {
			return nil, nil, err
		}
		regs[i] = sr
		idxMap[sr.name] = idx
	}
	return regs, idxMap, nil
}

func readOneSyncRegistry(r *binReader) (syncRegistryData, *registryIndex, error) {
	name, err := r.str()
	if err != nil {
		return syncRegistryData{}, nil, err
	}
	n, err := r.uvarint()
	if err != nil {
		return syncRegistryData{}, nil, err
	}
	entries := make([]syncEntryData, n)
	names := make([]string, n)
	toID := make(map[string]int32, n)
	for i := range n {
		entryName, err := r.str()
		if err != nil {
			return syncRegistryData{}, nil, err
		}
		flags, err := r.byte()
		if err != nil {
			return syncRegistryData{}, nil, err
		}
		nbt, err := r.bytes()
		if err != nil {
			return syncRegistryData{}, nil, err
		}
		entries[i] = syncEntryData{name: entryName, knownCore: (flags & 1) != 0, fallbackNBT: nbt}
		names[i] = entryName
		toID[entryName] = int32(i)
	}
	return syncRegistryData{name: name, entries: entries}, &registryIndex{names: names, toID: toID}, nil
}

// CoreKnownPack returns the vanilla core known pack identifier for this table's exact exported version.
func (t *Table) CoreKnownPack() KnownPack {
	return KnownPack{Namespace: "minecraft", ID: "core", Version: t.meta.Version}
}

// HasCoreKnownPack reports whether packs contains this table's exact vanilla core known pack.
func (t *Table) HasCoreKnownPack(packs []KnownPack) bool {
	return slices.Contains(packs, t.CoreKnownPack())
}

// SynchronizedRegistries returns all network-synchronized registries for this table ready for
// ClientboundRegistryDataPacket. If knownPacks omits this table's exact minecraft:core version,
// every entry includes its serialized fallback network NBT bytes.
func (t *Table) SynchronizedRegistries(knownPacks []KnownPack) []SynchronizedRegistry {
	hasCore := t.HasCoreKnownPack(knownPacks)
	out := make([]SynchronizedRegistry, len(t.syncRegs))
	for i, sr := range t.syncRegs {
		out[i] = SynchronizedRegistry{
			Name:    sr.name,
			Entries: buildSyncEntries(sr.entries, hasCore),
		}
	}
	return out
}

// SynchronizedRegistryEntries returns the packed entries for a single named
// synchronized registry, honoring client knownPacks.
func (t *Table) SynchronizedRegistryEntries(registry string, knownPacks []KnownPack) ([]RegistryEntry, bool) {
	reg := normalizeID(registry)
	hasCore := t.HasCoreKnownPack(knownPacks)
	for _, sr := range t.syncRegs {
		if sr.name == reg {
			return buildSyncEntries(sr.entries, hasCore), true
		}
	}
	return nil, false
}

// SynchronizedRegistryNames returns the ordered identifiers of all synchronized registries in this table.
func (t *Table) SynchronizedRegistryNames() []string {
	names := make([]string, len(t.syncRegs))
	for i, sr := range t.syncRegs {
		names[i] = sr.name
	}
	return names
}

func buildSyncEntries(src []syncEntryData, hasCore bool) []RegistryEntry {
	entries := make([]RegistryEntry, len(src))
	for i, e := range src {
		var data []byte
		if !hasCore || !e.knownCore {
			data = slices.Clone(e.fallbackNBT)
		}
		entries[i] = RegistryEntry{Name: e.name, Data: data}
	}
	return entries
}

// CoreKnownPack returns the vanilla 26.3 core known pack identifier.
func CoreKnownPack() KnownPack { return Latest().CoreKnownPack() }

// HasCoreKnownPack reports whether packs contains the vanilla 26.3 core known pack.
func HasCoreKnownPack(packs []KnownPack) bool { return Latest().HasCoreKnownPack(packs) }

// SynchronizedRegistries returns all 32 network-synchronized registries ready for
// ClientboundRegistryDataPacket. If knownPacks omits minecraft:core 26.3, every
// entry includes its serialized fallback network NBT bytes.
func SynchronizedRegistries(knownPacks []KnownPack) []SynchronizedRegistry {
	return Latest().SynchronizedRegistries(knownPacks)
}

// SynchronizedRegistryEntries returns the packed entries for a single named
// synchronized registry, honoring client knownPacks.
func SynchronizedRegistryEntries(registry string, knownPacks []KnownPack) ([]RegistryEntry, bool) {
	return Latest().SynchronizedRegistryEntries(registry, knownPacks)
}

// SynchronizedRegistryNames returns the ordered identifiers of all 32 synchronized registries.
func SynchronizedRegistryNames() []string { return Latest().SynchronizedRegistryNames() }
