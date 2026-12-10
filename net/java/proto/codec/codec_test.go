package codec

import "testing"

func TestByNumberAndAll(t *testing.T) {
	list := All()
	if len(list) != 3 || list[0].Number != 775 || list[1].Number != 776 || list[2].Number != 777 {
		t.Fatalf("unexpected codec list: %+v", list)
	}
	for _, want := range []int32{775, 776, 777} {
		c, ok := ByNumber(want)
		if !ok || c.Number != want {
			t.Fatalf("ByNumber(%d) = (%v, %v)", want, c, ok)
		}
	}
	if _, ok := ByNumber(774); ok {
		t.Fatal("ByNumber(774) unexpectedly succeeded")
	}
}
