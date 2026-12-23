package versions

import (
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	cases := []struct {
		name string
		want int32
	}{
		{"26.1", 775},
		{"26.1.1", 775},
		{"26.1.2", 775},
		{"775", 775},
		{" 26.1.2 ", 775},
		{"26.2", 776},
		{"776", 776},
		{"26.3", 777},
		{"777", 777},
		{"26.4", 778},
		{"778", 778},
		{"26.4.1", 779},
		{"779", 779},
	}
	for _, tc := range cases {
		p, err := Parse(tc.name)
		if err != nil {
			t.Errorf("Parse(%q): %v", tc.name, err)
			continue
		}
		if p.Number != tc.want {
			t.Errorf("Parse(%q).Number = %d, want %d", tc.name, p.Number, tc.want)
		}
	}
	for _, bad := range []string{"", "1.26.1", "26.0", "26.5", "774", "780", "v26.4"} {
		if p, err := Parse(bad); err == nil {
			t.Errorf("Parse(%q) = %v, want error", bad, p)
		} else if !strings.Contains(err.Error(), "26.1–26.1.2") || !strings.Contains(err.Error(), "26.3") {
			t.Errorf("Parse(%q) err = %q, want supported protocols listed", bad, err)
		}
	}
}

func TestByNumberAndOrdering(t *testing.T) {
	all := All()
	if len(all) != 5 {
		t.Fatalf("len(All()) = %d, want 5", len(all))
	}
	if all[0].Number != 775 || all[1].Number != 776 || all[2].Number != 777 || all[3].Number != 778 || all[4].Number != 779 {
		t.Fatalf("unexpected order in All(): %v", all)
	}
	if Model() != all[2] || NewestPrimary() != all[4] {
		t.Fatalf("Model=%v NewestPrimary=%v want %v / %v", Model(), NewestPrimary(), all[2], all[4])
	}
	if got := Configurable(); len(got) != 5 {
		t.Fatalf("len(Configurable()) = %d, want 5", len(got))
	}
	for _, p := range all {
		got, ok := ByNumber(p.Number)
		if !ok || got != p {
			t.Errorf("ByNumber(%d) = %v, %v; want %v", p.Number, got, ok, p)
		}
		if tbl := p.Table(); tbl == nil || tbl.Protocol() != p.Number {
			t.Errorf("protocol %d Table invalid: %v", p.Number, tbl)
		}
		if p.Wire == nil || p.Wire.Number != p.Number {
			t.Errorf("protocol %d Wire invalid: %v", p.Number, p.Wire)
		}
		if p.String() != p.Version {
			t.Errorf("protocol %d String() = %q, want %q", p.Number, p.String(), p.Version)
		}
	}
	if _, ok := ByNumber(774); ok {
		t.Errorf("ByNumber(774) = true, want false")
	}
}

func TestRangeString(t *testing.T) {
	cases := []struct {
		protos []*Protocol
		want   string
	}{
		{nil, ""},
		{[]*Protocol{p775}, "26.1–26.1.2"},
		{[]*Protocol{p776}, "26.2"},
		{[]*Protocol{p777}, "26.3"},
		{[]*Protocol{p775, p776}, "26.1–26.2"},
		{[]*Protocol{p776, p777}, "26.2–26.3"},
		{[]*Protocol{p775, p776, p777, p778, p779}, "26.1–26.4.1"},
		{[]*Protocol{p777, p775}, "26.1–26.1.2, 26.3"},
	}
	for _, tc := range cases {
		if got := RangeString(tc.protos); got != tc.want {
			t.Errorf("RangeString(%v) = %q, want %q", tc.protos, got, tc.want)
		}
	}
	if got := Supported(); got != "26.1–26.1.2 (775), 26.2 (776), 26.3 (777), 26.4 (778), 26.4.1 (779)" {
		t.Errorf("Supported() = %q", got)
	}
}
