package block

import (
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/player/chat"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
)

// RespawnAnchor is a block that allows the player to set their spawn point in the Nether.
type RespawnAnchor struct {
	solid
	bassDrum

	// Charge is the Glowstone charge of the RespawnAnchor.
	Charge int
}

// LightEmissionLevel ...
func (r RespawnAnchor) LightEmissionLevel() uint8 {
	return uint8(max(0, 3+4*(r.Charge-1)))
}

// EncodeItem ...
func (r RespawnAnchor) EncodeItem() (name string, meta int16) {
	return "minecraft:respawn_anchor", 0
}

// EncodeBlock ...
func (r RespawnAnchor) EncodeBlock() (string, map[string]any) {
	return "minecraft:respawn_anchor", map[string]any{"respawn_anchor_charge": int32(r.Charge)}
}

// BreakInfo ...
func (r RespawnAnchor) BreakInfo() BreakInfo {
	return newBreakInfo(50, func(t item.Tool) bool {
		return t.ToolType() == item.TypePickaxe && t.HarvestLevel() >= item.ToolTierDiamond.HarvestLevel
	}, pickaxeEffective, oneOf(RespawnAnchor{})).withBlastResistance(1200)
}

// Activate ...
func (r RespawnAnchor) Activate(pos cube.Pos, clickedFace cube.Face, tx *world.Tx, u item.User, ctx *item.UseContext) bool {
	held, _ := u.HeldItems()
	_, usingGlowstone := held.Item().(Glowstone)

	sleeper, ok := u.(world.Sleeper)
	if !ok {
		return false
	}

	if r.Charge < 4 && usingGlowstone {
		r.Charge++
		tx.SetBlock(pos, r, nil)
		notifyComparatorUpdate(pos, tx)
		ctx.SubtractFromCount(1)
		tx.PlaySound(pos.Vec3Centre(), sound.RespawnAnchorCharge{Charge: r.Charge})
		return true
	}

	w := tx.World()

	if r.Charge > 0 {
		if w.Dimension() == world.Nether {
			previousSpawn := w.PlayerSpawn(sleeper.UUID())
			if setter, ok := sleeper.(interface {
				SetRespawnPosition(cube.Pos, world.Dimension)
			}); ok {
				setter.SetRespawnPosition(pos, w.Dimension())
			} else if previousSpawn != pos {
				w.SetPlayerSpawn(sleeper.UUID(), pos)
			}
			if previousSpawn == pos {
				return true
			}
			tx.PlaySound(pos.Vec3Centre(), sound.Custom{Name: "block.respawn_anchor.set_spawn", Volume: 1, Pitch: 1})
			sleeper.Messaget(chat.MessageRespawnPointSet)
			return true
		}
		tx.SetBlock(pos, nil, nil)
		notifyComparatorUpdate(pos, tx)
		ExplosionConfig{
			SpawnFire: true,
		}.Explode(tx, world.BlockExplosionSource{
			Block:         r,
			Pos:           pos,
			ExplosionSize: 5,
		})
		return true
	}

	return false
}

// allRespawnAnchors returns all possible respawn anchors.
func allRespawnAnchors() []world.Block {
	all := make([]world.Block, 0, 5)
	for i := 0; i < 5; i++ {
		all = append(all, RespawnAnchor{Charge: i})
	}
	return all
}

func (r RespawnAnchor) CanRespawnOn() bool {
	return r.Charge > 0
}

func (r RespawnAnchor) RespawnOn(pos cube.Pos, u item.User, w *world.Tx) {
	if r.Charge <= 0 {
		return
	}
	w.SetBlock(pos, RespawnAnchor{Charge: r.Charge - 1}, nil)
	notifyComparatorUpdate(pos, w)
	w.PlaySound(pos.Vec3(), sound.RespawnAnchorDeplete{Charge: r.Charge - 1})
}

// ComparatorOutput returns the redstone signal output for a comparator.
func (r RespawnAnchor) ComparatorOutput(*world.Tx, cube.Pos) uint8 {
	switch r.Charge {
	case 1:
		return 3
	case 2:
		return 7
	case 3:
		return 11
	case 4:
		return 15
	default:
		return 0
	}
}
