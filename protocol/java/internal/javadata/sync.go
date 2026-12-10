package javadata

import "slices"

// KnownPack identifies a data pack exchanged via Clientbound/ServerboundSelectKnownPacks.
type KnownPack struct {
	Namespace string
	ID        string
	Version   string
}

// CoreKnownPack returns the vanilla 26.3 core known pack identifier.
func CoreKnownPack() KnownPack {
	return KnownPack{Namespace: "minecraft", ID: "core", Version: MinecraftVersion}
}

// HasCoreKnownPack reports whether packs contains the vanilla 26.3 core known pack.
func HasCoreKnownPack(packs []KnownPack) bool {
	core := CoreKnownPack()
	for _, p := range packs {
		if p == core {
			return true
		}
	}
	return false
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

func loadSyncRegistries() error {
	r, err := readGzipAsset("data/syncregistries.bin.gz", "JAVASYN1\x00")
	if err != nil {
		return err
	}
	count, err := r.uvarint()
	if err != nil {
		return err
	}
	regs := make([]syncRegistryData, count)
	idxMap := make(map[string]*registryIndex, count)
	for i := range count {
		sr, idx, err := readOneSyncRegistry(r)
		if err != nil {
			return err
		}
		regs[i] = sr
		idxMap[sr.name] = idx
	}
	syncRegs = regs
	syncRegIndex = idxMap
	return nil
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

// SynchronizedRegistries returns all 32 network-synchronized registries ready for
// ClientboundRegistryDataPacket. If knownPacks omits minecraft:core 26.3, every
// entry includes its serialized fallback network NBT bytes.
func SynchronizedRegistries(knownPacks []KnownPack) []SynchronizedRegistry {
	ensureLoaded()
	hasCore := HasCoreKnownPack(knownPacks)
	out := make([]SynchronizedRegistry, len(syncRegs))
	for i, sr := range syncRegs {
		out[i] = SynchronizedRegistry{
			Name:    sr.name,
			Entries: buildSyncEntries(sr.entries, hasCore),
		}
	}
	return out
}

// SynchronizedRegistryEntries returns the packed entries for a single named
// synchronized registry, honoring client knownPacks.
func SynchronizedRegistryEntries(registry string, knownPacks []KnownPack) ([]RegistryEntry, bool) {
	ensureLoaded()
	reg := normalizeID(registry)
	hasCore := HasCoreKnownPack(knownPacks)
	for _, sr := range syncRegs {
		if sr.name == reg {
			return buildSyncEntries(sr.entries, hasCore), true
		}
	}
	return nil, false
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

// SynchronizedRegistryNames returns the ordered identifiers of all 32 synchronized registries.
func SynchronizedRegistryNames() []string {
	ensureLoaded()
	names := make([]string, len(syncRegs))
	for i, sr := range syncRegs {
		names[i] = sr.name
	}
	return names
}
