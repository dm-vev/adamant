package javaadapter

import (
	"fmt"
	"net"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/dm-vev/adamant/net/java"
	"github.com/dm-vev/adamant/protocol/java/internal/versions"
	"github.com/dm-vev/adamant/protocol/java/session"
	"github.com/dm-vev/adamant/server"
	"github.com/dm-vev/adamant/server/client"
	"github.com/dm-vev/adamant/server/logging"
)

// maxVersionName bounds the version name of the status in bytes. Java
// clients limit the whole status to 32767 characters and show the name in a
// line of the server list; the name of an odd server is cut to leave the
// message of the day its room.
const maxVersionName = 256

// bedrockVersions returns the versions of Bedrock Edition that may join a
// server whose GameVersions are primary and joinable, as the server lists
// them with the 1. of the release, such as "1.26.50–1.26.52, 1.26.60–1.26.61".
// A server that lists no joinable version names its primary.
func bedrockVersions(primary string, joinable []string) string {
	if len(joinable) == 0 {
		return primary
	}
	ranges := make([]string, len(joinable))
	for i, j := range joinable {
		ends := strings.Split(j, "–")
		for k, e := range ends {
			if strings.Count(e, ".") == 1 {
				ends[k] = "1." + e
			}
		}
		ranges[i] = strings.Join(ends, "–")
	}
	return strings.Join(ranges, ", ")
}

// versionName returns the name of the version the status shows: "Bedrock "
// and the versions that may join, cut to maxVersionName.
func versionName(primary string, joinable []string) string {
	name := "Bedrock " + bedrockVersions(primary, joinable)
	if len(name) <= maxVersionName {
		return name
	}
	name = name[:maxVersionName-len("…")]
	for !utf8.ValidString(name) {
		name = name[:len(name)-1]
	}
	return name + "…"
}

// defaultMessage returns what a client of Java Edition that joins is told when the
// Config sets none.
func defaultMessage(primary string, joinable []string) string {
	return "This server is for Minecraft: Bedrock Edition " + bedrockVersions(primary, joinable) + ". Join it with Bedrock Edition."
}

// Listener returns the listener of the adapter: a server.Listener for
// server.Config.Listeners. When StatusOnly is true, it shows the host as a
// Bedrock Edition server and disconnects Java logins with Message. Otherwise it
// accepts Java Edition logins via session.Listen for the configured Protocols.
func (c Config) Listener(conf server.Config, host server.Host) (server.Listener, error) {
	if !c.StatusOnly {
		allowed, primary := resolveProtocols(c.Protocols, c.Primary)
		allowedNumbers := make([]int32, len(allowed))
		for i, p := range allowed {
			allowedNumbers[i] = p.Number
		}
		name := versions.RangeString(allowed)
		if name == "" {
			name = primary.Range()
		}
		return session.Listen(c.Address, session.ListenConfig{
			Log:                  conf.Log,
			AuthEnabled:          c.AuthEnabled,
			CompressionThreshold: c.CompressionThreshold,
			MaxPlayers:           conf.MaxPlayers,
			MaxChunkRadius:       conf.MaxChunkRadius,
			Allower:              conf.Allower,
			Blocks:               conf.Blocks,
			Primary:              primary,
			Allowed:              allowed,
			StatusProvider: func() java.Status {
				st := host.Status()
				maxPlayers := st.MaxPlayers
				if maxPlayers == 0 {
					maxPlayers = st.PlayerCount + 1
				}
				return java.Status{
					Name:               name,
					Protocol:           primary.Number,
					SupportedProtocols: allowedNumbers,
					Description:        st.Name,
					Online:             st.PlayerCount,
					Max:                maxPlayers,
					Sample:             playerSample(host.PlayerNames()),
				}
			},
		})
	}
	jl, err := java.Listen(c.Address, func() java.Status {
		st := host.Status()
		maxPlayers := st.MaxPlayers
		if maxPlayers == 0 {
			maxPlayers = st.PlayerCount + 1
		}
		// A protocol no client speaks lists the server as one of another
		// version, which the name says.
		primary, joinable := host.GameVersions()
		return java.Status{Name: versionName(primary, joinable), Protocol: -1, Description: st.Name, Online: st.PlayerCount, Max: maxPlayers}
	})
	if err != nil {
		return nil, fmt.Errorf("listen for Java Edition: %w", err)
	}
	logging.Sub(conf.Log, logging.Network).Info("Clients of Java Edition see the server.", "addr", jl.Addr())
	l := &statusListener{jl: jl, closed: make(chan struct{})}
	go func() {
		for {
			login, err := jl.Accept()
			if err != nil {
				return
			}
			message := c.Message
			if message == "" {
				message = defaultMessage(host.GameVersions())
			}
			go func() { _ = login.Disconnect(message) }()
		}
	}()
	return l, nil
}

const maxStatusSamplePlayers = 12

func playerSample(names []string) []java.StatusPlayer {
	if len(names) == 0 || len(names) > maxStatusSamplePlayers {
		return nil
	}
	out := make([]java.StatusPlayer, len(names))
	for i, name := range names {
		out[i] = java.StatusPlayer{
			Name: name,
			ID:   java.FormatUUID(java.OfflineUUID(name)),
		}
	}
	return out
}

func resolveProtocols(protocols []*versions.Protocol, primary *versions.Protocol) ([]*versions.Protocol, *versions.Protocol) {
	if len(protocols) == 0 {
		if primary != nil {
			return []*versions.Protocol{primary}, primary
		}
		return versions.Configurable(), versions.NewestPrimary()
	}
	if primary == nil {
		if p := latestPrimary(protocols, versions.NewestPrimary()); p != nil {
			primary = p
		} else {
			primary = protocols[len(protocols)-1]
		}
	}
	return protocols, primary
}

// statusListener is the server.Listener of the adapter: a java.Listener
// whose logins are told to join with Bedrock Edition.
type statusListener struct {
	jl     *java.Listener
	once   sync.Once
	closed chan struct{}
}

// Addr returns the address the listener listens on.
func (l *statusListener) Addr() net.Addr { return l.jl.Addr() }

// Accept blocks until the listener is closed, and then returns
// net.ErrClosed: no client of Java Edition joins yet.
func (l *statusListener) Accept() (client.Join, error) {
	<-l.closed
	return nil, net.ErrClosed
}

// Close closes the listener.
func (l *statusListener) Close() error {
	l.once.Do(func() { close(l.closed) })
	return l.jl.Close()
}
