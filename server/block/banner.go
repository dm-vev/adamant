package block

import (
	"fmt"
	"strings"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/nbtconv"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// Banner is a tall decorative block that can be customised.
type Banner struct {
	empty
	transparent

	// Colour is the colour of the banner.
	Colour item.Colour
	// Attach is the attachment of the Banner. It is either of the type WallAttachment or StandingAttachment.
	Attach Attachment
	// Patterns represents the patterns the Banner should show when rendering.
	Patterns []BannerPatternLayer
	// Illager returns true if the banner is an illager banner.
	Illager bool
}

// Pick ...
func (b Banner) Pick() item.Stack {
	return item.NewStack(Banner{Colour: b.Colour, Patterns: b.Patterns, Illager: b.Illager}, 1)
}

// MaxCount ...
func (Banner) MaxCount() int {
	return 16
}

// BreakInfo ...
func (b Banner) BreakInfo() BreakInfo {
	return newBreakInfo(1, alwaysHarvestable, axeEffective, oneOf(b))
}

// UseOnBlock ...
func (b Banner) UseOnBlock(pos cube.Pos, face cube.Face, _ mgl64.Vec3, tx *world.Tx, user item.User, ctx *item.UseContext) (used bool) {
	pos, face, used = firstReplaceable(tx, pos, face, b)
	if !used || face == cube.FaceDown {
		return false
	}

	if face == cube.FaceUp {
		b.Attach = StandingAttachment(user.Rotation().Orientation().Opposite())
		place(tx, pos, b, user, ctx)
		return placed(ctx)
	}
	b.Attach = WallAttachment(face.Direction())
	place(tx, pos, b, user, ctx)
	return placed(ctx)
}

// NeighbourUpdateTick ...
func (b Banner) NeighbourUpdateTick(pos, _ cube.Pos, tx *world.Tx) {
	if b.Attach.hanging {
		if _, ok := tx.Block(pos.Side(b.Attach.facing.Opposite().Face())).(Air); ok {
			breakBlock(b, pos, tx)
		}
	} else if _, ok := tx.Block(pos.Side(cube.FaceDown)).(Air); ok {
		breakBlock(b, pos, tx)
	}
}

// EncodeItem ...
func (b Banner) EncodeItem() (name string, meta int16) {
	return "minecraft:banner", invertColour(b.Colour)
}

// EncodeBlock ...
func (b Banner) EncodeBlock() (name string, properties map[string]any) {
	if b.Attach.hanging {
		return "minecraft:wall_banner", map[string]any{"facing_direction": int32(b.Attach.facing + 2)}
	}
	return "minecraft:standing_banner", map[string]any{"ground_sign_direction": int32(b.Attach.o)}
}

// WithCanonicalState applies the state-backed properties of a Java banner while
// retaining its patterns and other actor-only state.
func (b Banner) WithCanonicalState(name string, properties map[string]any) (world.Block, error) {
	name = strings.TrimPrefix(name, "minecraft:")
	wall := strings.HasSuffix(name, "_wall_banner")
	colourName := strings.TrimSuffix(name, "_banner")
	if wall {
		colourName = strings.TrimSuffix(colourName, "_wall")
	}
	colour, ok := actorColour(colourName)
	if !ok {
		return nil, fmt.Errorf("java banner: unsupported state %q", name)
	}
	if wall {
		facing, err := actorString(properties, "facing", "north")
		if err != nil {
			return nil, fmt.Errorf("java banner: %w", err)
		}
		direction, err := actorFacing(facing)
		if err != nil {
			return nil, fmt.Errorf("java banner: %w", err)
		}
		b.Attach = WallAttachment(direction)
	} else {
		rotation := int64(0)
		if raw, exists := properties["rotation"]; exists {
			var valid bool
			rotation, valid = actorInteger(raw)
			if !valid || rotation < 0 || rotation > 15 {
				return nil, fmt.Errorf("java banner: invalid rotation %v", raw)
			}
		}
		b.Attach = StandingAttachment(cube.Orientation(rotation))
	}
	b.Colour = colour
	return b, nil
}

// EncodeNBT ...
func (b Banner) EncodeNBT() map[string]any {
	patterns := make([]any, 0, len(b.Patterns))
	for _, p := range b.Patterns {
		patterns = append(patterns, p.EncodeNBT())
	}
	return map[string]any{
		"id":       "Banner",
		"Patterns": patterns,
		"Type":     int32(boolByte(b.Illager)),
		"Base":     int32(invertColour(b.Colour)),
	}
}

// DecodeNBT ...
func (b Banner) DecodeNBT(m map[string]any) any {
	if _, ok := m["Base"]; ok {
		// Banner items do not have the Base NBT.
		b.Colour = invertColourID(int16(nbtconv.Int32(m, "Base")))
	}
	b.Illager = nbtconv.Int32(m, "Type") == 1
	if patterns := nbtconv.Slice(m, "Patterns"); patterns != nil {
		const maxBannerPatterns = 16
		limit := min(len(patterns), maxBannerPatterns)
		b.Patterns = make([]BannerPatternLayer, 0, limit)
		for _, raw := range patterns {
			if len(b.Patterns) >= maxBannerPatterns {
				break
			}
			patternData, ok := raw.(map[string]any)
			if !ok {
				// Skip malformed pattern entries to avoid panics on corrupted NBT.
				continue
			}
			if layer, ok := (BannerPatternLayer{}).DecodeNBT(patternData).(BannerPatternLayer); ok {
				b.Patterns = append(b.Patterns, layer)
			}
		}
	}
	return b
}

// invertColour converts the item.Colour passed and returns the colour ID inverted.
func invertColour(c item.Colour) int16 {
	return ^int16(c.Uint8()) & 0xf
}

// invertColourID converts the int16 passed the returns the item.Colour inverted.
func invertColourID(id int16) item.Colour {
	return item.Colours()[uint8(^id&0xf)]
}

// allBanners returns all possible banners.
func allBanners() (banners []world.Block) {
	for _, d := range cube.Directions() {
		banners = append(banners, Banner{Attach: WallAttachment(d)})
	}
	for o := cube.Orientation(0); o <= 15; o++ {
		banners = append(banners, Banner{Attach: StandingAttachment(o)})
	}
	return
}
