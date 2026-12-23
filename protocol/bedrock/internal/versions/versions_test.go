package versions

import (
	"strings"
	"testing"

	"github.com/dm-vev/adamant/net/bedrock/proto/convert/c2225"
	"github.com/dm-vev/adamant/net/bedrock/proto/convert/c2259"
	"github.com/dm-vev/adamant/net/bedrock/proto/v2193"
	"github.com/dm-vev/adamant/net/bedrock/proto/v2259"
)

func TestParse(t *testing.T) {
	for _, name := range []string{"1.26.40", "26.40", "1.26.41", "26.41", "1.26.42", "26.42", "1.26.43", "26.43", "1.26.44", "26.44", "2168"} {
		if p, err := Parse(name); err != nil || p.Number != 2168 {
			t.Errorf("Parse(%q) = %v, %v, want 2168", name, p, err)
		}
	}
	for _, name := range []string{"1.26.45", "26.45", "2169"} {
		if p, err := Parse(name); err != nil || p.Number != 2169 {
			t.Errorf("Parse(%q) = %v, %v, want 2169", name, p, err)
		}
	}
	for _, name := range []string{"1.26.50", "26.50", "1.26.51", "26.51", "1.26.52", "26.52", "2193", " 26.52 "} {
		p, err := Parse(name)
		if err != nil {
			t.Errorf("Parse(%q): %v", name, err)
			continue
		}
		if p.Number != 2193 {
			t.Errorf("Parse(%q) = %d, want 2193", name, p.Number)
		}
	}
	for _, name := range []string{"1.26.60", "26.60", "1.26.61", "26.61", "1.26.62", "26.62", "1.26.65", "26.65", "1.26.66", "26.66", "2225"} {
		if p, err := Parse(name); err != nil || p.Number != 2225 {
			t.Errorf("Parse(%q) = %v, %v, want 2225", name, p, err)
		}
	}
	for _, name := range []string{"1.26.70", "26.70", "1.26.71", "26.71", "2259"} {
		if p, err := Parse(name); err != nil || p != Model() {
			t.Errorf("Parse(%q) = %v, %v, want 2259", name, p, err)
		}
	}
	if NewestPrimary() != Model() {
		t.Errorf("the session speaks up to %v as its primary", NewestPrimary())
	}
	for _, name := range []string{"", "1.26.30", "26.4", "1.26", "26.80", "1.26.80", "2250", "2192", "v1.26.50", "1.26.50.5", "0x891"} {
		p, err := Parse(name)
		if err == nil {
			t.Errorf("Parse(%q) = %d, want an error", name, p.Number)
			continue
		}
		if want := "this build supports 1.26.40 (26.40–26.44), 1.26.45 (26.45), 1.26.50 (26.50–26.52), 1.26.60 (26.60–26.66), 1.26.70 (26.70–26.71)"; !strings.Contains(err.Error(), want) {
			t.Errorf("Parse(%q): %q does not name the protocols supported (%q)", name, err, want)
		}
	}
}

// TestByNumber finds every protocol the adapter was built with.
func TestByNumber(t *testing.T) {
	for _, n := range []int32{2168, 2169, 2193, 2225} {
		if p, ok := ByNumber(n); !ok || p.Number != n {
			t.Fatalf("ByNumber(%d) = %v, %v", n, p, ok)
		}
	}
	if p, ok := ByNumber(2259); !ok || p != Model() {
		t.Fatalf("ByNumber(2259) = %v, %v", p, ok)
	}
	if p, ok := ByNumber(2250); ok {
		t.Fatalf("ByNumber(2250) = %v", p)
	}
}

// TestAll checks the protocols are in order and the model is the newest:
// only the newest codec package can carry every field.
func TestAll(t *testing.T) {
	ps := All()
	if len(ps) == 0 || ps[len(ps)-1] != Model() {
		t.Fatalf("the model is not the newest protocol of %v", ps)
	}
	names := map[string]int32{}
	for i, p := range ps {
		if i > 0 && ps[i-1].Number >= p.Number {
			t.Errorf("%d comes before %d", ps[i-1].Number, p.Number)
		}
		if p.Version != p.Names[0] {
			t.Errorf("%d tells clients %s, not its first release %s", p.Number, p.Version, p.Names[0])
		}
		if p.New == nil || p.FromClient == nil {
			t.Errorf("%d has no codecs", p.Number)
		}
		if (p == Model()) == p.Converts() {
			t.Errorf("%d: Converts() = %v", p.Number, p.Converts())
		}
		if p.Converts() && (p.Out == nil || p.In == nil || p.Same == nil) {
			t.Errorf("%d converts without Out, In and Same", p.Number)
		}
		if p.SetShieldID == nil {
			t.Errorf("%d has no shield ID to set", p.Number)
		}
		for _, n := range p.Names {
			if other, ok := names[n]; ok {
				t.Errorf("%s names %d and %d", n, other, p.Number)
			}
			names[n] = p.Number
		}
	}
	ps[0] = nil
	if All()[0] == nil {
		t.Fatal("All returns the registry itself")
	}
}

// TestModelIsV2259 checks the session is compiled against the codecs of
// 2259, and that 2193 reaches it through c2225 and c2259.
func TestModelIsV2259(t *testing.T) {
	m := Model()
	if m.Number != v2259.Protocol || m.Version != v2259.Version || m.Range() != "26.70–26.71" {
		t.Fatalf("model %d %s %s", m.Number, m.Version, m.Range())
	}
	if pk := m.New(v2259.IDLogin); pk == nil || pk.ID() != v2259.IDLogin || !m.FromClient(v2259.IDLogin) {
		t.Fatal("the model does not decode a Login")
	}
	d, _ := ByNumber(2193)
	if d.Number != v2193.Protocol || d.Version != v2193.Version || d.Range() != "26.50–26.52" {
		t.Fatalf("default %d %s %s", d.Number, d.Version, d.Range())
	}
	if _, ok := d.New(v2193.IDStartGame).(*v2193.StartGamePacket); !ok {
		t.Fatal("2193 does not decode with its own codecs")
	}
	for _, id := range []uint32{v2193.IDSetTime, v2193.IDText, v2193.IDMoveActorDelta, v2193.IDLevelChunk, v2193.IDStartGame} {
		wantSame := c2225.Same(id) && c2259.Same(id)
		if d.SameLayout(id) != wantSame {
			t.Errorf("packet %d: SameLayout %v, want %v", id, d.SameLayout(id), wantSame)
		}
		if !m.SameLayout(id) {
			t.Errorf("packet %d is not of the layout of the model in the model", id)
		}
	}
	// A packet of the same layout goes as it is; one that changed is
	// converted.
	st := &v2259.SetTimePacket{Time: 100}
	if out := d.Out(st); len(out) != 1 || out[0] != st || !d.Keeps(st) {
		t.Fatalf("Out(SetTime) = %v", out)
	}
	if d.Keeps(&v2259.AnimatePacket{}) {
		t.Fatal("2193 keeps an Animate of the model as it is")
	}
	if out := d.Out(&v2259.AnimatePacket{ActionType: 1}); len(out) != 1 {
		t.Fatalf("Out(Animate) = %v", out)
	} else if _, ok := out[0].(*v2193.AnimatePacket); !ok {
		t.Fatalf("Out(Animate) = %T", out[0])
	}
}
