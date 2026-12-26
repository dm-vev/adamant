package schedule

import (
	"sync"
	"testing"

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
