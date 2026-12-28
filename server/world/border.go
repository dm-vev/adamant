package world

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"

	"github.com/df-mc/goleveldb/leveldb"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/go-gl/mathgl/mgl64"
)

const MaxBorderCoordinate = 29999984
const MaxBorderSize = float64(float32(5.999997e7))

// BorderSettings is Java's world_border SavedData payload. Border data is
// dimension-owned, separate from shared level.dat settings and native BDS keys.
type BorderSettings struct {
	CenterX        float64 `json:"center_x"`
	CenterZ        float64 `json:"center_z"`
	DamagePerBlock float64 `json:"damage_per_block"`
	SafeZone       float64 `json:"safe_zone"`
	WarningBlocks  int32   `json:"warning_blocks"`
	WarningTime    int32   `json:"warning_time"`
	Size           float64 `json:"size"`
	LerpTime       int64   `json:"lerp_time"`
	LerpTarget     float64 `json:"lerp_target"`
}

// DefaultBorderSettings matches a ServerLevel after applyInitialSettings.
func DefaultBorderSettings() BorderSettings {
	return BorderSettings{DamagePerBlock: .2, SafeZone: 5, WarningBlocks: 5, WarningTime: 300, Size: MaxBorderSize, LerpTarget: MaxBorderSize}
}

type worldBorder struct {
	settings           BorderSettings
	from, previousSize float64
	duration           int64
}

func (b *worldBorder) apply(settings BorderSettings) {
	b.settings = settings
	b.from, b.previousSize, b.duration = settings.Size, settings.Size, settings.LerpTime
	if settings.LerpTime <= 0 || settings.Size == settings.LerpTarget {
		b.settings.LerpTime = 0
		b.settings.LerpTarget = settings.Size
		b.duration = 0
	}
}
func (b *worldBorder) tick() {
	if b.settings.LerpTime <= 0 {
		return
	}
	b.settings.LerpTime--
	b.previousSize = b.settings.Size
	progress := float64(b.duration-b.settings.LerpTime) / float64(b.duration)
	b.settings.Size = b.from + progress*(b.settings.LerpTarget-b.from)
	if b.settings.LerpTime == 0 {
		b.settings.Size = b.settings.LerpTarget
		b.previousSize = b.settings.Size
	}
}
func (b *worldBorder) bounds() (minX, maxX, minZ, maxZ float64) {
	// MovingBorderExtent's zero-partial-tick bounds use previousSize, not its
	// newly advanced size. The completed extent becomes static immediately.
	half := b.previousSize / 2
	clamp := func(v float64) float64 { return max(-MaxBorderCoordinate, min(MaxBorderCoordinate, v)) }
	return clamp(b.settings.CenterX - half), clamp(b.settings.CenterX + half), clamp(b.settings.CenterZ - half), clamp(b.settings.CenterZ + half)
}
func (b *worldBorder) contains(x, z float64) bool {
	minX, maxX, minZ, maxZ := b.bounds()
	return x >= minX && x < maxX && z >= minZ && z < maxZ
}
func (b *worldBorder) containsBox(box cube.BBox) bool {
	min, max := box.Min(), box.Max()
	const epsilon = float64(float32(1e-5))
	return b.contains(min[0], min[2]) && b.contains(max[0]-epsilon, max[2]-epsilon)
}

// Border returns a detached persisted snapshot, including remaining transition
// ticks. Runtime border queries avoid copying this snapshot.
func (w *World) Border() BorderSettings {
	if w == nil {
		return DefaultBorderSettings()
	}
	w.set.Lock()
	defer w.set.Unlock()
	return w.border.settings
}

