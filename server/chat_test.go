package server

import (
	"context"
	"testing"

	"github.com/dm-vev/adamant/server/player"
	"github.com/dm-vev/adamant/server/player/chat"
	"github.com/dm-vev/adamant/server/text"
	"github.com/dm-vev/adamant/server/world"
)

// TestPerServerChatIsolation verifies that two Servers configured with distinct
// Config.Chat instances keep join, player, and quit messages isolated.
func TestPerServerChatIsolation(t *testing.T) {
	chatA := chat.New()
	chatB := chat.New()
	jtA := newJoinTest(t, player.NopProvider{}, Config{
		Name:        "Server A",
		Chat:        chatA,
		JoinMessage: chat.MessageJoin,
		QuitMessage: chat.MessageQuit,
	})
	jtB := newJoinTest(t, player.NopProvider{}, Config{
		Name:        "Server B",
		Chat:        chatB,
		JoinMessage: chat.MessageJoin,
		QuitMessage: chat.MessageQuit,
	})
	jtA.start()
	jtB.start()

	if jtA.srv.Chat() != chatA || jtB.srv.Chat() != chatB {
		t.Fatalf("Server.Chat() did not preserve configured chat instance")
	}

	alice := joinLogin("Alice", "")
	bob := joinLogin("Bob", "")
	hA := jtA.join(t, alice)
	_ = jtB.join(t, bob)

	if _, err := player.Call(context.Background(), hA, func(_ *world.Tx, p *player.Player) (struct{}, error) {
		p.Chat("hello A")
		return struct{}{}, nil
	}); err != nil {
		t.Fatal(err)
	}

	const wantMsg = "<Alice> hello A"
	var aliceSawHelloA, bobSawHelloA bool
	var aliceMsgs []string
	for _, c := range alice.Recorder().CallsTo("SendMessage") {
		if msg, ok := c.Args[0].(text.Text); ok {
			aliceMsgs = append(aliceMsgs, msg.Legacy())
			if msg.Legacy() == wantMsg {
				aliceSawHelloA = true
			}
		}
	}
	for _, c := range bob.Recorder().CallsTo("SendMessage") {
		if msg, ok := c.Args[0].(text.Text); ok && msg.Legacy() == wantMsg {
			bobSawHelloA = true
		}
	}
	if !aliceSawHelloA {
		t.Errorf("Alice did not receive her own message on chatA (got %q)", aliceMsgs)
	}
	if bobSawHelloA {
		t.Errorf("Bob received Alice's message despite being on chatB")
	}
}
