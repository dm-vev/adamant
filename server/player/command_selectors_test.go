package player

import (
	"testing"

	"github.com/dm-vev/adamant/server/client/clienttest"
	"github.com/dm-vev/adamant/server/world"
)

func TestIsRestrictedMsgSelectorLeadingSlashSpace(t *testing.T) {
	for _, line := range []string{
		"/ msg @a[nbt={}] hi",
		"  /  tell @p hi",
		"/\tw @a hi",
		"/minecraft:msg @e hi",
		"msg \"@a[nbt={}]\" hi",
	} {
		if !isRestrictedMsgSelector(line) {
			t.Errorf("isRestrictedMsgSelector(%q) = false, want true", line)
		}
	}
	for _, line := range []string{
		"/ msg Steve hi",
		"/say @a hi",
		"/ msg",
	} {
		if isRestrictedMsgSelector(line) {
			t.Errorf("isRestrictedMsgSelector(%q) = true, want false", line)
		}
	}
}

func TestExecuteCommandBlocksNonOpMsgSelectors(t *testing.T) {
	w, _ := clientTestWorld(t)
	r := clienttest.New()
	withClientPlayer(t, w, r, func(tx *world.Tx, p *Player) {
		for _, line := range []string{"/msg @a hi", "/tell @e[nbt={}] hi", "/w @p hi", "/minecraft:msg @r hi"} {
			r.Reset()
			p.ExecuteCommand(line)
			if len(r.CallsTo("SendCommandOutput")) == 0 {
				t.Errorf("expected selector refusal output for %q", line)
			}
		}
	})
}
