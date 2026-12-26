package session

import (
	"strings"
	"time"

	"github.com/dm-vev/adamant/net/java/proto/v777"
	"github.com/dm-vev/adamant/server/world"
)

const (
	maxChatLength    = 256
	maxCommandLength = 2048
)

func (s *Session) handleChat(pk *v777.PlayC2SChatPacket, _ *world.Tx, c Controllable) error {
	if c == nil || len(pk.Message) > maxChatLength {
		return nil
	}
	if !s.chatLimit.allow(time.Now(), 5, 10) {
		return nil
	}
	c.Chat(pk.Message)
	return nil
}

func (s *Session) handleChatCommand(pk *v777.PlayC2SChatCommandPacket, _ *world.Tx, c Controllable) error {
	if c == nil || len(pk.Command) > maxCommandLength {
		return nil
	}
	if !s.cmdLimit.allow(time.Now(), 5, 10) {
		return nil
	}
	line := strings.TrimPrefix(pk.Command, "/")
	c.ExecuteCommand("/" + line)
	return nil
}

func (s *Session) handleChatCommandSigned(pk *v777.PlayC2SChatCommandSignedPacket, _ *world.Tx, c Controllable) error {
	if c == nil || len(pk.Command) > maxCommandLength {
		return nil
	}
	if !s.cmdLimit.allow(time.Now(), 5, 10) {
		return nil
	}
	line := strings.TrimPrefix(pk.Command, "/")
	c.ExecuteCommand("/" + line)
	return nil
}
