package world

import (
	"math"
	"time"
)

const (
	tpsSampleSize       = 20
	tpsWarningThreshold = 19.0
	// overloadedThreshold and overloadWarningInterval are Java's
	// MinecraftServer OVERLOADED_THRESHOLD_NANOS and
	// OVERLOADED_WARNING_INTERVAL_NANOS.
	overloadedThreshold     = time.Second
	overloadWarningInterval = 10 * time.Second
)

// tickLoop starts ticking the World 20 times every second, updating all
// entities, blocks and other features such as the time and weather of the
// world, as required. Like Java's MinecraftServer.runServer, ticks keep a
// fixed schedule: each is due one interval after the one before, however
// long ticking took, and ticks that fell behind run back to back until the
// world caught up.
func (t ticker) tickLoop(w *World) {
	next := time.Now().Add(t.interval)
	tc := time.NewTimer(t.interval)
	defer tc.Stop()
	lastTick := time.Now()
	var (
		durationSum         time.Duration
		ticksCount          int
		warned              bool
		lastOverloadWarning time.Time
	)
	for {
		select {
		case <-tc.C:
			tickStart := time.Now()
			duration := tickStart.Sub(lastTick)
			lastTick = tickStart
			if duration > 0 {
				durationSum += duration
				ticksCount++
				if ticksCount >= tpsSampleSize {
					avg := durationSum / time.Duration(ticksCount)
					if avg > 0 {
						tps := 1.0 / avg.Seconds()
						w.tps.Store(math.Float64bits(tps))
						if tps < tpsWarningThreshold {
							if !warned {
								w.log.Warn("TPS dropped below threshold.", "tps", tps)
								warned = true
							}
						} else if warned {
							warned = false
						}
					} else {
						w.tps.Store(math.Float64bits(0))
					}
					durationSum = 0
					ticksCount = 0
				}
			}
			// next is when this tick was due. Like Java, a world more than a
			// second and twenty ticks behind skips the ticks it missed, at
			// most once per overload warning, then schedules the next tick.
			sprinting := w.sprintTicks.Load() > 0
			interval := t.interval
			if rate := w.TickRate(); rate > 0 {
				interval = time.Duration(float64(time.Second) / rate)
			}
			if sprinting {
				next, lastOverloadWarning = tickStart, tickStart
				interval = time.Millisecond
			} else if behind := tickStart.Sub(next); behind > overloadedThreshold+20*interval && next.Sub(lastOverloadWarning) >= overloadWarningInterval+100*interval {
				ticks := behind / interval
				w.log.Warn("Can't keep up! Is the server overloaded?", "behind", behind.Round(time.Millisecond), "ticks", int64(ticks))
				w.stats.TicksSkipped.Add(uint64(ticks))
				next = next.Add(ticks * interval)
				lastOverloadWarning = next
			}
			next = next.Add(interval)
			// The tick runs once the transactions before it ran: the
			// watchdog counts from now, so that an owner stuck in one of
			// them is reported as well.
			w.tickStarted.Store(time.Now().UnixNano())
			<-w.execTick(t.tick)
			w.tickStarted.Store(0)
			w.tickEnded.Store(time.Now().UnixNano())
			tc.Reset(time.Until(next))
		case <-w.closing:
			// World is being closed: Stop ticking and get rid of a task.
			w.running.Done()
			return
		}
	}
}

// tickClock is what a tick reads of the settings of its world once
// advanceClock advanced them.
type tickClock struct {
	tick          int64
	time          int
	rain, thunder bool
	timeCycle     bool
	tryAdvanceDay bool
}

// advanceClock advances the tick, the time, the weather, the border and the
// sleep of w, under the lock of its settings, and returns what the rest of
// the tick reads of them. It returns false, changing nothing, for an idle
// tick of a world that has ticked before. A panic releases the lock, so that
// the world failing for it can still be closed and saved.
func (ticker) advanceClock(w *World, idle, runStep bool) (c tickClock, ok bool) {
	w.set.Lock()
	defer w.set.Unlock()
	if idle && w.set.CurrentTick != 0 {
		return c, false
	}
	if h := w.testClockHook; h != nil {
		h()
	}
	if w.advance {
		w.set.CurrentTick++
		if w.set.TimeCycle {
			w.set.Time++
		}
		if w.set.WeatherCycle {
			w.advanceWeather()
		}
	} else {
		w.tick++
	}
	w.currentTick.Store(w.currentTickLocked())
	if runStep {
		w.stepTicks.Add(-1)
	}
	w.border.tick()
	c = tickClock{tick: w.currentTickLocked(), time: int(w.set.Time), rain: w.set.Raining, thunder: w.set.Thundering && w.set.Raining, timeCycle: w.set.TimeCycle}
	if w.set.RequiredSleepTicks > 0 {
		w.set.RequiredSleepTicks--
		c.tryAdvanceDay = w.set.RequiredSleepTicks <= 0
	}
	return c, true
}
