// Package versions knows the protocols of Java Edition the adapter was built
// to speak, and ties each to its wire codec and registry data table.
//
// The session compiles against canonical v777 packet types (the model). A
// Protocol's Wire codec translates packets on the wire to/from that model, while
// Table() lazily provides that protocol's block states, items, entities,
// registries, tags, and known pack metadata.
package versions

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/dm-vev/adamant/net/java/proto/codec"
	"github.com/dm-vev/adamant/protocol/java/internal/javadata"
)

// Protocol is a protocol of Java Edition the adapter can speak: its wire
// codec, lazy registry/fallback table, and the game versions that speak it.
type Protocol struct {
	Number  int32
	Version string
	// Names lists the game releases that speak this protocol, oldest first.
	Names []string
	Wire  *codec.Codec
}

// Table returns the lazily-loaded registry and fallback data table for p.
func (p *Protocol) Table() *javadata.Table {
	if p == nil {
		return javadata.Latest()
	}
	return mustData(p.Number)
}

// String returns the primary version string of p.
func (p *Protocol) String() string { return p.Version }

// Range returns the release range of p, e.g. "26.1–26.1.2" or "26.3".
func (p *Protocol) Range() string {
	if len(p.Names) == 0 {
		return p.Version
	}
	if len(p.Names) == 1 {
		return p.Names[0]
	}
	return p.Names[0] + "–" + p.Names[len(p.Names)-1]
}

func mustData(proto int32) *javadata.Table {
	t, ok := javadata.ForProtocol(proto)
	if !ok {
		panic(fmt.Sprintf("versions: missing javadata table for protocol %d", proto))
	}
	return t
}

var (
	p775 = &Protocol{
		Number:  775,
		Version: "26.1",
		Names:   []string{"26.1", "26.1.1", "26.1.2"},
		Wire:    codec.V775,
	}
	p776 = &Protocol{
		Number:  776,
		Version: "26.2",
		Names:   []string{"26.2"},
		Wire:    codec.V776,
	}
	p777 = &Protocol{
		Number:  777,
		Version: "26.3",
		Names:   []string{"26.3"},
		Wire:    codec.V777,
	}
	p778 = &Protocol{
		Number:  778,
		Version: "26.4",
		Names:   []string{"26.4"},
		Wire:    codec.V778,
	}
	p779 = &Protocol{
		Number:  779,
		Version: "26.4.1",
		Names:   []string{"26.4.1"},
		Wire:    codec.V779,
	}

	all          = []*Protocol{p775, p776, p777, p778, p779}
	configurable = []*Protocol{p775, p776, p777, p778, p779}
	newest       = p779
)

// All returns all Java protocols the adapter was built with, oldest first.
func All() []*Protocol { return slices.Clone(all) }

// Configurable returns the protocols a config may name, oldest first.
func Configurable() []*Protocol { return slices.Clone(configurable) }

// Model returns the protocol of the canonical v777 packet model.
func Model() *Protocol { return p777 }

// NewestPrimary returns the newest protocol a config may name as primary.
func NewestPrimary() *Protocol { return newest }

// ByNumber returns the protocol matching n, if supported by this build.
func ByNumber(n int32) (*Protocol, bool) {
	for _, p := range all {
		if p.Number == n {
			return p, true
		}
	}
	return nil, false
}

// Parse resolves a release name ("26.1", "26.1.1", "26.1.2", "26.2", "26.3")
// or protocol number string ("775", "776", "777") to a configurable Protocol.
func Parse(name string) (*Protocol, error) {
	name = strings.TrimSpace(name)
	if n, err := strconv.ParseInt(name, 10, 32); err == nil {
		if p, ok := ByNumber(int32(n)); ok && slices.Contains(configurable, p) {
			return p, nil
		}
	}
	for _, p := range configurable {
		if slices.Contains(p.Names, name) {
			return p, nil
		}
	}
	return nil, fmt.Errorf("protocol %q is not supported: this build supports %s", name, Supported())
}

// Supported describes all configurable Java protocols.
func Supported() string {
	parts := make([]string, len(configurable))
	for i, p := range configurable {
		parts[i] = fmt.Sprintf("%s (%d)", p.Range(), p.Number)
	}
	return strings.Join(parts, ", ")
}

// RangeString formats protocols as a human-readable version range such as
// "26.1–26.3" for contiguous protocols or comma-joined spans otherwise.
func RangeString(protocols []*Protocol) string {
	var runs [][]*Protocol
	var cur []*Protocol
	for _, p := range all {
		if slices.Contains(protocols, p) {
			cur = append(cur, p)
			continue
		}
		if len(cur) > 0 {
			runs = append(runs, cur)
			cur = nil
		}
	}
	if len(cur) > 0 {
		runs = append(runs, cur)
	}
	if len(runs) == 0 {
		return ""
	}
	parts := make([]string, len(runs))
	for i, r := range runs {
		parts[i] = formatRun(r)
	}
	return strings.Join(parts, ", ")
}

func formatRun(r []*Protocol) string {
	first := r[0].Version
	if len(r[0].Names) > 0 {
		first = r[0].Names[0]
	}
	lastP := r[len(r)-1]
	last := lastP.Version
	if len(lastP.Names) > 0 {
		last = lastP.Names[len(lastP.Names)-1]
	}
	if first == last {
		return first
	}
	return first + "–" + last
}
