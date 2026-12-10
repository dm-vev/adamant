package javatext

import (
	"strings"
	"unicode/utf8"

	"github.com/dm-vev/adamant/net/nbt"
	"github.com/dm-vev/adamant/server/text"
)

// NBT returns t as a Java Edition 26.3 text component in its NBT compound form
// (map[string]any).
//
// Always returning a compound (rather than collapsing plain literals to a bare
// string) matches net/nbt.NetworkBigEndian's nameless-root rule (which omits the
// root tag name only for TAG_Compound, matching Java's NbtIo.writeAnyTag on the
// wire) and keeps TAG_List elements in "extra" and "with" uniform TAG_Compounds.
func NBT(t text.Text) any {
	return nbtComponent(t, text.Style{}, true)
}

// MarshalNBT encodes t as network big-endian NBT (nameless root compound), as
// Java Edition 26.3 sends and reads text components over the network.
func MarshalNBT(t text.Text) ([]byte, error) {
	return nbt.MarshalEncoding(NBT(t), nbt.NetworkBigEndian)
}

// nbtComponent builds the compound of t, which inherits inherited. outermost is
// set for the outermost text, whose Reset is ignored just as in AppendJSON.
func nbtComponent(t text.Text, inherited text.Style, outermost bool) map[string]any {
	if t.IsZero() {
		return map[string]any{"text": ""}
	}
	s := t.Style()
	if s.Reset && outermost {
		s.Reset = false
	}

	m := make(map[string]any)
	key, fallback, isTr := t.Translation()
	if isTr {
		m["translate"] = validUTF8String(key)
		if fallback != "" {
			m["fallback"] = validUTF8String(fallback)
		}
	} else {
		lit, _ := t.Literal()
		m["text"] = validUTF8String(lit)
	}

	applyNBTStyle(m, s, inherited)

	effect := s.Inherit(inherited)
	if isTr {
		var with []map[string]any
		for arg := range t.Args() {
			with = append(with, nbtComponent(arg, effect, false))
		}
		if len(with) > 0 {
			m["with"] = with
		}
	}
	var extra []map[string]any
	for c := range t.Children() {
		extra = append(extra, nbtComponent(c, effect, false))
	}
	if len(extra) > 0 {
		m["extra"] = extra
	}
	return m
}

// applyNBTStyle sets colour and decoration tags on m, overriding inherited
// attributes when s.Reset is set consistently with AppendJSON.
func applyNBTStyle(m map[string]any, s, inherited text.Style) {
	colour, on, off := s.Colour, s.On, s.Off
	if s.Reset {
		if colour == text.NoColour && inherited.Colour != text.NoColour {
			colour = text.White
		}
		off = inherited.On &^ on
	}
	if colour != text.NoColour {
		m["color"] = colourName(colour)
	}
	for _, d := range decorations {
		switch {
		case on&d.d != 0:
			m[d.key] = true
		case off&d.d != 0:
			m[d.key] = false
		}
	}
}

// validUTF8String replaces invalid UTF-8 bytes with U+FFFD, matching
// appendString.
func validUTF8String(s string) string {
	if utf8.ValidString(s) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && size == 1 {
			b.WriteString("\uFFFD")
		} else {
			b.WriteString(s[i : i+size])
		}
		i += size
	}
	return b.String()
}
