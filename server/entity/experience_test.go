package entity

import (
	"math"
	"testing"
)

func TestExperienceSetLevelOverflowAndDecReset(t *testing.T) {
	m := NewExperienceManager()
	m.SetProgress(0.37)
	if m.dec == 0 {
		t.Fatalf("expected non-zero dec after SetProgress(0.37)")
	}
	m.SetLevel(10)
	if m.dec != 0 {
		t.Fatalf("SetLevel did not reset dec: got %v, want 0", m.dec)
	}

	// Guard against int64 overflow at large levels up to MaxInt32.
	for _, lvl := range []int{1_000_000, 1_431_655_766, math.MaxInt32} {
		m2 := NewExperienceManager()
		m2.SetProgress(0.9)
		m2.SetLevel(lvl)
		if m2.Experience() < 0 {
			t.Fatalf("SetLevel(%d) overflowed Experience() to negative: %d", lvl, m2.Experience())
		}
		if m2.dec != 0 {
			t.Fatalf("SetLevel(%d) did not reset dec: %v", lvl, m2.dec)
		}
	}
	if got := experienceForLevels(math.MaxInt32); got != math.MaxInt {
		t.Fatalf("experienceForLevels(MaxInt32) = %d, want MaxInt (%d)", got, math.MaxInt)
	}
}

func TestExperienceAddOverflowClampsToMaxInt(t *testing.T) {
	m := NewExperienceManager()
	m.Add(math.MaxInt - 10)
	m.Add(100)
	if m.Experience() != math.MaxInt {
		t.Fatalf("Add overflow: experience=%d, want MaxInt (%d)", m.Experience(), math.MaxInt)
	}
	if m.dec != 0 {
		t.Fatalf("Add overflow: dec=%v, want 0", m.dec)
	}
}
