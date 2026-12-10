package javadata

import (
	"slices"
	"strings"
)

// TagEntry holds a single tag name and its ordered numeric registry element IDs.
type TagEntry struct {
	Name string
	IDs  []int32
}

// TagRegistry holds all vanilla network tags for one registry.
type TagRegistry struct {
	Registry string
	Tags     []TagEntry
}

func loadTags() error {
	r, err := readGzipAsset("data/tags.bin.gz", "JAVATAG1\x00")
	if err != nil {
		return err
	}
	regCount, err := r.uvarint()
	if err != nil {
		return err
	}
	regs := make([]TagRegistry, regCount)
	idx := make(map[string]map[string][]int32, regCount)
	for i := range regCount {
		tr, m, err := readTagRegistry(r)
		if err != nil {
			return err
		}
		regs[i] = tr
		idx[tr.Registry] = m
	}
	tagRegs = regs
	tagIndex = idx
	return nil
}

func readTagRegistry(r *binReader) (TagRegistry, map[string][]int32, error) {
	regName, err := r.str()
	if err != nil {
		return TagRegistry{}, nil, err
	}
	tagCount, err := r.uvarint()
	if err != nil {
		return TagRegistry{}, nil, err
	}
	tags := make([]TagEntry, tagCount)
	m := make(map[string][]int32, tagCount)
	for i := range tagCount {
		tName, err := r.str()
		if err != nil {
			return TagRegistry{}, nil, err
		}
		idCount, err := r.uvarint()
		if err != nil {
			return TagRegistry{}, nil, err
		}
		ids := make([]int32, idCount)
		for j := range idCount {
			id, err := r.uvarint()
			if err != nil {
				return TagRegistry{}, nil, err
			}
			ids[j] = int32(id)
		}
		tags[i] = TagEntry{Name: tName, IDs: ids}
		m[tName] = ids
	}
	return TagRegistry{Registry: regName, Tags: tags}, m, nil
}

// VanillaTags returns all vanilla network tags across all taggable registries
// in deterministic order suitable for ClientboundUpdateTagsPacket.
func VanillaTags() []TagRegistry {
	ensureLoaded()
	out := make([]TagRegistry, len(tagRegs))
	for i, tr := range tagRegs {
		out[i] = TagRegistry{
			Registry: tr.Registry,
			Tags:     cloneTagEntries(tr.Tags),
		}
	}
	return out
}

// VanillaTagsForRegistry returns all vanilla tags for a registry (e.g. "minecraft:block").
func VanillaTagsForRegistry(registry string) ([]TagEntry, bool) {
	ensureLoaded()
	reg := normalizeID(registry)
	for _, tr := range tagRegs {
		if tr.Registry == reg {
			return cloneTagEntries(tr.Tags), true
		}
	}
	return nil, false
}

// VanillaTagIDs returns the numeric element IDs belonging to a vanilla tag.
// An optional leading '#' and omitted "minecraft:" prefix are accepted.
func VanillaTagIDs(registry, tag string) ([]int32, bool) {
	ensureLoaded()
	m := tagIndex[normalizeID(registry)]
	if m == nil {
		return nil, false
	}
	ids, ok := m[normalizeID(strings.TrimPrefix(tag, "#"))]
	if !ok {
		return nil, false
	}
	return slices.Clone(ids), true
}

// TagContainsID reports whether id belongs to the given vanilla tag.
func TagContainsID(registry, tag string, id int32) bool {
	ensureLoaded()
	m := tagIndex[normalizeID(registry)]
	if m == nil {
		return false
	}
	return slices.Contains(m[normalizeID(strings.TrimPrefix(tag, "#"))], id)
}

func cloneTagEntries(src []TagEntry) []TagEntry {
	out := make([]TagEntry, len(src))
	for i, t := range src {
		out[i] = TagEntry{Name: t.Name, IDs: slices.Clone(t.IDs)}
	}
	return out
}
