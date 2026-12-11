package v2259

import (
	"testing"

	"github.com/sandertv/gophertunnel/minecraft/protocol"
)

// TestGophertunnelSpeaks2259 checks the module pins a gophertunnel that
// speaks protocol 2259.
func TestGophertunnelSpeaks2259(t *testing.T) {
	if protocol.CurrentProtocol != 2259 || protocol.CurrentVersion != "1.26.70" {
		t.Fatalf("gophertunnel speaks %d (%s), not 2259", protocol.CurrentProtocol, protocol.CurrentVersion)
	}
}
