package block

import (
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
)

func TestJukeboxAdvancePlaylistDoesNotDuplicateOverstackedDiscs(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	jPos, cPos := cube.Pos{0, 64, 0}, cube.Pos{0, 65, 0}
	<-w.Exec(func(tx *world.Tx) {
		chest := NewChest()
		_ = chest.inventory.SetItem(0, item.NewStack(item.MusicDisc{}, 5))
		stored, _ := chest.inventory.Item(0)
		tx.SetBlock(cPos, chest, nil)
		tx.SetBlock(jPos, Jukebox{}, nil)
		tx.Block(jPos).(Jukebox).advancePlaylist(jPos, tx, chest.inventory, 0)
		total := tx.Block(jPos).(Jukebox).Item.Count()
		for _, st := range chest.inventory.Slots() {
			total += st.Count()
		}
		if total != stored.Count() {
			t.Fatalf("total disc count after advancePlaylist = %d, want %d", total, stored.Count())
		}
	})
}
