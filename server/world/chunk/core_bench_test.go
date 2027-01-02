package chunk

import (
	"fmt"
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
)

// Keep setup, including palette growth, outside the point access measurements.
func BenchmarkPalettedStorage(b *testing.B) {
	for _, width := range []paletteSize{0, 1, 3, 5, 6, 8, 16} {
		values := make([]uint32, 1<<min(width, 9))
		for i := range values {
			values[i] = uint32(i)
		}
		s := newPalettedStorageWithValues(make([]uint32, width.uint32s()), width, values)
		mask := len(values) - 1
		for i := range 4096 {
			s.SetPaletteIndex(byte(i>>8), byte(i), byte(i>>4), uint16(i&mask))
		}
		b.Run(fmt.Sprintf("At/%dbit", width), func(b *testing.B) {
			b.ReportAllocs()
			i := 0
			for b.Loop() {
				s.At(byte(i>>8), byte(i), byte(i>>4))
				i++
			}
		})
		b.Run(fmt.Sprintf("Compact/%dbit", width), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				s.compact()
			}
		})
		b.Run(fmt.Sprintf("Set/%dbit", width), func(b *testing.B) {
			b.ReportAllocs()
			i := 0
			for b.Loop() {
				s.Set(byte(i>>8), byte(i), byte(i>>4), uint32((i^(i>>12))&mask&3))
				i++
			}
		})
	}
}

func BenchmarkPalettedStorageShrink(b *testing.B) {
	// A 16-bit palette with only three live values. Reset the storage header
	// and palette each iteration so every call actually repacks the indices.
	values := make([]uint32, 512)
	for i := range values {
		values[i] = uint32(i)
	}
	words := make([]uint32, paletteSize(16).uint32s())
	for i := range words {
		words[i] = uint32(i%3) * 200 * 0x10001
	}
	b.ReportAllocs()
	for b.Loop() {
		var p Palette
		initPalette(&p, 16, values)
		s := PalettedStorage{palette: &p}
		s.initIndices(words)
		s.compact()
	}
}

func BenchmarkDenseBiomePalette(b *testing.B) {
	c := New(testBlockRegistry{}, cube.Range{-64, 319})
	var grid [256]uint32
	for i := range grid {
		grid[i] = uint32(i)
	}
	c.FillBiomes2D(grid[:])
	data := Encode(c, DiskEncoding)
	b.Run("Encode", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			Encode(c, DiskEncoding)
		}
	})
	b.Run("Decode", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if _, err := DiskDecode(c.br, data, c.r); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func BenchmarkLightAreaRefill(b *testing.B) {
	for _, terrain := range []string{"Empty", "Lit"} {
		b.Run(terrain, func(b *testing.B) {
			c := New(edgeLightRegistry{}, cube.Range{-64, 319})
			if terrain == "Lit" {
				c.SetBlock(7, -1, 7, 0, 2)
				c.SetBlock(4, 2, 4, 0, 1)
			}
			area := LightArea([]*Chunk{c}, -3, 2)
			area.Fill()
			b.ReportAllocs()
			for b.Loop() {
				area.Fill()
			}
		})
	}
}
