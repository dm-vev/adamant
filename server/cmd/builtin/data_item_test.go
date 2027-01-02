package builtin

import (
	"testing"

	"github.com/dm-vev/adamant/server/cmd"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func TestItemReplaceAndModifyUnchestedMountNoPanic(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1, Entities: entity.DefaultRegistry}.New()
	defer w.Close()
	replaceCmd := cmd.New("itemreplace", "", nil, itemReplaceEntityCommand{})
	modifyCmd := cmd.New("itemmodify", "", nil, itemModifyEntityCommand{})
	<-w.Exec(func(tx *world.Tx) {
		tx.AddEntity(entity.NewDonkey(world.EntitySpawnOpts{Position: mgl64.Vec3{1, 64, 0}}))

		if out := runTestCommand(replaceCmd, "@e[type=donkey] 0 minecraft:stone", tx); out.ErrorCount() == 0 {
			t.Fatal("item replace on unchested donkey should report error")
		}
		if out := runTestCommand(modifyCmd, "@e[type=donkey] 0 Renamed", tx); out.ErrorCount() == 0 {
			t.Fatal("item modify on unchested donkey should report error")
		}
	})
}
