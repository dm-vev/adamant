package nether

import (
	"fmt"
	"sort"
	"sync"
	"sync/atomic"

	"github.com/dm-vev/adamant/net/nbt"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/generator/advanced/internal/structure"
)

const (
	fortressStateFormatVersion int32 = 1
	fortressStateDataVersion   int32 = 5023
)

type fortressStartKey struct {
	x, z int32
}

type savedFortressPieceState struct {
	Index   int32 `nbt:"index"`
	Chest   byte  `nbt:"chest"`
	Spawner byte  `nbt:"spawner"`
}

type savedFortressStartState struct {
	X      int32                     `nbt:"x"`
	Z      int32                     `nbt:"z"`
	Pieces []savedFortressPieceState `nbt:"pieces"`
}

type savedFortressState struct {
	FormatVersion int32                     `nbt:"format_version"`
	DataVersion   int32                     `nbt:"java_data_version"`
	Seed          int64                     `nbt:"seed"`
	Starts        []savedFortressStartState `nbt:"starts"`
}

type fortressStartState struct {
	mu      sync.Mutex
	pieces  []structure.StructurePieceState
	pending []savedFortressPieceState
}

type fortressStateStore struct {
	hasStates atomic.Bool
	hasLoaded atomic.Bool
	mu        sync.RWMutex
	starts    map[fortressStartKey]*fortressStartState
	// badStarts holds any loaded keys that do not match the spacing=27 region
	// placement grid so normal verifyLoadedWindow stays O(1).
	badStarts []fortressStartKey
}

func (s *fortressStateStore) lookup(key fortressStartKey) *fortressStartState {
	if !s.hasStates.Load() {
		return nil
	}
	s.mu.RLock()
	state := s.starts[key]
	s.mu.RUnlock()
	return state
}

func (s *fortressStateStore) forStart(key fortressStartKey, pieces []bridgePiece) *fortressStartState {
	s.mu.Lock()
	defer s.mu.Unlock()
	if state := s.starts[key]; state != nil {
		return state
	}
	if s.starts == nil {
		s.starts = make(map[fortressStartKey]*fortressStartState)
	}
	state := &fortressStartState{pieces: make([]structure.StructurePieceState, len(pieces))}
	s.starts[key] = state
	s.hasStates.Store(true)
	return state
}

func (s *fortressStateStore) verifyLoadedWindow(minX, maxX, minZ, maxZ int32, g *Nether) {
	if !s.hasLoaded.Load() {
		return
	}
	const (
		salt       = int32(30084232)
		spacing    = int32(27)
		separation = int32(4)
	)
	regMinX, regMaxX := floorDiv(minX, spacing), floorDiv(maxX, spacing)
	regMinZ, regMaxZ := floorDiv(minZ, spacing), floorDiv(maxZ, spacing)
	var keysBuf [4]fortressStartKey
	keys := keysBuf[:0]
	s.mu.RLock()
	for rz := regMinZ; rz <= regMaxZ; rz++ {
		for rx := regMinX; rx <= regMaxX; rx++ {
			cand, err := structure.PotentialChunk(g.seed, rx*spacing, rz*spacing, salt, spacing, separation, structure.Linear)
			if err != nil {
				continue
			}
			if cand[0] < minX || cand[0] > maxX || cand[1] < minZ || cand[1] > maxZ {
				continue
			}
			key := fortressStartKey{x: cand[0], z: cand[1]}
			if s.starts[key] != nil {
				keys = append(keys, key)
			}
		}
	}
	for _, key := range s.badStarts {
		if key.x >= minX && key.x <= maxX && key.z >= minZ && key.z <= maxZ {
			keys = append(keys, key)
		}
	}
	s.mu.RUnlock()
	for _, key := range keys {
		start, err := g.complexStart(key.x, key.z)
		if err != nil {
			panic(err)
		}
		if start != nil && start.fortress != nil {
			continue
		}
		if state := s.lookup(key); state != nil && state.hasFlags() {
			panic("nether: persisted fortress state has no matching source fortress start")
		}
	}
}

func (s *fortressStartState) hasFlags() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.pending) != 0 {
		return true
	}
	for _, flags := range s.pieces {
		if flags.ChestPlaced || flags.SpawnerPlaced {
			return true
		}
	}
	return false
}

func fortressPieceHasChestFlag(piece bridgePiece) bool {
	switch p := piece.(type) {
	case *netherBridgeCorridor:
		return p.chest
	case *netherBridgeCorridor2:
		return p.chest
	default:
		return false
	}
}

func fortressPieceHasSpawnerFlag(piece bridgePiece) bool {
	_, ok := piece.(*netherBridgeThrone)
	return ok
}

func validateSavedFortressPiece(key fortressStartKey, saved savedFortressPieceState, pieces []bridgePiece) error {
	if saved.Index < 0 || int64(saved.Index) >= int64(len(pieces)) {
		return fmt.Errorf("fortress state piece %d at %d,%d is outside source graph", saved.Index, key.x, key.z)
	}
	if saved.Chest > 1 || saved.Spawner > 1 || saved.Chest != 0 && saved.Spawner != 0 || saved.Chest == 0 && saved.Spawner == 0 {
		return fmt.Errorf("invalid fortress piece state at %d,%d: %+v", key.x, key.z, saved)
	}
	piece := pieces[saved.Index]
	if saved.Chest != 0 && !fortressPieceHasChestFlag(piece) {
		return fmt.Errorf("fortress chest state piece %d at %d,%d does not have a source chest flag", saved.Index, key.x, key.z)
	}
	if saved.Spawner != 0 && !fortressPieceHasSpawnerFlag(piece) {
		return fmt.Errorf("fortress spawner state piece %d at %d,%d is not a throne", saved.Index, key.x, key.z)
	}
	return nil
}

