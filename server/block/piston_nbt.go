package block

import (
	"math"
	"reflect"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/nbtconv"
	"github.com/dm-vev/adamant/server/world"
)

func encodeNestedBlockEntity(pos cube.Pos, b world.Block) map[string]any {
	nbter, ok := b.(world.NBTer)
	if !ok {
		return nil
	}
	// The carried snapshot must outlive the source actor and its inventory.
	data := world.CloneNativeEntityNBT(nbter.EncodeNBT())
	if data == nil {
		data = map[string]any{}
	}
	data["x"] = int32(pos.X())
	data["y"] = int32(pos.Y())
	data["z"] = int32(pos.Z())
	return data
}

// EncodeNBT encodes the PistonArm block actor with the fields BDS writes.
// Only a retracted piston is movable. BDS writes block positions as an int
// array, or as an empty list when there are none.
func (p Piston) EncodeNBT() map[string]any {
	var attached any = []any{}
	if len(p.Attached) > 0 {
		coords := make([]int32, 0, len(p.Attached)*3)
		for _, pos := range p.Attached {
			coords = append(coords, int32(pos.X()), int32(pos.Y()), int32(pos.Z()))
		}
		attached = coords
	}
	return map[string]any{
		"id":             "PistonArm",
		"Progress":       p.Progress,
		"LastProgress":   p.LastProgress,
		"isMovable":      boolByte(p.State == pistonStateRetracted),
		"AttachedBlocks": attached,
		"BreakBlocks":    []any{},
		"Sticky":         boolByte(p.Sticky),
		"State":          p.State,
		"NewState":       p.NewState,
	}
}

// DecodeNBT decodes a PistonArm block actor. Whether the piston extends and
// is powered follows from its state. Pistons saved before the facing
// stopped being written keep the facing they were saved with.
func (p Piston) DecodeNBT(data map[string]any) any {
	if _, ok := data["facing"]; ok {
		facing := cube.Face(nbtconv.Uint8(data, "facing"))
		if facing <= cube.FaceEast {
			p.Facing = facing
			p.legacyFacing = true
		}
	}
	if p.Facing > cube.FaceEast {
		p.Facing = cube.FaceUp
	}
	if _, ok := data["Sticky"]; ok {
		p.Sticky = nbtconv.Bool(data, "Sticky")
	}
	progress := float64(nbtconv.Float32(data, "Progress"))
	if math.IsNaN(progress) || math.IsInf(progress, 0) {
		progress = 0
	}
	p.Progress = float32(min(max(progress, 0), 1))
	lastProgress := float64(nbtconv.Float32(data, "LastProgress"))
	if math.IsNaN(lastProgress) || math.IsInf(lastProgress, 0) {
		lastProgress = 0
	}
	p.LastProgress = float32(min(max(lastProgress, 0), 1))
	p.State = nbtconv.Uint8(data, "State")
	p.NewState = nbtconv.Uint8(data, "NewState")
	p.previousState = p.NewState
	p.Extending = p.State == pistonStateExtending || p.State == pistonStateExtended
	p.Powered = p.Extending
	p.Moving = p.State == pistonStateExtending || p.State == pistonStateRetracting
	p.hasRequest = !p.Moving && p.NewState != p.State
	p.requestedState = p.NewState
	p.Attached = decodePistonAttachedBlocks(data)
	return p
}

func decodePistonAttachedBlocks(data map[string]any) []cube.Pos {
	raw, ok := data["AttachedBlocks"]
	if !ok {
		return nil
	}
	const maxCoords = pistonMoveLimit * 3
	var buf [maxCoords]int32
	coords := buf[:0]
	switch v := raw.(type) {
	case []int32:
		coords = v[:min(len(v), maxCoords)]
	case []int64:
		for _, n := range v[:min(len(v), maxCoords)] {
			coords = append(coords, int32(n))
		}
	case []any:
		for _, val := range v {
			if len(coords) == maxCoords {
				break
			}
			switch n := val.(type) {
			case int32:
				coords = append(coords, n)
			case int64:
				coords = append(coords, int32(n))
			case int:
				coords = append(coords, int32(n))
			}
		}
	default:
		// TAG_IntArray decodes as [N]int32, or a named slice for large arrays.
		a := reflect.ValueOf(raw)
		if (a.Kind() != reflect.Array && a.Kind() != reflect.Slice) || a.Type().Elem() != reflect.TypeFor[int32]() {
			return nil
		}
		n := reflect.Copy(reflect.ValueOf(buf[:]), a)
		coords = buf[:n]
	}
	if len(coords) < 3 {
		return nil
	}
	positions := make([]cube.Pos, 0, len(coords)/3)
	for i := 0; i+2 < len(coords); i += 3 {
		positions = append(positions, cube.Pos{int(coords[i]), int(coords[i+1]), int(coords[i+2])})
	}
	return positions
}
