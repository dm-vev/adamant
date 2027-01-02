package remoteadmin

import (
	"net/netip"
	"testing"
	"time"
)

func TestLimiterIgnoresBackwardsClockStep(t *testing.T) {
	l := newLimiter(5)
	addr := netip.MustParseAddr("192.0.2.1")
	now := time.Now()

	l.fail(addr, now)
	// Stepping the clock backwards by 1 hour must not subtract tokens or lock out the address.
	l.fail(addr, now.Add(-time.Hour))
	if _, blocked := l.blocked(addr, now); blocked {
		t.Fatal("backwards clock step falsely blocked address after only 2 failures")
	}
}
