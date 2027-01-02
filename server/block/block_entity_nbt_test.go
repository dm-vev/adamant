package block

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"
)

func TestEndPortalFrameHasNoBlockEntityAndStructureBlockLimitsAndBannerCap(t *testing.T) {
	t.Parallel()
	if _, ok := any(EndPortalFrame{}).(world.NBTer); ok {
		t.Fatal("EndPortalFrame must not implement world.NBTer")
	}

	// Structure sizes and offsets are bounded per axis. Names must stay valid UTF-8.
	sb := StructureBlock{}.DecodeNBT(map[string]any{
		"xStructureSize":   int32(100),
		"yStructureSize":   int32(500),
		"zStructureSize":   int32(-5),
		"xStructureOffset": int32(-100),
		"yStructureOffset": int32(400),
		"zStructureOffset": int32(100),
		"structureName":    strings.Repeat("é", 200), // 400 bytes, 2-byte UTF-8 runes
	}).(StructureBlock)
	if sb.Size != [3]int{64, 384, 0} {
		t.Fatalf("StructureBlock.Size = %v, want [64 384 0]", sb.Size)
	}
	if sb.Offset != (cube.Pos{-64, 384, 64}) {
		t.Fatalf("StructureBlock.Offset = %v, want {-64 384 64}", sb.Offset)
	}
	if len(sb.Name) > maxStructureNameLen || !utf8.ValidString(sb.Name) {
		t.Fatalf("StructureBlock.Name len=%d validUTF8=%v", len(sb.Name), utf8.ValidString(sb.Name))
	}

	// Banners retain up to 16 patterns.
	rawPatterns := make([]any, 20)
	for i := range rawPatterns {
		rawPatterns[i] = map[string]any{"Pattern": "flo", "Color": int32(1)}
	}
	b := Banner{}.DecodeNBT(map[string]any{"Patterns": rawPatterns}).(Banner)
	if len(b.Patterns) != 16 {
		t.Fatalf("Banner decoded %d patterns, want 16", len(b.Patterns))
	}
}
