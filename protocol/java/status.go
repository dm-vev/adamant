package javaadapter

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"image/png"
	"log/slog"
	"net"
	"os"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/dm-vev/adamant/net/java"
	"github.com/dm-vev/adamant/protocol/java/internal/versions"
	"github.com/dm-vev/adamant/protocol/java/session"
	"github.com/dm-vev/adamant/server"
	"github.com/dm-vev/adamant/server/client"
	"github.com/dm-vev/adamant/server/logging"
)

// maxStatusChars is the maximum length of the Java status JSON string.
const maxStatusChars = 32767

// maxFaviconLen reserves room inside maxStatusChars for version, players, and MOTD.
const maxFaviconLen = maxStatusChars - 2048

const defaultIconPath = "server-icon.png"

// loadFavicon reads, validates (PNG format and exact 64×64 dimensions), and
// base64-encodes a Java server-list icon as a data URI. When path is empty,
// "server-icon.png" is tried silently if present on disk.
func loadFavicon(path string, log *slog.Logger) string {
	explicit := path != ""
	if !explicit {
		path = defaultIconPath
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if explicit && log != nil {
			log.Warn("Java server icon could not be read", "path", path, "err", err)
		} else if !explicit && !errors.Is(err, os.ErrNotExist) && log != nil {
			log.Warn("Java server icon could not be read", "path", path, "err", err)
		}
		return ""
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		if log != nil {
			log.Warn("Java server icon is not a valid PNG", "path", path, "err", err)
		}
		return ""
	}
	if cfg.Width != 64 || cfg.Height != 64 {
		if log != nil {
			log.Warn("Java server icon must be exactly 64×64 pixels", "path", path, "width", cfg.Width, "height", cfg.Height)
		}
		return ""
	}
	uri := "data:image/png;base64," + base64.StdEncoding.EncodeToString(raw)
	if len(uri) > maxFaviconLen {
		if log != nil {
			log.Warn("Java server icon exceeds status JSON size limit", "path", path, "len", len(uri), "max", maxFaviconLen)
		}
		return ""
	}
	return uri
}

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

const maxConcurrentStatusLogins = 64

// Listener returns the listener of the adapter: a server.Listener for
// server.Config.Listeners. When StatusOnly is true, it shows the host as a
// Bedrock Edition server and disconnects Java logins with Message. Otherwise it
// accepts Java Edition logins via session.Listen for the configured Protocols.
func (c Config) Listener(conf server.Config, host server.Host) (server.Listener, error) {
	favicon := loadFavicon(c.Icon, logging.Sub(conf.Log, logging.Network))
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
					Favicon:            favicon,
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
		return java.Status{Name: versionName(primary, joinable), Protocol: -1, Description: st.Name, Online: st.PlayerCount, Max: maxPlayers, Favicon: favicon}
	})
	if err != nil {
		return nil, fmt.Errorf("listen for Java Edition: %w", err)
	}
	logging.Sub(conf.Log, logging.Network).Info("Clients of Java Edition see the server.", "addr", jl.Addr())
	l := &statusListener{jl: jl, closed: make(chan struct{})}
	log := logging.Sub(conf.Log, logging.Network)
	go c.runStatusAcceptLoop(jl, l, host, log)
	return l, nil
}

func (c Config) runStatusAcceptLoop(jl *java.Listener, l *statusListener, host server.Host, log *slog.Logger) {
	defer func() {
		if r := recover(); r != nil {
			log.Error("Java status accept loop panicked", "panic", r)
			_ = l.Close()
		}
	}()
	sem := make(chan struct{}, maxConcurrentStatusLogins)
	for {
		login, err := jl.Accept()
		if err != nil {
			return
		}
		select {
		case sem <- struct{}{}:
		default:
			_ = login.Conn.Close()
			continue
		}
		message := c.Message
		if message == "" {
			message = defaultMessage(host.GameVersions())
		}
		go func() {
			defer func() {
				if r := recover(); r != nil {
					log.Error("Java status disconnect panicked", "panic", r)
					_ = login.Conn.Close()
				}
				<-sem
			}()
			_ = login.Conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
			_ = login.Disconnect(message)
		}()
	}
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
