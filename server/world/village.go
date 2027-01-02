package world

import (
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"math"
	"sort"
	"strings"

	"github.com/df-mc/goleveldb/leveldb"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/google/uuid"
)

// POIKind identifies a village point-of-interest category.
type POIKind uint8

const (
	Workstation POIKind = iota + 1
	Home
	Meeting
	Other
)

// POI is a registered point of interest. Type is its namespaced block name.
type POI struct {
	Kind     POIKind
	Type     string
	Owner    uuid.UUID
	HasOwner bool
	Capacity int
	Owners   []uuid.UUID
}

// Vacant reports whether the POI has an available occupancy ticket.
func (p POI) Vacant() bool {
	capacity := p.Capacity
	if capacity < 0 {
		capacity = 0
	}
	return len(p.Owners) < capacity
}

type villagePOI struct {
	Pos cube.Pos `json:"pos"`
	POI POI      `json:"poi"`
}

// poiType returns Java POI classification for supported block states.
func poiType(b Block) (POI, bool) {
	name, state := b.EncodeBlock()
	name = strings.TrimPrefix(name, "minecraft:")
	switch name {
	case "lit_blast_furnace":
		name = "blast_furnace"
	case "lit_smoker":
		name = "smoker"
	case "stonecutter_block":
		name = "stonecutter"
	case "portal":
		name = "nether_portal"
	}
	p := POI{Type: "minecraft:" + name, Capacity: 1}
	switch {
	case name == "bell":
		p.Kind, p.Capacity = Meeting, 32
	case name == "bed" && nativeBoolValue(state["head_piece_bit"]):
		p.Kind = Home
	case name == "blast_furnace", name == "brewing_stand", name == "cartography_table", name == "cauldron", name == "lava_cauldron", name == "water_cauldron", name == "powder_snow_cauldron", name == "barrel", name == "composter", name == "fletching_table", name == "grindstone", name == "lectern", name == "loom", name == "smithing_table", name == "smoker", name == "stonecutter":
		p.Kind = Workstation
	case name == "beehive", name == "bee_nest", name == "nether_portal", name == "lodestone", name == "test_instance_block", name == "lightning_rod", strings.HasSuffix(name, "_lightning_rod"):
		p.Kind, p.Capacity = Other, 0
	default:
		return POI{}, false
	}
	return p, true
}

// At returns the registered POI at pos, if any.
func (h POITransaction) At(pos cube.Pos) (POI, bool) {
	tx := h.tx
	tx.lockShared()
	defer tx.unlockShared()
	return tx.World().getPOI(pos)
}

// InSquare yields the registered POIs of the namespaced type within
// radius blocks of centre on both horizontal axes, at any height. Like Java's
// PoiManager.getInSquare it reads the POI index only, which covers every chunk
// indexed since it was loaded: no chunk is loaded or generated.
func (h POITransaction) InSquare(centre cube.Pos, radius int, typ string) iter.Seq2[cube.Pos, POI] {
	tx := h.tx
	return tx.lockedPOIs(func(yield func(cube.Pos, POI) bool) {
		if radius < 0 {
			return
		}
		minCX, maxCX := chunkRange(centre[0], radius)
		minCZ, maxCZ := chunkRange(centre[2], radius)
		tx.World().forPOIsInChunks(minCX, minCZ, maxCX, maxCZ, true, func(pos cube.Pos, poi POI) bool {
			if poi.Type != typ || absInt(pos[0]-centre[0]) > radius || absInt(pos[2]-centre[2]) > radius {
				return true
			}
			return yield(pos, poi)
		})
	})
}

// InRange yields the registered POIs of any type within radius blocks
// of centre, as Java's PoiManager.getInRange.
func (h POITransaction) InRange(centre cube.Pos, radius int) iter.Seq2[cube.Pos, POI] {
	tx := h.tx
	return tx.lockedPOIs(func(yield func(cube.Pos, POI) bool) {
		if radius < 0 {
			return
		}
		minCX, maxCX := chunkRange(centre[0], radius)
		minCZ, maxCZ := chunkRange(centre[2], radius)
		tx.World().forPOIsInChunks(minCX, minCZ, maxCX, maxCZ, true, func(pos cube.Pos, poi POI) bool {
			if !withinSphericalRadius(pos, centre, radius) {
				return true
			}
			return yield(pos, poi)
		})
	})
}

