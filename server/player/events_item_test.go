package player

import (
	"testing"

	"github.com/dm-vev/adamant/server/event"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
)

type pickupHandler struct {
	NopHandler
	cancel bool
}

func (h pickupHandler) HandleItemPickup(ctx *Context, s *item.Stack) {
	*s = s.Grow(-1)
	if h.cancel {
		ctx.Cancel()
	}
}

func TestItemPickupEventPropagation(t *testing.T) {
	withItemUsePlayer(t, Config{}, func(tx *world.Tx, p *Player) {
		normal, monitors := 0, 0
		event.On(p.Events(), event.PriorityNormal, func(e *ItemPickupEvent) {
			normal++
			if e.Item.Count() != 3 {
				t.Errorf("handler edit was lost: count=%d", e.Item.Count())
			}
			e.Item = e.Item.Grow(-1)
		})
		event.On(tx.Events(), event.PriorityNormal, func(e *ItemPickupEvent) {
			normal++
			if e.Item.Count() != 2 {
				t.Errorf("player bus edit was lost: count=%d", e.Item.Count())
			}
			e.Item = e.Item.Grow(-1)
		})
		event.On(tx.Events(), event.PriorityMonitor, func(e *ItemPickupEvent) {
			if e.Cancelled() {
				monitors++
			}
		})
		s := item.NewStack(item.Apple{}, 4)
		p.Handle(pickupHandler{cancel: true})
		if n, ok := p.Collect(s); ok || n != 0 || normal != 0 || monitors != 1 {
			t.Errorf("cancelled pickup added=%d ok=%v normal=%d cancelled monitors=%d", n, ok, normal, monitors)
		}
		p.Handle(pickupHandler{})
		if n, ok := p.Collect(s); !ok || n != 1 || normal != 2 {
			t.Errorf("edited pickup added=%d ok=%v normal=%d", n, ok, normal)
		}
	})
}

func TestItemEventsWithoutBuses(t *testing.T) {
	p := &Player{playerData: &playerData{}}
	p.Handle(nil)
	ev := &ItemPickupEvent{Player: p}
	ev.Cancel()
	if emitPlayerEvent(nil, nil, ev) || emitPlayerEvent[ItemPickupEvent](nil, nil, nil) {
		t.Error("nil buses accepted a cancelled or nil event")
	}
	stack := item.NewStack(item.Apple{}, 1)
	allocs := testing.AllocsPerRun(100, func() {
		s := stack
		p.dispatchItemPickupEvent(&s)
		p.dispatchItemUseEvent(s)
		p.dispatchHeldSlotChangeEvent(0, 1)
	})
	if allocs != 0 || p.eventBus() != nil {
		t.Errorf("no listeners: allocs=%v bus=%v", allocs, p.eventBus())
	}
}
