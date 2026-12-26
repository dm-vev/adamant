package resource

import (
	"testing"
)

func TestDataChunkCountGuard(t *testing.T) {
	p := &Pack{}
	if got := p.DataChunkCount(0); got != 0 {
		t.Fatalf("DataChunkCount(0) = %d, want 0", got)
	}
	if got := p.DataChunkCount(-5); got != 0 {
		t.Fatalf("DataChunkCount(-5) = %d, want 0", got)
	}
}

func TestStripJSONCStandaloneSlash(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{`a / b`, `a/b`},
		{`1/2 // comment` + "\n" + `3`, `1/23`},
		{`a / "b" /* c */ d`, `a/"b"d`},
		{`trailing/`, `trailing/`},
		{`{"u":"http://example.com"}`, `{"u":"http://example.com"}`},
		{"// comment \\\n" + `{"a":"b"}`, `{"a":"b"}`},
		{"# comment \\\n" + `{"a":"b"}`, `{"a":"b"}`},
		{"/* comment \\*/" + `{"a":"b"}`, `{"a":"b"}`},
		{`{"s":"a\"b\\"}`, `{"s":"a\"b\\"}`},
	}
	for _, tc := range cases {
		if got := string(stripJSONC([]byte(tc.in))); got != tc.want {
			t.Errorf("stripJSONC(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
