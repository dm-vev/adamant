package javaadapter

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/dm-vev/adamant/protocol/java/internal/versions"
	"github.com/dm-vev/adamant/server/config"
)

// defaultCompressionThreshold is the minimum packet payload size in bytes
// before Java Edition packets are zlib-compressed by default.
const defaultCompressionThreshold = 256

const (
	allProtocols   = "all"
	latestProtocol = "latest"
)

// UserConfig is the part of config.toml the Java Edition adapter owns: the
// [Java] table. It may be serialised and is converted to a Config by
// UserConfig.Config.
type UserConfig struct {
	// Java configures the TCP listener for clients of Java Edition.
	Java struct {
		// Address is the TCP address clients of Java Edition find the server
		// at, such as ":25565". An empty value leaves them out.
		Address string
		// AuthEnabled controls whether players joining over Java Edition must
		// sign in with Mojang online-mode encryption and session verification.
		AuthEnabled bool
		// CompressionThreshold sets the minimum packet payload size in bytes
		// before Java Edition packets are zlib-compressed (-1 disables
		// compression, 0 compresses all packets). Defaults to 256.
		CompressionThreshold int
		// Protocols are the Java Edition protocols clients may join with, by
		// release ("26.1", "26.1.1", "26.1.2", "26.2", "26.3"), protocol number
		// ("775", "776", "777"), or "all" for every protocol this build speaks.
		Protocols []string
		// PrimaryProtocol is the primary Java Edition protocol advertised when
		// StatusOnly is false, or "latest" to follow the newest of Protocols.
		PrimaryProtocol string
		// StatusOnly keeps the listener in status-and-redirect mode: clients
		// see the server as Bedrock Edition and logins are disconnected with
		// Message instead of joining the game.
		StatusOnly bool
		// Message is what a client of Java Edition that joins is told when
		// StatusOnly is true (or when play is unavailable). An empty value
		// tells it the server is one of Bedrock Edition.
		Message string
		// Icon is the path to a 64×64 PNG server icon shown in the Java
		// server list. When empty, "server-icon.png" is loaded automatically
		// if present on disk.
		Icon string
	}
}

// DefaultConfig returns the default part of config.toml of the adapter: no
// address (so clients of Java Edition are left out), online-mode auth enabled,
// a 256-byte compression threshold, all supported protocols allowed, the
// latest protocol primary, and play allowed when Address is set.
func DefaultConfig() UserConfig {
	var uc UserConfig
	uc.Java.AuthEnabled = true
	uc.Java.CompressionThreshold = defaultCompressionThreshold
	uc.Java.Protocols = []string{allProtocols}
	uc.Java.PrimaryProtocol = latestProtocol
	return uc
}

// Check adds the problems of the values of uc to p, as package
// server/config describes.
func (uc UserConfig) Check(p *config.Problems) {
	config.Address(p, "Java.Address", "tcp", uc.Java.Address)
	config.AtLeast(p, "Java.CompressionThreshold", uc.Java.CompressionThreshold, -1)
	checkJavaProtocols(p, uc.Java.Protocols, uc.Java.PrimaryProtocol)
}

// Config converts the UserConfig to a Config.
func (uc UserConfig) Config() (Config, error) {
	var problems config.Problems
	uc.Check(&problems)
	if err := problems.Err(false); err != nil {
		return Config{}, err
	}
	protocols, primary, err := parseJavaProtocols(uc.Java.Protocols, uc.Java.PrimaryProtocol)
	if err != nil {
		return Config{}, err
	}
	return Config{
		Address:              uc.Java.Address,
		AuthEnabled:          uc.Java.AuthEnabled,
		CompressionThreshold: uc.Java.CompressionThreshold,
		Protocols:            protocols,
		Primary:              primary,
		StatusOnly:           uc.Java.StatusOnly,
		Message:              uc.Java.Message,
		Icon:                 uc.Java.Icon,
	}, nil
}

// Config is the configuration of the listener of the Java Edition adapter.
type Config struct {
	// Address is the TCP address the listener listens on. An empty Address
	// is not to be listened on: the server leaves the listener out.
	Address string
	// AuthEnabled enables Mojang online-mode encryption and session
	// verification for Java Edition logins.
	AuthEnabled bool
	// CompressionThreshold sets the minimum packet payload size in bytes
	// before packets are compressed (-1 disables compression, 0 compresses all
	// packets).
	CompressionThreshold int
	// Protocols are the Java Edition protocols clients may join with, oldest
	// first. Empty defaults to versions.Configurable().
	Protocols []*versions.Protocol
	// Primary is the primary Java Edition protocol advertised when StatusOnly
	// is false. Nil defaults to versions.NewestPrimary().
	Primary *versions.Protocol
	// StatusOnly keeps the listener in status-and-redirect mode, refusing
	// logins with Message instead of admitting Java players into the world.
	StatusOnly bool
	// Message is what a client that joins in status-only mode is told. If
	// empty, it is told that the server is one of Bedrock Edition and of
	// which version.
	Message string
	// Icon is the path to a 64×64 PNG server icon. When empty,
	// "server-icon.png" is loaded automatically if present on disk.
	Icon string
}