// withinSphericalRadius reports whether pos is within Euclidean radius of
// centre without overflowing int64 for large radii.
func withinSphericalRadius(pos, centre cube.Pos, radius int) bool {
	if radius < 0 {
		return false
	}
	r := int64(radius)
	adx := absDiffInt64(int64(pos[0]), int64(centre[0]))
	ady := absDiffInt64(int64(pos[1]), int64(centre[1]))
	adz := absDiffInt64(int64(pos[2]), int64(centre[2]))
	if adx > r || ady > r || adz > r {
		return false
	}
	if r > math.MaxInt32 {
		return true
	}
	rem := r * r
	x2 := adx * adx
	if x2 > rem {
		return false
	}
	rem -= x2
	y2 := ady * ady
	if y2 > rem {
		return false
	}
	rem -= y2
	return adz*adz <= rem
}

func absDiffInt64(a, b int64) int64 {
	if a >= b {
		return a - b
	}
	return b - a
}

// lockedPOIs returns seq as is for a transaction of the world owner. In a
// region phase, it returns a sequence listing what seq yields under the
// shared lock first, so that the caller handles each POI without holding
// it.
func (tx *Tx) lockedPOIs(seq iter.Seq2[cube.Pos, POI]) iter.Seq2[cube.Pos, POI] {
	if tx.region == nil {
		return seq
	}
	return func(yield func(cube.Pos, POI) bool) {
		type entry struct {
			pos cube.Pos
			poi POI
		}
		var entries []entry
		func() {
			tx.lockShared()
			defer tx.unlockShared()
			for pos, poi := range seq {
				entries = append(entries, entry{pos, poi})
			}
		}()
		for _, e := range entries {
			if !yield(e.pos, e.poi) {
				return
			}
		}
	}
}

// Nearest finds the closest matching registered POI within a spherical radius.
// Ties are resolved lexicographically by block position.
func (h POITransaction) Nearest(pos cube.Pos, kind POIKind, radius int, predicate func(POI) bool) (cube.Pos, POI, bool) {
	tx := h.tx
	tx.lockShared()
	defer tx.unlockShared()
	if radius < 0 {
		return cube.Pos{}, POI{}, false
	}
	bestDistance := int64(math.MaxInt64)
	var best cube.Pos
	var value POI
	found := false
	minCX, maxCX := chunkRange(pos[0], radius)
	minCZ, maxCZ := chunkRange(pos[2], radius)
	tx.World().forPOIsInChunks(minCX, minCZ, maxCX, maxCZ, true, func(candidate cube.Pos, poi POI) bool {
		if poi.Kind != kind || predicate != nil && !predicate(poi) {
			return true
		}
		if !withinSphericalRadius(candidate, pos, radius) {
			return true
		}
		dx, dy, dz := int64(candidate[0]-pos[0]), int64(candidate[1]-pos[1]), int64(candidate[2]-pos[2])
		distance := dx*dx + dy*dy + dz*dz
		if !found || distance < bestDistance || distance == bestDistance && posLess(candidate, best) {
			best, value, bestDistance, found = candidate, poi, distance, true
		}
		return true
	})
	return best, value, found
}

func posLess(a, b cube.Pos) bool {
	if a[0] != b[0] {
		return a[0] < b[0]
	}
	if a[1] != b[1] {
		return a[1] < b[1]
	}
	return a[2] < b[2]
}

// Claim atomically acquires one available POI ticket for owner.
func (h POITransaction) Claim(pos cube.Pos, owner uuid.UUID) bool {
	tx := h.tx
	tx.lockShared()
	defer tx.unlockShared()
	w := tx.World()
	p, ok := w.getPOI(pos)
	if !ok {
		return false
	}
	for _, existing := range p.Owners {
		if existing == owner {
			return true
		}
	}
	if !p.Vacant() {
		return false
	}
	owners := make([]uuid.UUID, len(p.Owners)+1)
	copy(owners, p.Owners)
	owners[len(p.Owners)] = owner
	p.Owners = owners
	normalizePOIOwners(&p)
	w.updateExistingPOI(pos, p)
	return true
}

// Release releases one POI ticket owned by owner.
func (h POITransaction) Release(pos cube.Pos, owner uuid.UUID) bool {
	tx := h.tx
	tx.lockShared()
	defer tx.unlockShared()
	w := tx.World()
	p, ok := w.getPOI(pos)
	if !ok {
		return false
	}
	index := -1
	for i, existing := range p.Owners {
		if existing == owner {
			index = i
			break
		}
	}
	if index < 0 {
		return false
	}
	owners := make([]uuid.UUID, 0, len(p.Owners)-1)
	owners = append(owners, p.Owners[:index]...)
	owners = append(owners, p.Owners[index+1:]...)
	p.Owners = owners
	normalizePOIOwners(&p)
	w.updateExistingPOI(pos, p)
	return true
}

