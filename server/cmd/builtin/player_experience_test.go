package builtin

import (
	"math"
	"strings"
	"testing"

	"github.com/dm-vev/adamant/server/player"
	"github.com/dm-vev/adamant/server/world"
)

func TestExperienceCommandAddLevelsSetPointsAndQuery(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	defer w.Close()
	<-w.Exec(func(tx *world.Tx) {
		p := tx.AddEntity(world.EntitySpawnOpts{}.New(player.Type, player.Config{Name: "XPTarget"})).(*player.Player)
		xp := newExperienceCommand()
		runTestCommand(xp, "add @a 3 levels", tx)
		if p.ExperienceLevel() != 3 {
			t.Fatalf("add levels: level=%d, want 3", p.ExperienceLevel())
		}
		runTestCommand(xp, "set @a 17 points", tx)
		if p.Experience() != 17 {
			t.Fatalf("set points: experience=%d, want 17", p.Experience())
		}
		query := runTestCommand(xp, "query @p points", tx)
		if query.MessageCount() != 1 || !strings.Contains(query.Messages()[0].String(), "17") {
			t.Fatalf("query messages=%v errors=%v", query.Messages(), query.Errors())
		}
		if bad := runTestCommand(xp, "query @a points", tx); bad.ErrorCount() == 0 {
			t.Fatal("query @a unexpectedly succeeded for single-player argument")
		}
	})
}

func TestExperienceCommandMaxInt32Bounds(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	defer w.Close()
	<-w.Exec(func(tx *world.Tx) {
		p := tx.AddEntity(world.EntitySpawnOpts{}.New(player.Type, player.Config{Name: "XPMaxTarget"})).(*player.Player)
		xp := newExperienceCommand()
		if out := runTestCommand(xp, "set @a 2147483648 levels", tx); out.ErrorCount() == 0 {
			t.Fatal("xp set > MaxInt32 levels unexpectedly succeeded")
		}
		if out := runTestCommand(xp, "add @a 2147483648 levels", tx); out.ErrorCount() != 0 {
			t.Fatalf("xp add > MaxInt32 levels returned errors: %v", out.Errors())
		}
		if p.Experience() != math.MaxInt {
			t.Fatalf("xp add clamp: experience=%d, want %d", p.Experience(), math.MaxInt)
		}
	})
}
