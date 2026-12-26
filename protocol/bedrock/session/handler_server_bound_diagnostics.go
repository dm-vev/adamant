package session

import (
	"math"

	"github.com/dm-vev/adamant/net/bedrock/proto"
	mc "github.com/dm-vev/adamant/net/bedrock/proto/v2259"
	"github.com/dm-vev/adamant/server/world"
)

// ServerBoundDiagnosticsHandler handles diagnostic updates from the client.
type ServerBoundDiagnosticsHandler struct{}

// Handle ...
func (h *ServerBoundDiagnosticsHandler) Handle(p proto.Packet, _ *Session, _ *world.Tx, c Controllable) error {
	pk := p.(*mc.ServerBoundDiagnosticsPacket)
	c.UpdateDiagnostics(Diagnostics{
		AverageFramesPerSecond:        finiteFloat64(pk.AverageFramesPerSecond),
		AverageServerSimTickTime:      finiteFloat64(pk.AverageServerSimTickTime),
		AverageClientSimTickTime:      finiteFloat64(pk.AverageClientSimTickTime),
		AverageBeginFrameTime:         finiteFloat64(pk.AverageBeginFrameTime),
		AverageInputTime:              finiteFloat64(pk.AverageInputTime),
		AverageRenderTime:             finiteFloat64(pk.AverageRenderTime),
		AverageEndFrameTime:           finiteFloat64(pk.AverageEndFrameTime),
		AverageRemainderTimePercent:   clampDiagnosticPercent(pk.AverageRemainderTimePercent),
		AverageUnaccountedTimePercent: clampDiagnosticPercent(pk.AverageUnaccountedTimePercent),
	})
	return nil
}

func finiteFloat64(v float32) float64 {
	f := float64(v)
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return 0
	}
	return f
}

func clampDiagnosticPercent(v float32) float64 {
	f := finiteFloat64(v)
	if f < 0 {
		return 0
	}
	if f > 100 {
		return 100
	}
	return f
}