// IsVillage reports whether the position is within six sections of a source village section.
func (h POITransaction) IsVillage(pos cube.Pos) bool {
	return h.VillageDistance(pos) <= 6
}

// VillageDistance reports the propagated village distance at the position's section.
// Sources are sections containing occupied POIs tagged as village.
func (h POITransaction) VillageDistance(pos cube.Pos) int {
	tx := h.tx
	tx.lockShared()
	defer tx.unlockShared()
	best := 7
	sx, sy, sz := pos[0]>>4, pos[1]>>4, pos[2]>>4
	tx.World().forPOIsInChunks(
		clampChunkCoord(int64(sx)-6), clampChunkCoord(int64(sz)-6),
		clampChunkCoord(int64(sx)+6), clampChunkCoord(int64(sz)+6),
		true, func(poiPos cube.Pos, poi POI) bool {
			if !isVillagePOI(poi) {
				return true
			}
			dx := absInt((poiPos[0] >> 4) - sx)
			dy := absInt((poiPos[1] >> 4) - sy)
			dz := absInt((poiPos[2] >> 4) - sz)
			distance := max(dx, dy, dz)
			if distance == 0 {
				best = 0
				return false
			}
			if distance < best {
				best = distance
			}
			return true
		})
	return best
}

func isVillagePOI(p POI) bool {
	return p.HasOwner && (p.Kind == Home || p.Kind == Meeting || p.Kind == Workstation)
}

// VillageSections returns section origins containing occupied village POIs
// within the requested section radius, ordered by block position.
func (h POITransaction) VillageSections(pos cube.Pos, radius int) []cube.Pos {
	tx := h.tx
	tx.lockShared()
	defer tx.unlockShared()
	if radius < 0 {
		return nil
	}
	sections := make(map[cube.Pos]struct{})
	centerX, centerY, centerZ := pos[0]>>4, pos[1]>>4, pos[2]>>4
	minCX, maxCX := sectionRange(centerX, radius)
	minCZ, maxCZ := sectionRange(centerZ, radius)
	tx.World().forPOIsInChunks(minCX, minCZ, maxCX, maxCZ, true, func(poiPos cube.Pos, poi POI) bool {
		if !isVillagePOI(poi) {
			return true
		}
		section := cube.Pos{(poiPos[0] >> 4) << 4, (poiPos[1] >> 4) << 4, (poiPos[2] >> 4) << 4}
		if absInt((section[0]>>4)-centerX) <= radius && absInt((section[1]>>4)-centerY) <= radius && absInt((section[2]>>4)-centerZ) <= radius {
			sections[section] = struct{}{}
		}
		return true
	})
	out := make([]cube.Pos, 0, len(sections))
	for section := range sections {
		out = append(out, section)
	}
	sort.Slice(out, func(i, j int) bool { return posLess(out[i], out[j]) })
	return out
}