func isFiniteFloat64(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

// SetBorder applies saved settings and starts any remaining size transition.
func (w *World) SetBorder(settings BorderSettings) {
	if w == nil {
		return
	}
	for _, v := range [...]float64{settings.CenterX, settings.CenterZ, settings.Size, settings.LerpTarget, settings.DamagePerBlock, settings.SafeZone} {
		if !isFiniteFloat64(v) {
			return
		}
	}
	w.set.Lock()
	defer w.set.Unlock()
	w.border.apply(settings)
}

func (w *World) SetBorderCenter(x, z float64) {
	if w == nil {
		return
	}
	if math.IsNaN(x) || math.IsInf(x, 0) || math.IsNaN(z) || math.IsInf(z, 0) {
		return
	}
	x = max(-MaxBorderCoordinate, min(MaxBorderCoordinate, x))
	z = max(-MaxBorderCoordinate, min(MaxBorderCoordinate, z))
	w.set.Lock()
	defer w.set.Unlock()
	w.border.settings.CenterX, w.border.settings.CenterZ = x, z
}

// SetBorderDamage changes the damage applied per block outside the safe zone.
func (w *World) SetBorderDamage(damage float64) {
	if w == nil || !isFiniteFloat64(damage) {
		return
	}
	w.set.Lock()
	w.border.settings.DamagePerBlock = damage
	w.set.Unlock()
}

// SetBorderSafeZone changes the distance outside the border at which damage starts.
func (w *World) SetBorderSafeZone(distance float64) {
	if w == nil || !isFiniteFloat64(distance) {
		return
	}
	w.set.Lock()
	w.border.settings.SafeZone = distance
	w.set.Unlock()
}

// SetBorderWarningBlocks changes the warning distance in blocks.
func (w *World) SetBorderWarningBlocks(distance int32) {
	if w == nil {
		return
	}
	w.set.Lock()
	w.border.settings.WarningBlocks = distance
	w.set.Unlock()
}

// SetBorderWarningTime changes the warning lead time in seconds.
func (w *World) SetBorderWarningTime(seconds int32) {
	if w == nil {
		return
	}
	w.set.Lock()
	w.border.settings.WarningTime = seconds
	w.set.Unlock()
}

// SetBorderSize adds to the target size over ticks, retaining the current state as the transition origin.
func (w *World) AddBorderSize(amount float64, ticks int64) {
	if w == nil || !isFiniteFloat64(amount) {
		return
	}
	w.set.Lock()
	defer w.set.Unlock()
	b := &w.border
	target := b.settings.Size + amount
	if !isFiniteFloat64(target) {
		return
	}
	b.from, b.previousSize, b.duration = b.settings.Size, b.settings.Size, ticks
	b.settings.LerpTarget, b.settings.LerpTime = target, ticks
	if ticks <= 0 || b.settings.Size == target {
		b.settings.Size, b.previousSize, b.settings.LerpTime, b.duration = target, target, 0, 0
	}
}

// SetBorderSize transitions from the current size over ticks. Zero ticks sets
// a static extent. Border progress uses game ticks, not wall-clock time.
func (w *World) SetBorderSize(size float64, ticks int64) {
	if w == nil || !isFiniteFloat64(size) {
		return
	}
	w.set.Lock()
	defer w.set.Unlock()
	b := &w.border
	b.from, b.previousSize, b.duration = b.settings.Size, b.settings.Size, ticks
	b.settings.LerpTarget, b.settings.LerpTime = size, ticks
	if ticks <= 0 || b.settings.Size == size {
		b.settings.Size = size
		b.previousSize = size
		b.settings.LerpTime = 0
		b.duration = 0
	}
}

// WithinBorder implements Source's half-open BlockPos check, without clamping
// a rejected position into the world. Build-height bounds are independent.
func (w *World) WithinBorder(pos cube.Pos) bool {
	if w == nil {
		return false
	}
	w.set.Lock()
	defer w.set.Unlock()
	return w.border.contains(float64(pos[0]), float64(pos[2]))
}

// WithinBorderBounds checks both horizontal corners with Source's float epsilon.
func (w *World) WithinBorderBounds(box cube.BBox) bool {
	if w == nil {
		return false
	}
	w.set.Lock()
	defer w.set.Unlock()
	return w.border.containsBox(box)
}

// ClampToBorder keeps Y unchanged and excludes the border's maximum edge.
func (w *World) ClampToBorder(pos mgl64.Vec3) mgl64.Vec3 {
	if w == nil {
		return pos
	}
	w.set.Lock()
	defer w.set.Unlock()
	minX, maxX, minZ, maxZ := w.border.bounds()
	const epsilon = float64(float32(1e-5))
	return mgl64.Vec3{max(minX, min(maxX-epsilon, pos[0])), pos[1], max(minZ, min(maxZ-epsilon, pos[2]))}
}

func (w *World) borderNamespace() string { return "world-border:" + dimensionStorageKey(w.Dimension()) }
func (w *World) loadBorder() error {
	w.border.apply(DefaultBorderSettings())
	store, ok := w.conf.Provider.(worldDataProvider)
	if !ok {
		return nil
	}
	data, err := store.LoadWorldData(w.borderNamespace())
	if errors.Is(err, leveldb.ErrNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("load world border: %w", err)
	}
	var settings BorderSettings
	if err = json.Unmarshal(data, &settings); err != nil {
		return fmt.Errorf("decode world border: %w", err)
	}
	for _, v := range [...]float64{settings.CenterX, settings.CenterZ, settings.Size, settings.LerpTarget, settings.DamagePerBlock, settings.SafeZone} {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return fmt.Errorf("world border contains non-finite value")
		}
	}
	if math.Abs(settings.CenterX) > MaxBorderCoordinate || math.Abs(settings.CenterZ) > MaxBorderCoordinate {
		return fmt.Errorf("world border center outside Source codec bounds")
	}
	w.border.apply(settings)
	return nil
}

// encodeBorder encodes the world border for a save.
func (w *World) encodeBorder() ([]byte, error) {
	return json.Marshal(w.Border())
}
