package codec

import "github.com/dm-vev/adamant/net/java/proto/v777"

var particleMap775 = map[int32]int32{
	1:   1,   // block
	2:   2,   // block_marker
	8:   15,  // dragon_breath
	14:  21,  // dust
	15:  22,  // dust_color_transition
	16:  23,  // effect
	21:  28,  // entity_effect
	29:  36,  // falling_dust
	36:  46,  // tinted_leaves
	38:  48,  // sculk_charge
	42:  52,  // flash
	46:  56,  // instant_effect
	47:  57,  // item
	48:  58,  // vibration
	49:  59,  // trail
	105: 115, // shriek
	111: 121, // dust_pillar
	115: 125, // block_crumble
}

var particleMap776 = map[int32]int32{
	1:   1,   // block
	2:   2,   // block_marker
	7:   7,   // geyser
	8:   8,   // geyser_base
	9:   9,   // geyser_poof
	10:  10,  // geyser_plume
	15:  15,  // dragon_breath
	21:  21,  // dust
	22:  22,  // dust_color_transition
	23:  23,  // effect
	28:  28,  // entity_effect
	36:  36,  // falling_dust
	43:  46,  // tinted_leaves
	45:  48,  // sculk_charge
	49:  52,  // flash
	53:  56,  // instant_effect
	54:  57,  // item
	55:  58,  // vibration
	56:  59,  // trail
	112: 115, // shriek
	118: 121, // dust_pillar
	122: 125, // block_crumble
}

func wireID777(state State, id int32) (int32, bool) {
	switch state {
	case StateLogin:
		return id, id >= 0 && id <= v777.LoginS2CCookieReq
	case StateConfig:
		return id, id >= 0 && id <= v777.ConfigS2CCodeOfConduct
	case StatePlay:
		return id, id >= 0 && id <= v777.PlayS2CShowDialog
	default:
		return 0, false
	}
}

func wireID775776(state State, id int32) (int32, bool) {
	switch state {
	case StateLogin:
		return id, id >= 0 && id <= v777.LoginS2CCookieReq
	case StateConfig:
		return configWireID775776(id)
	case StatePlay:
		return playWireID775776(id)
	default:
		return 0, false
	}
}

func configWireID775776(id int32) (int32, bool) {
	switch {
	case id < 0 || id > v777.ConfigS2CCodeOfConduct:
		return 0, false
	case id < v777.ConfigS2CPostEffects:
		return id, true
	case id == v777.ConfigS2CPostEffects:
		return 0, false
	default:
		return id - 1, true
	}
}

func playWireID775776(id int32) (int32, bool) {
	switch {
	case id < 0 || id > v777.PlayS2CShowDialog:
		return 0, false
	case id < v777.PlayS2CAddTransientBlock:
		return id, true
	case id == v777.PlayS2CAddTransientBlock:
		return 0, false
	case id < v777.PlayS2CPostEffects:
		return id - 1, true
	case id == v777.PlayS2CPostEffects:
		return 0, false
	case id < v777.PlayS2CSwingAnimation:
		return id - 2, true
	case id == v777.PlayS2CSwingAnimation:
		return v777.PlayS2CAnimate, true
	default:
		return id - 3, true
	}
}

func canonicalPlayC2SID775776(wireID int32) int32 {
	switch {
	case wireID >= v777.PlayC2SPunch && wireID <= 0x3D:
		return wireID + 1
	case wireID == 0x3E:
		return v777.PlayC2SSpectatorAction
	case wireID == 0x3F:
		return v777.PlayC2SPunch
	default:
		return wireID
	}
}

func mapComponent775776(id int32) int32 {
	if id < 40 {
		return id
	}
	switch id {
	case 42:
		return v777.ComponentStoredEnchantments
	case 44:
		return v777.ComponentDyedColor
	case 46:
		return v777.ComponentMapID
	case 49:
		return v777.ComponentChargedProjectiles
	case 50:
		return v777.ComponentBundleContents
	case 51:
		return v777.ComponentPotionContents
	case 54:
		return v777.ComponentWritableBookContent
	case 55:
		return v777.ComponentWrittenBookContent
	default:
		return -1
	}
}

func particleMapper(proto int32) func(int32) int32 {
	m := particleMap776
	if proto == 775 {
		m = particleMap775
	}
	return func(id int32) int32 {
		return m[id]
	}
}
