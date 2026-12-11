package proto

import (
	"bytes"
	"testing"

	"github.com/dm-vev/adamant/net/bedrock/wire"
)

func TestColorCodecs(t *testing.T) {
	in := Color{0x12, 0x34, 0x56, 0x78}
	for _, tc := range []struct {
		name  string
		write func(*wire.Writer, *Color)
		read  func(*wire.Reader, *Color)
		want  []byte
	}{
		{
			name:  "RGBA",
			write: WriteRGBA,
			read:  ReadRGBA,
			want:  []byte{0x12, 0x34, 0x56, 0x78},
		},
		{
			name:  "ARGBBE",
			write: WriteARGBBE,
			read:  ReadARGBBE,
			want:  []byte{0x56, 0x34, 0x12, 0x78},
		},
		{
			name:  "Int32RGBA",
			write: WriteInt32RGBA,
			read:  ReadInt32RGBA,
			want: []byte{
				0x12, 0x00, 0x00, 0x00,
				0x34, 0x00, 0x00, 0x00,
				0x56, 0x00, 0x00, 0x00,
				0x78, 0x00, 0x00, 0x00,
			},
		},
	} {
		var w wire.Writer
		tc.write(&w, &in)
		if !bytes.Equal(w.B, tc.want) {
			t.Errorf("%s encode = %x, want %x", tc.name, w.B, tc.want)
		}
		var out Color
		r := wire.NewReader(w.B)
		tc.read(r, &out)
		if r.Err() != nil || r.Len() != 0 || out != in {
			t.Errorf("%s decode = (%v, err=%v, rem=%d), want %v", tc.name, out, r.Err(), r.Len(), in)
		}
	}
}