// prepare applies decoded flags only after the exact source graph is available.
// The caller holds the start lock; no input index is used for allocation.
func (s *fortressStartState) prepare(key fortressStartKey, pieces []bridgePiece) error {
	if s.pieces == nil {
		s.pieces = make([]structure.StructurePieceState, len(pieces))
	} else if len(s.pieces) != len(pieces) {
		return fmt.Errorf("fortress state piece count at %d,%d differs from source graph", key.x, key.z)
	}
	for _, saved := range s.pending {
		if err := validateSavedFortressPiece(key, saved, pieces); err != nil {
			return err
		}
	}
	for _, saved := range s.pending {
		s.pieces[saved.Index] = structure.StructurePieceState{ChestPlaced: saved.Chest != 0, SpawnerPlaced: saved.Spawner != 0}
	}
	s.pending = nil
	return nil
}

// LoadGenerationState restores fortress postProcess flags before generation.
// Invalid input leaves the previously loaded state untouched.
func (g *Nether) LoadGenerationState(data []byte) error {
	var states map[fortressStartKey]*fortressStartState
	if len(data) != 0 {
		var saved savedFortressState
		if err := nbt.UnmarshalEncoding(data, &saved, nbt.LittleEndian); err != nil {
			return fmt.Errorf("decode fortress state: %w", err)
		}
		if saved.FormatVersion != fortressStateFormatVersion || saved.DataVersion != fortressStateDataVersion {
			return fmt.Errorf("unsupported fortress state version %d/%d", saved.FormatVersion, saved.DataVersion)
		}
		if saved.Seed != g.seed {
			return fmt.Errorf("fortress state seed %d differs from world seed %d", saved.Seed, g.seed)
		}
		states = make(map[fortressStartKey]*fortressStartState, len(saved.Starts))
		for _, start := range saved.Starts {
			key := fortressStartKey{x: start.X, z: start.Z}
			if _, exists := states[key]; exists {
				return fmt.Errorf("duplicate fortress state at %d,%d", key.x, key.z)
			}
			if len(start.Pieces) == 0 {
				return fmt.Errorf("empty fortress state at %d,%d", key.x, key.z)
			}
			seen := make(map[int32]struct{}, len(start.Pieces))
			for _, piece := range start.Pieces {
				if piece.Index < 0 || piece.Chest > 1 || piece.Spawner > 1 || piece.Chest != 0 && piece.Spawner != 0 || piece.Chest == 0 && piece.Spawner == 0 {
					return fmt.Errorf("invalid fortress piece state at %d,%d: %+v", key.x, key.z, piece)
				}
				if _, exists := seen[piece.Index]; exists {
					return fmt.Errorf("duplicate fortress piece state %d at %d,%d", piece.Index, key.x, key.z)
				}
				seen[piece.Index] = struct{}{}
			}
			states[key] = &fortressStartState{pending: append([]savedFortressPieceState(nil), start.Pieces...)}
		}
	}
	var badStarts []fortressStartKey
	for key := range states {
		cand, err := structure.PotentialChunk(g.seed, key.x, key.z, 30084232, 27, 4, structure.Linear)
		if err != nil || cand != [2]int32{key.x, key.z} {
			badStarts = append(badStarts, key)
		}
	}
	g.fortressStates.mu.Lock()
	g.fortressStates.starts = states
	g.fortressStates.badStarts = badStarts
	g.fortressStates.hasStates.Store(len(states) != 0)
	g.fortressStates.hasLoaded.Store(len(states) != 0)
	g.fortressStates.mu.Unlock()
	return nil
}

// SaveGenerationState snapshots one-time fortress placement flags safely while
// generation workers may be rendering unrelated starts.
func (g *Nether) SaveGenerationState() ([]byte, error) {
	saved := savedFortressState{FormatVersion: fortressStateFormatVersion, DataVersion: fortressStateDataVersion, Seed: g.seed}
	store := &g.fortressStates
	store.mu.RLock()
	for key, state := range store.starts {
		start := savedFortressStartState{X: key.x, Z: key.z}
		state.mu.Lock()
		start.Pieces = append(start.Pieces, state.pending...)
		for index, flags := range state.pieces {
			if !flags.ChestPlaced && !flags.SpawnerPlaced {
				continue
			}
			piece := savedFortressPieceState{Index: int32(index)}
			if flags.ChestPlaced {
				piece.Chest = 1
			}
			if flags.SpawnerPlaced {
				piece.Spawner = 1
			}
			start.Pieces = append(start.Pieces, piece)
		}
		state.mu.Unlock()
		if len(start.Pieces) != 0 {
			sort.Slice(start.Pieces, func(i, j int) bool { return start.Pieces[i].Index < start.Pieces[j].Index })
			saved.Starts = append(saved.Starts, start)
		}
	}
	store.mu.RUnlock()
	sort.Slice(saved.Starts, func(i, j int) bool {
		a, b := saved.Starts[i], saved.Starts[j]
		if a.X != b.X {
			return a.X < b.X
		}
		return a.Z < b.Z
	})
	return nbt.MarshalEncoding(saved, nbt.LittleEndian)
}

var _ world.PersistentGenerator = (*Nether)(nil)
