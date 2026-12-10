package javaadapter

import (
	"github.com/dm-vev/adamant/server/config"
)

// defaultCompressionThreshold is the minimum packet payload size in bytes
// before Java Edition packets are zlib-compressed by default.
const defaultCompressionThreshold = 256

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
		// StatusOnly keeps the listener in status-and-redirect mode: clients
		// see the server as Bedrock Edition and logins are disconnected with
		// Message instead of joining the game.
		StatusOnly bool
		// Message is what a client of Java Edition that joins is told when
		// StatusOnly is true (or when play is unavailable). An empty value
		// tells it the server is one of Bedrock Edition.
		Message string
	}
}

// DefaultConfig returns the default part of config.toml of the adapter: no
// address (so clients of Java Edition are left out), online-mode auth enabled,
// a 256-byte compression threshold, and play allowed when Address is set.
func DefaultConfig() UserConfig {
	var uc UserConfig
	uc.Java.AuthEnabled = true
	uc.Java.CompressionThreshold = defaultCompressionThreshold
	return uc
}

// Check adds the problems of the values of uc to p, as package
// server/config describes.
func (uc UserConfig) Check(p *config.Problems) {
	config.Address(p, "Java.Address", "tcp", uc.Java.Address)
	config.AtLeast(p, "Java.CompressionThreshold", uc.Java.CompressionThreshold, -1)
}

// Config converts the UserConfig to a Config.
func (uc UserConfig) Config() Config {
	return Config{
		Address:              uc.Java.Address,
		AuthEnabled:          uc.Java.AuthEnabled,
		CompressionThreshold: uc.Java.CompressionThreshold,
		StatusOnly:           uc.Java.StatusOnly,
		Message:              uc.Java.Message,
	}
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
	// StatusOnly keeps the listener in status-and-redirect mode, refusing
	// logins with Message instead of admitting Java players into the world.
	StatusOnly bool
	// Message is what a client that joins in status-only mode is told. If
	// empty, it is told that the server is one of Bedrock Edition and of
	// which version.
	Message string
}
