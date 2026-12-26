package builtin

import (
	"fmt"
	"runtime"
	"runtime/metrics"
	"sync"
	"time"

	"github.com/dm-vev/adamant/server/cmd"
	"github.com/dm-vev/adamant/server/world"
)

type statusCommand struct {
	admin
	srv serverAdapter
}

func newStatusCommand(srv serverAdapter) cmd.Command {
	return newCommand("status", nil, statusCommand{srv: srv})
}

func (s statusCommand) Run(_ cmd.Source, o *cmd.Output, tx *world.Tx) {
	if tx == nil || tx.World() == nil {
		o.Error("world unavailable")
		return
	}
	w := tx.World()

	start := s.srv.StartTime()
	if !start.IsZero() {
		o.Printf("Uptime: %s", time.Since(start).Round(time.Second))
	}

	o.Printf("Players: %d/%d", len(s.srv.Online()), s.srv.MaxPlayerCount())
	o.Printf("World: %s | Chunks: %d | Entities: %d", w.Name(), w.LoadedChunkCount(), w.EntityCount())

	if tps := w.TPS(); tps > 0 {
		o.Printf("TPS (avg): %.2f / 20.00", tps)
	} else {
		o.Print("TPS (avg): collecting samples...")
	}

	if cpuLoad, ready := sampleAverageCPULoad(); ready {
		o.Printf("CPU load (per core): %.2f%% across %d cores", cpuLoad, runtime.GOMAXPROCS(0))
	} else {
		o.Print("CPU load: collecting baseline, try again shortly.")
	}

	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	heapAlloc := bytesToMiB(mem.HeapAlloc)
	heapSys := bytesToMiB(mem.HeapSys)
	lastGC := "never"
	if mem.LastGC != 0 {
		lastGC = fmt.Sprintf("%s ago", time.Since(time.Unix(0, int64(mem.LastGC))).Round(time.Second))
	}
	if live, ok := readRuntimeMetric(heapLiveMetric); ok {
		o.Printf("Memory: %.2f MiB heap used, %.2f MiB of it live after the last GC / %.2f MiB reserved", heapAlloc, bytesToMiB(uint64(live)), heapSys)
	} else {
		o.Printf("Memory: %.2f MiB heap used / %.2f MiB reserved", heapAlloc, heapSys)
	}
	o.Printf("Goroutines: %d | GOMAXPROCS: %d | GC cycles: %d | Last GC: %s", runtime.NumGoroutine(), runtime.GOMAXPROCS(0), mem.NumGC, lastGC)
}

var (
	cpuSampleMu          sync.Mutex
	cpuSampleLastTime    time.Time
	cpuSampleLastTotal   float64
	cpuSampleLastIdle    float64
	cpuSampleLastUsed    float64
	cpuSampleCurrentMode cpuSampleMode
)

type cpuSampleMode int

const (
	cpuSampleModeUnknown cpuSampleMode = iota
	cpuSampleModeClasses
	cpuSampleModeLegacy
)

const (
	// heapLiveMetric is the heap the last garbage collection found
	// reachable. The heap used includes garbage that is yet to be collected,
	// which makes it up to twice as much between two collections.
	heapLiveMetric  = "/gc/heap/live:bytes"
	cpuMetricTotal  = "/cpu/classes/total:cpu-seconds"
	cpuMetricIdle   = "/cpu/classes/idle:cpu-seconds"
	cpuMetricLegacy = "/sched/cpu_seconds_total"
)

func sampleAverageCPULoad() (float64, bool) {
	total, totalOK := readRuntimeMetric(cpuMetricTotal)
	idle, idleOK := readRuntimeMetric(cpuMetricIdle)
	now := time.Now()

	cpuSampleMu.Lock()
	defer cpuSampleMu.Unlock()

	if totalOK && idleOK {
		ready := cpuSampleCurrentMode == cpuSampleModeClasses && !cpuSampleLastTime.IsZero()
		deltaTime := now.Sub(cpuSampleLastTime).Seconds()
		deltaTotal := total - cpuSampleLastTotal
		deltaIdle := idle - cpuSampleLastIdle

		cpuSampleCurrentMode = cpuSampleModeClasses
		cpuSampleLastTime = now
		cpuSampleLastTotal = total
		cpuSampleLastIdle = idle

		if !ready || deltaTime <= 0 || deltaTotal <= 0 || deltaIdle < 0 {
			return 0, false
		}

		used := deltaTotal - deltaIdle
		if used < 0 {
			used = 0
		}

		usage := (used / deltaTime / float64(runtime.GOMAXPROCS(0))) * 100
		if usage < 0 {
			usage = 0
		}
		if usage > 100 {
			usage = 100
		}
		return usage, true
	}

	used, ok := readRuntimeMetric(cpuMetricLegacy)
	if !ok {
		return 0, false
	}

	ready := cpuSampleCurrentMode == cpuSampleModeLegacy && !cpuSampleLastTime.IsZero()
	deltaTime := now.Sub(cpuSampleLastTime).Seconds()
	deltaUsed := used - cpuSampleLastUsed

	cpuSampleCurrentMode = cpuSampleModeLegacy
	cpuSampleLastTime = now
	cpuSampleLastUsed = used

	if !ready || deltaTime <= 0 || deltaUsed < 0 {
		return 0, false
	}

	usage := (deltaUsed / deltaTime / float64(runtime.GOMAXPROCS(0))) * 100
	if usage < 0 {
		usage = 0
	}
	if usage > 100 {
		usage = 100
	}
	return usage, true
}

func readRuntimeMetric(name string) (float64, bool) {
	samples := []metrics.Sample{{Name: name}}
	metrics.Read(samples)
	sample := samples[0]

	switch sample.Value.Kind() {
	case metrics.KindFloat64:
		return sample.Value.Float64(), true
	case metrics.KindUint64:
		return float64(sample.Value.Uint64()), true
	default:
		return 0, false
	}
}

func bytesToMiB(v uint64) float64 {
	return float64(v) / (1024 * 1024)
}
