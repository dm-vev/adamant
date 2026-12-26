package schedule

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dm-vev/adamant/server/world"
)

func TestNewTaskConcurrentCancelNoRace(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	defer w.Close()
	var wg sync.WaitGroup
	for range 50 {
		wg.Add(2)
		var task *Task
		ch := make(chan *Task, 1)
		go func() {
			defer wg.Done()
			task = After(nil, w, 1, func(*world.Tx) {})
			ch <- task
		}()
		go func() {
			defer wg.Done()
			t := <-ch
			t.Cancel()
		}()
		wg.Wait()
		if !task.Cancelled() {
			t.Fatal("expected task cancelled")
		}
	}
}

func TestAsyncPanicSuppressesLateThen(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	defer w.Close()

	task := Async(nil, func(context.Context) (int, error) {
		panic("boom")
	})
	deadline := time.Now().Add(2 * time.Second)
	for {
		task.mu.Lock()
		done := task.done
		task.mu.Unlock()
		if done {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for panicking async task")
		}
		time.Sleep(time.Millisecond)
	}
	var fired atomic.Bool
	task.Then(func(int, error) { fired.Store(true) })
	task.ThenWorld(w, func(*world.Tx, int, error) { fired.Store(true) })
	if fired.Load() {
		t.Fatal("late Then/ThenWorld fired after async panic")
	}
}
