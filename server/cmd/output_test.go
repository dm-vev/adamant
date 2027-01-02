package cmd

import (
	"fmt"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/dm-vev/adamant/server/world"
)

func TestOutputConcurrentWrites(t *testing.T) {
	out := &Output{}
	var wg sync.WaitGroup
	for i := range 16 {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			for j := range 20 {
				out.Printf("msg %d-%d", i, j)
				out.Errorf("err %d-%d", i, j)
				out.SetResult(i*20 + j)
				_ = out.MessageCount()
				_ = out.ErrorCount()
				_ = out.Messages()
				_ = out.Errors()
				_ = out.Result()
				_ = out.Success()
			}
		}(i)
	}
	wg.Wait()
	if out.MessageCount() != 16*20 || out.ErrorCount() != 16*20 {
		t.Fatalf("counts = %d/%d, want %d/%d", out.MessageCount(), out.ErrorCount(), 16*20, 16*20)
	}
	cp := out.WithoutMessages()
	if cp.MessageCount() != 0 || cp.ErrorCount() != 16*20 {
		t.Fatalf("WithoutMessages counts = %d/%d", cp.MessageCount(), cp.ErrorCount())
	}
	_ = fmt.Sprint(cp.Messages())
}

func TestOutputSuppressEmptyReleaseAndFinishExecute(t *testing.T) {
	t.Run("release_last_sees_suppress_after_finishExecute", func(t *testing.T) {
		var delivered *Output
		var calls int
		var obsCalls int
		src := outputSource{out: &Output{}}
		o := &Output{inExecute: true}
		o.acquire(src)
		// Replace later to observe exact nil vs non-nil delivery.
		o.hold.later = func(_ *world.Tx, out *Output) {
			calls++
			delivered = out
		}
		if !o.finishExecute(nil, func(Source) { obsCalls++ }) {
			t.Fatal("finishExecute returned false for held output")
		}
		o.SuppressEmpty()
		o.release(nil, src)
		if calls != 1 || delivered != nil || obsCalls != 1 {
			t.Fatalf("calls=%d delivered=%v obsCalls=%d, want 1/nil/1", calls, delivered, obsCalls)
		}
	})

	t.Run("release_last_delivers_when_result_set_after_suppress", func(t *testing.T) {
		var delivered *Output
		var calls int
		src := outputSource{out: &Output{}}
		o := &Output{inExecute: true}
		o.acquire(src)
		o.hold.later = func(_ *world.Tx, out *Output) {
			calls++
			delivered = out
		}
		if !o.finishExecute(nil, nil) {
			t.Fatal("finishExecute returned false for held output")
		}
		o.SuppressEmpty()
		o.SetResult(9)
		o.release(nil, src)
		if calls != 1 || delivered == nil || delivered.Result() != 9 {
			t.Fatalf("calls=%d delivered=%v, want 1 with result 9", calls, delivered)
		}
	})

	t.Run("finishExecute_last_sees_suppress_set_before_release", func(t *testing.T) {
		var delivered *Output
		var calls int
		var obsCalls int
		src := outputSource{out: &Output{}}
		o := &Output{inExecute: true}
		o.acquire(src)
		o.hold.later = func(_ *world.Tx, out *Output) {
			calls++
			delivered = out
		}
		o.SuppressEmpty()
		o.release(nil, src)
		if !o.finishExecute(nil, func(Source) { obsCalls++ }) {
			t.Fatal("finishExecute returned false for held output")
		}
		if calls != 1 || delivered != nil || obsCalls != 1 {
			t.Fatalf("calls=%d delivered=%v obsCalls=%d, want 1/nil/1", calls, delivered, obsCalls)
		}
	})

	t.Run("concurrent_release_finishExecute_suppress_race", func(t *testing.T) {
		for range 200 {
			src := outputSource{out: &Output{}}
			var calls atomic.Int32
			var gotNonNil atomic.Bool
			o := &Output{inExecute: true}
			o.acquire(src)
			o.hold.later = func(_ *world.Tx, out *Output) {
				calls.Add(1)
				if out != nil {
					gotNonNil.Store(true)
				}
			}

			var wg sync.WaitGroup
			wg.Add(2)
			go func() {
				defer wg.Done()
				o.SuppressEmpty()
				o.release(nil, src)
			}()
			go func() {
				defer wg.Done()
				o.finishExecute(nil, func(Source) {})
			}()
			wg.Wait()

			if calls.Load() != 1 {
				t.Fatalf("later called %d times, want 1", calls.Load())
			}
			if gotNonNil.Load() {
				t.Fatal("expected suppressed empty output (nil), got non-nil output")
			}
		}
	})

	t.Run("concurrent_error_not_suppressed_race", func(t *testing.T) {
		for range 200 {
			src := outputSource{out: &Output{}}
			var calls atomic.Int32
			var gotErr atomic.Bool
			o := &Output{inExecute: true}
			o.acquire(src)
			o.hold.later = func(_ *world.Tx, out *Output) {
				calls.Add(1)
				if out != nil && out.ErrorCount() == 1 {
					gotErr.Store(true)
				}
			}

			var wg sync.WaitGroup
			wg.Add(2)
			go func() {
				defer wg.Done()
				o.SuppressEmpty()
				o.Errorf("boom")
				o.release(nil, src)
			}()
			go func() {
				defer wg.Done()
				o.finishExecute(nil, nil)
			}()
			wg.Wait()

			if calls.Load() != 1 || !gotErr.Load() {
				t.Fatalf("calls=%d gotErr=%v, want 1/true", calls.Load(), gotErr.Load())
			}
		}
	})
}