func isKeyword(value, keyword string) bool {
	return strings.EqualFold(strings.TrimSpace(value), keyword)
}

func followsLatest(primaryName string) bool {
	return strings.TrimSpace(primaryName) == "" || isKeyword(primaryName, latestProtocol)
}

func listJavaProtocols(names []string) ([]*versions.Protocol, []error) {
	var protocols []*versions.Protocol
	var errs []error
	for _, name := range names {
		if isKeyword(name, allProtocols) {
			protocols = append(protocols, versions.Configurable()...)
			continue
		}
		p, err := versions.Parse(name)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		protocols = append(protocols, p)
	}
	slices.SortFunc(protocols, func(a, b *versions.Protocol) int { return cmp.Compare(a.Number, b.Number) })
	return slices.Compact(protocols), errs
}

func latestPrimary(protocols []*versions.Protocol, newest *versions.Protocol) *versions.Protocol {
	for _, p := range slices.Backward(protocols) {
		if p.Number <= newest.Number {
			return p
		}
	}
	return nil
}

func protocolList(ps []*versions.Protocol) string {
	s := make([]string, len(ps))
	for i, p := range ps {
		s[i] = p.Version
	}
	return strings.Join(s, ", ")
}

func parseJavaProtocols(names []string, primaryName string) ([]*versions.Protocol, *versions.Protocol, error) {
	protocols, errs := listJavaProtocols(names)
	if len(errs) > 0 {
		return nil, nil, fmt.Errorf("[Java] Protocols: %w", errs[0])
	}
	if len(names) > 0 && len(protocols) == 0 {
		return nil, nil, fmt.Errorf("[Java] Protocols: want at least one supported protocol")
	}
	if followsLatest(primaryName) {
		if len(protocols) == 0 {
			protocols = versions.Configurable()
		}
		primary := latestPrimary(protocols, versions.NewestPrimary())
		if primary == nil {
			return nil, nil, fmt.Errorf("[Java] Protocols (%s): none is a protocol this build's session speaks, which is %s at most", protocolList(protocols), versions.NewestPrimary())
		}
		return protocols, primary, nil
	}
	primary, err := versions.Parse(primaryName)
	if err != nil {
		return nil, nil, fmt.Errorf("[Java] PrimaryProtocol: %w", err)
	}
	if len(protocols) == 0 {
		protocols = []*versions.Protocol{primary}
	}
	if !slices.Contains(protocols, primary) {
		return nil, nil, fmt.Errorf("[Java] PrimaryProtocol %s must be one of Protocols (%s)", primary, protocolList(protocols))
	}
	if primary.Number > versions.NewestPrimary().Number {
		return nil, nil, fmt.Errorf("[Java] PrimaryProtocol %s needs a build whose session speaks %s: this one speaks %s", primary, primary, versions.NewestPrimary())
	}
	return protocols, primary, nil
}

func checkJavaProtocols(p *config.Problems, names []string, primaryName string) {
	protocols, errs := listJavaProtocols(names)
	for _, err := range errs {
		p.Add("Java.Protocols", err)
	}
	ok := len(errs) == 0
	if ok && len(names) > 0 && len(protocols) == 0 {
		p.Errorf("Java.Protocols", "Java.Protocols: want at least one supported protocol")
		ok = false
	}
	if followsLatest(primaryName) {
		if !ok {
			return
		}
		if len(protocols) == 0 {
			protocols = versions.Configurable()
		}
		if latestPrimary(protocols, versions.NewestPrimary()) == nil {
			p.Errorf("Java.Protocols", "Java.Protocols: none of %s is a protocol this build's session speaks, which is %s at most", protocolList(protocols), versions.NewestPrimary())
		}
		return
	}
	primary, err := versions.Parse(primaryName)
	if err != nil {
		p.Add("Java.PrimaryProtocol", err)
		return
	}
	if ok && len(protocols) > 0 && !slices.Contains(protocols, primary) {
		p.Errorf("Java.PrimaryProtocol", "Java.PrimaryProtocol = %q: want one of Java.Protocols (%s)", primaryName, protocolList(protocols))
	}
	if primary.Number > versions.NewestPrimary().Number {
		p.Errorf("Java.PrimaryProtocol", "Java.PrimaryProtocol = %q: this build's session speaks %s", primaryName, versions.NewestPrimary())
	}
}
