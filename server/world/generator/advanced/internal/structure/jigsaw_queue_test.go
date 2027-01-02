package structure

import (
	"math"
	"testing"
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
