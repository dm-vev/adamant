package server

import (
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestRoleRequestLimiterRateAndAuditThrottle(t *testing.T) {
	var lim roleRequestLimiter
	id := uuid.New()
	now := time.Now()

	allowed := 0
	for range 10 {
		if lim.allow(id, now) {
			allowed++
		}
	}
	if allowed != int(roleRequestBurst) {
		t.Fatalf("burst allowed = %d, want %d", allowed, int(roleRequestBurst))
	}
	if lim.allow(id, now) {
		t.Fatal("request past burst was allowed")
	}
	if !lim.allow(id, now.Add(time.Second)) {
		t.Fatal("request after 1s refill was denied")
	}

	if !lim.allowDeniedAudit(id, now) {
		t.Fatal("first denied audit was throttled")
	}
	if lim.allowDeniedAudit(id, now.Add(time.Second)) {
		t.Fatal("second denied audit within throttle window was allowed")
	}
	if !lim.allowDeniedAudit(id, now.Add(roleDeniedAuditInterval)) {
		t.Fatal("denied audit after throttle window was denied")
	}
}

func TestRecoverGoroutineCatchesPanic(t *testing.T) {
	var srv Server
	func() {
		defer srv.recoverGoroutine("test")
		panic("boom")
	}()
}
