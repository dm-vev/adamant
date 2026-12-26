package structure

import (
	"math"
	"testing"

	"github.com/dm-vev/adamant/server/world"
)

func TestJigsawQueueMinInt32NotDropped(t *testing.T) {
	var q jigsawQueue
	q.push(jigsawPending{depth: 1}, 0)
	q.push(jigsawPending{depth: 2}, math.MinInt32)

	first, ok := q.pop()
	if !ok || first.depth != 1 {
		t.Fatalf("first pop = (%+v, %t), want depth 1", first, ok)
	}
	second, ok := q.pop()
	if !ok || second.depth != 2 {
		t.Fatalf("second pop = (%+v, %t), want depth 2 (MinInt32)", second, ok)
	}
	if _, ok := q.pop(); ok {
		t.Fatal("queue unexpectedly non-empty after popping both items")
	}
}

func TestBlockEntityPayloadLecternZeroPagesClampsToZero(t *testing.T) {
	payload, err := BlockEntityPayload(
		world.BlockState{Name: "minecraft:lectern"},
		[3]int32{0, 64, 0},
		map[string]any{
			"id": "minecraft:lectern",
			"Book": map[string]any{
				"id":    "minecraft:written_book",
				"count": int32(1),
				"components": map[string]any{
					"minecraft:written_book_content": map[string]any{
						"title":  "Empty",
						"author": "Test",
						"pages":  []any{},
					},
				},
			},
			"Page": int32(0),
		},
	)
	if err != nil {
		t.Fatalf("BlockEntityPayload lectern: %v", err)
	}
	if page, ok := nbtInt(payload["page"]); !ok || page != 0 {
		t.Fatalf("lectern page = %v (%T), want 0", payload["page"], payload["page"])
	}
}

func TestAdaptItemFrameEntitiesPreservesBeyondChunk(t *testing.T) {
	out, err := (Placement{BeyondChunk: true}).AdaptItemFrameEntities()
	if err != nil {
		t.Fatalf("AdaptItemFrameEntities: %v", err)
	}
	if !out.BeyondChunk {
		t.Fatal("AdaptItemFrameEntities dropped BeyondChunk=true")
	}
}
