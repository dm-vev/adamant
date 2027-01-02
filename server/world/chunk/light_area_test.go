package chunk

import "testing"

func TestLightAreaRejectsEmptySlice(t *testing.T) {
	defer func() {
		r := recover()
		if r == nil {
			t.Fatal("expected panic for empty LightArea slice")
		}
		if r != "area must have a square chunk area" {
			t.Fatalf("unexpected panic value: %v", r)
		}
	}()
	LightArea(nil, 0, 0)
}