func sectionRange(center, radius int) (int32, int32) {
	c, r := int64(center), int64(radius)
	minS, maxS := c-r, c+r
	if r > 0 {
		if minS > c {
			minS = math.MinInt64
		}
		if maxS < c {
			maxS = math.MaxInt64
		}
	}
	return clampChunkCoord(minS), clampChunkCoord(maxS)
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// poiClass is the POI a block state is, if any.
type poiClass struct {
	poi POI
	ok  bool
}

// poiTypeOf returns the POI the block state with runtime ID rid is, using a
// table of every state built on first use.
func (w *World) poiTypeOf(rid uint32) (POI, bool) {
	w.poiClassesOnce.Do(func() {
		blocks := w.conf.Blocks.Blocks()
		w.poiClasses = make([]poiClass, len(blocks))
		for i, b := range blocks {
			w.poiClasses[i].poi, w.poiClasses[i].ok = poiType(b)
		}
	})
	if int(rid) >= len(w.poiClasses) {
		return POI{}, false
	}
	class := w.poiClasses[rid]
	return class.poi, class.ok
}

func (w *World) getPOI(pos cube.Pos) (POI, bool) {
	cp := chunkPosFromBlockPos(pos)
	if m := w.pois[cp]; m != nil {
		if p, ok := m[pos]; ok {
			return p, true
		}
	}
	if m := w.savedPOIs[cp]; m != nil {
		p, ok := m[pos]
		return p, ok
	}
	return POI{}, false
}

func (w *World) setPOI(pos cube.Pos, poi POI) {
	cp := chunkPosFromBlockPos(pos)
	if w.pois == nil {
		w.pois = make(map[ChunkPos]map[cube.Pos]POI)
	}
	m := w.pois[cp]
	if m == nil {
		m = make(map[cube.Pos]POI)
		w.pois[cp] = m
	}
	m[pos] = poi
	if saved := w.savedPOIs[cp]; saved != nil {
		delete(saved, pos)
		if len(saved) == 0 {
			delete(w.savedPOIs, cp)
		}
	}
}

func (w *World) updateExistingPOI(pos cube.Pos, poi POI) {
	cp := chunkPosFromBlockPos(pos)
	if m := w.pois[cp]; m != nil {
		if _, ok := m[pos]; ok {
			m[pos] = poi
			return
		}
	}
	if m := w.savedPOIs[cp]; m != nil {
		if _, ok := m[pos]; ok {
			m[pos] = poi
		}
	}
}

func (w *World) deletePOI(pos cube.Pos) {
	cp := chunkPosFromBlockPos(pos)
	if m := w.pois[cp]; m != nil {
		delete(m, pos)
		if len(m) == 0 {
			delete(w.pois, cp)
		}
	}
	if m := w.savedPOIs[cp]; m != nil {
		delete(m, pos)
		if len(m) == 0 {
			delete(w.savedPOIs, cp)
		}
	}
}

func (w *World) evictPOIChunk(pos ChunkPos) {
	m := w.pois[pos]
	if len(m) == 0 {
		delete(w.pois, pos)
		return
	}
	if w.savedPOIs == nil {
		w.savedPOIs = make(map[ChunkPos]map[cube.Pos]POI)
	}
	if existing := w.savedPOIs[pos]; existing != nil {
		for p, poi := range m {
			existing[p] = poi
		}
	} else {
		w.savedPOIs[pos] = m
	}
	delete(w.pois, pos)
}

func (w *World) forPOIsInChunks(minCX, minCZ, maxCX, maxCZ int32, includeSaved bool, fn func(cube.Pos, POI) bool) {
	if minCX > maxCX || minCZ > maxCZ {
		return
	}
	mapCount := int64(len(w.pois))
	if includeSaved {
		mapCount += int64(len(w.savedPOIs))
	}
	if mapCount == 0 {
		return
	}
	dx := int64(maxCX) - int64(minCX) + 1
	dz := int64(maxCZ) - int64(minCZ) + 1
	if dx > mapCount/dz || dx*dz > mapCount {
		for cp, m := range w.pois {
			if cp[0] < minCX || cp[0] > maxCX || cp[1] < minCZ || cp[1] > maxCZ {
				continue
			}
			for pos, poi := range m {
				if !fn(pos, poi) {
					return
				}
			}
		}
		if includeSaved {
			for cp, m := range w.savedPOIs {
				if cp[0] < minCX || cp[0] > maxCX || cp[1] < minCZ || cp[1] > maxCZ {
					continue
				}
				for pos, poi := range m {
					if !fn(pos, poi) {
						return
					}
				}
			}
		}
		return
	}
	for cx := int64(minCX); cx <= int64(maxCX); cx++ {
		for cz := int64(minCZ); cz <= int64(maxCZ); cz++ {
			cp := ChunkPos{int32(cx), int32(cz)}
			for pos, poi := range w.pois[cp] {
				if !fn(pos, poi) {
					return
				}
			}
			if includeSaved {
				for pos, poi := range w.savedPOIs[cp] {
					if !fn(pos, poi) {
						return
					}
				}
			}
		}
	}
}

func (w *World) updatePOI(pos cube.Pos, b Block) {
	next, ok := w.poiTypeOf(w.conf.Blocks.BlockRuntimeID(b))
	if !ok {
		w.deletePOI(pos)
		return
	}
	if current, exists := w.getPOI(pos); exists && current.Kind == next.Kind && current.Type == next.Type {
		next.Owners = append([]uuid.UUID(nil), current.Owners...)
	}
	normalizePOIOwners(&next)
	w.setPOI(pos, next)
}
func normalizePOIOwners(p *POI) {
	p.Owner = uuid.Nil
	p.HasOwner = len(p.Owners) != 0
	if p.HasOwner {
		p.Owner = p.Owners[0]
	}
}

// indexPOIChunk indexes the POIs of a column that became ready, keeping the
// owners of POIs that remain.
func (w *World) indexPOIChunk(pos ChunkPos, col *Column) {
	col.poisIndexed = true
	previous := w.pois[pos]
	delete(w.pois, pos)
	if saved := w.savedPOIs[pos]; len(saved) > 0 {
		if previous == nil {
			previous = saved
		} else {
			for p, poi := range saved {
				if _, ok := previous[p]; !ok {
					previous[p] = poi
				}
			}
		}
		delete(w.savedPOIs, pos)
	}
	var chunkPOIs map[cube.Pos]POI
	for subIndex, sub := range col.Chunk.Sub() {
		baseY := int(col.Chunk.SubY(int16(subIndex)))
		minY, maxY := baseY, baseY+15
		if minY < w.ra.Min() {
			minY = w.ra.Min()
		}
		if maxY > w.ra.Max() {
			maxY = w.ra.Max()
		}
		if minY > maxY {
			continue
		}
		hasPOI := false
		for _, storage := range sub.Layers() {
			for paletteIndex := range storage.Palette().Len() {
				if _, ok := w.poiTypeOf(storage.Palette().Value(uint16(paletteIndex))); ok {
					hasPOI = true
					break
				}
			}
			if hasPOI {
				break
			}
		}
		if !hasPOI {
			continue
		}
		for z := range 16 {
			for x := range 16 {
				for y := minY; y <= maxY; y++ {
					poi, ok := w.poiTypeOf(col.Chunk.Block(uint8(x), int16(y), uint8(z), 0))
					if !ok {
						continue
					}
					blockPos := cube.Pos{int(pos[0])*16 + x, y, int(pos[1])*16 + z}
					if old, exists := previous[blockPos]; exists && old.Kind == poi.Kind && old.Type == poi.Type {
						poi.Owners = append([]uuid.UUID(nil), old.Owners...)
					}
					normalizePOIOwners(&poi)
					if chunkPOIs == nil {
						chunkPOIs = make(map[cube.Pos]POI)
					}
					chunkPOIs[blockPos] = poi
				}
			}
		}
	}
	if len(chunkPOIs) > 0 {
		if w.pois == nil {
			w.pois = make(map[ChunkPos]map[cube.Pos]POI)
		}
		w.pois[pos] = chunkPOIs
	}
}

func (w *World) villageDataNamespace() string {
	return fmt.Sprintf("village-poi:%s", dimensionStorageKey(w.Dimension()))
}

func (w *World) loadVillagePOIs() {
	provider, ok := w.conf.Provider.(worldDataProvider)
	if !ok {
		return
	}
	data, err := provider.LoadWorldData(w.villageDataNamespace())
	if errors.Is(err, leveldb.ErrNotFound) {
		return
	}
	if err != nil {
		w.log.Error("load village POI data: " + err.Error())
		return
	}
	var records []villagePOI
	if err := json.Unmarshal(data, &records); err != nil {
		w.log.Error("decode village POI data: " + err.Error())
		return
	}
	for _, record := range records {
		poi := record.POI
		normalizePOIOwners(&poi)
		cp := chunkPosFromBlockPos(record.Pos)
		if w.savedPOIs == nil {
			w.savedPOIs = make(map[ChunkPos]map[cube.Pos]POI)
		}
		m := w.savedPOIs[cp]
		if m == nil {
			m = make(map[cube.Pos]POI)
			w.savedPOIs[cp] = m
		}
		m[record.Pos] = poi
	}
}

// encodeVillagePOIs encodes the village points of interest of the world for
// a save.
func (w *World) encodeVillagePOIs() ([]byte, error) {
	total := 0
	for _, m := range w.pois {
		total += len(m)
	}
	for _, m := range w.savedPOIs {
		total += len(m)
	}
	records := make([]villagePOI, 0, total)
	for _, m := range w.pois {
		for pos, poi := range m {
			records = append(records, villagePOI{Pos: pos, POI: poi})
		}
	}
	for _, m := range w.savedPOIs {
		for pos, poi := range m {
			records = append(records, villagePOI{Pos: pos, POI: poi})
		}
	}
	sort.Slice(records, func(i, j int) bool { return posLess(records[i].Pos, records[j].Pos) })
	return json.Marshal(records)
}
