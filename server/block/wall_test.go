package block

import (
	"testing"

	"github.com/dm-vev/adamant/server/item"
)

func TestSnowBrickWallUsesBaseToolInfo(t *testing.T) {
	t.Parallel()
	wall := Wall{Block: SnowBricks{}}
	info := wall.BreakInfo()
	if !info.Harvestable(item.ToolNone{}) {
		t.Fatal("snow_brick_wall should be harvestable by hand")
	}
	if info.Effective(item.Pickaxe{Tier: item.ToolTierDiamond}) {
		t.Fatal("snow_brick_wall should not be pickaxe-effective")
	}
	if !info.Effective(item.Shovel{Tier: item.ToolTierDiamond}) {
		t.Fatal("snow_brick_wall should be shovel-effective")
	}
}
