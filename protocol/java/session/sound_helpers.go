package session

import (
	"strings"

	"github.com/dm-vev/adamant/net/java/proto/v777"
	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
)

func suppressSelfInteractSound(t world.Sound) bool {
	switch so := t.(type) {
	case sound.BlockPlace:
		_, isFrame := so.Block.(block.ItemFrame)
		return !isFrame
	case sound.DoorOpen, sound.DoorClose,
		sound.TrapdoorOpen, sound.TrapdoorClose,
		sound.FenceGateOpen, sound.FenceGateClose:
		return true
	case sound.Event:
		return so.Entity == "" && (so.Name == "button.click_on" || so.Name == "button.click_off")
	default:
		return false
	}
}

func blockDoorSoundName(b world.Block, action string) string {
	name := encodedBlockBaseName(b)
	switch {
	case strings.Contains(name, "copper"):
		return "minecraft:block.copper_door." + action
	case strings.Contains(name, "iron"):
		return "minecraft:block.iron_door." + action
	case strings.Contains(name, "bamboo"):
		return "minecraft:block.bamboo_wood_door." + action
	case strings.Contains(name, "cherry"):
		return "minecraft:block.cherry_wood_door." + action
	case strings.Contains(name, "crimson") || strings.Contains(name, "warped"):
		return "minecraft:block.nether_wood_door." + action
	default:
		return "minecraft:block.wooden_door." + action
	}
}

func blockTrapdoorSoundName(b world.Block, action string) string {
	name := encodedBlockBaseName(b)
	switch {
	case strings.Contains(name, "copper"):
		return "minecraft:block.copper_trapdoor." + action
	case strings.Contains(name, "iron"):
		return "minecraft:block.iron_trapdoor." + action
	case strings.Contains(name, "bamboo"):
		return "minecraft:block.bamboo_wood_trapdoor." + action
	case strings.Contains(name, "cherry"):
		return "minecraft:block.cherry_wood_trapdoor." + action
	case strings.Contains(name, "crimson") || strings.Contains(name, "warped"):
		return "minecraft:block.nether_wood_trapdoor." + action
	default:
		return "minecraft:block.wooden_trapdoor." + action
	}
}

func blockFenceGateSoundName(b world.Block, action string) string {
	name := encodedBlockBaseName(b)
	switch {
	case strings.Contains(name, "bamboo"):
		return "minecraft:block.bamboo_wood_fence_gate." + action
	case strings.Contains(name, "cherry"):
		return "minecraft:block.cherry_wood_fence_gate." + action
	case strings.Contains(name, "crimson") || strings.Contains(name, "warped"):
		return "minecraft:block.nether_wood_fence_gate." + action
	default:
		return "minecraft:block.fence_gate." + action
	}
}

func encodedBlockBaseName(b world.Block) string {
	if b == nil {
		return ""
	}
	name, _ := b.EncodeBlock()
	return strings.TrimPrefix(name, "minecraft:")
}

func mapJavaEventSound(so sound.Event) (name string, source int32, vol, pitch float32) {
	vol, pitch = 1.0, 1.0
	if so.Name == "" {
		return "", 0, 0, 0
	}
	if so.Entity != "" {
		return mapJavaEntityEventSound(so.Entity, so.Name)
	}
	switch so.Name {
	case "button.click_on", "button.click_off":
		return mapJavaRedstoneSwitchSound(so.Block, so.Name == "button.click_on")
	default:
		return so.Name, v777.SoundSourceBlocks, vol, pitch
	}
}

func mapJavaRedstoneSwitchSound(b world.Block, on bool) (string, int32, float32, float32) {
	bname := encodedBlockBaseName(b)
	if bname == "lever" {
		pitch := float32(0.5)
		if on {
			pitch = 0.6
		}
		return "minecraft:block.lever.click", v777.SoundSourceBlocks, 0.3, pitch
	}
	suffix := "click_off"
	if on {
		suffix = "click_on"
	}
	switch {
	case strings.Contains(bname, "stone") || strings.Contains(bname, "blackstone"):
		return "minecraft:block.stone_button." + suffix, v777.SoundSourceBlocks, 0.3, 1.0
	case strings.Contains(bname, "bamboo"):
		return "minecraft:block.bamboo_wood_button." + suffix, v777.SoundSourceBlocks, 0.3, 1.0
	case strings.Contains(bname, "cherry"):
		return "minecraft:block.cherry_wood_button." + suffix, v777.SoundSourceBlocks, 0.3, 1.0
	case strings.Contains(bname, "crimson") || strings.Contains(bname, "warped"):
		return "minecraft:block.nether_wood_button." + suffix, v777.SoundSourceBlocks, 0.3, 1.0
	default:
		return "minecraft:block.wooden_button." + suffix, v777.SoundSourceBlocks, 0.3, 1.0
	}
}

func mapJavaEntityEventSound(entityType, eventName string) (string, int32, float32, float32) {
	ent := strings.TrimPrefix(entityType, "minecraft:")
	if ent == "warden" {
		switch eventName {
		case "attack":
			return "minecraft:entity.warden.attack_impact", v777.SoundSourceHostile, 1.0, 1.0
		case "sonic_charge", "sonic_boom", "roar":
			return "minecraft:entity.warden." + eventName, v777.SoundSourceHostile, 3.0, 1.0
		case "emerge", "dig", "sniff":
			return "minecraft:entity.warden." + eventName, v777.SoundSourceHostile, 5.0, 1.0
		case "agitated", "ambient", "angry", "death", "heartbeat", "hurt",
			"listening", "listening_angry", "nearby_close", "nearby_closer",
			"nearby_closest", "step", "tendril_clicks":
			return "minecraft:entity.warden." + eventName, v777.SoundSourceHostile, 1.0, 1.0
		}
	}
	if strings.Contains(eventName, ".") {
		return eventName, v777.SoundSourceNeutral, 1.0, 1.0
	}
	return "minecraft:entity." + ent + "." + eventName, v777.SoundSourceNeutral, 1.0, 1.0
}
