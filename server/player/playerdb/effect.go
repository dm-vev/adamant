package playerdb

import "github.com/dm-vev/adamant/server/entity/effect"

func effectsToData(effects []effect.Effect) []jsonEffect {
	data := make([]jsonEffect, 0, len(effects))
	for _, eff := range effects {
		id, ok := effect.ID(eff.Type())
		if !ok {
			continue
		}
		data = append(data, jsonEffect{
			ID:              id,
			Duration:        eff.Duration(),
			Level:           eff.Level(),
			Ambient:         eff.Ambient(),
			ParticlesHidden: eff.ParticlesHidden(),
			Infinite:        eff.Infinite(),
		})
	}
	return data
}

func dataToEffects(data []jsonEffect) []effect.Effect {
	effects := make([]effect.Effect, 0, len(data))
	for _, d := range data {
		e, ok := effect.ByID(d.ID)
		if !ok {
			continue
		}
		var effInst effect.Effect
		switch eff := e.(type) {
		case effect.LastingType:
			switch {
			case d.Ambient:
				effInst = effect.NewAmbient(eff, d.Level, d.Duration)
			case d.Infinite:
				effInst = effect.NewInfinite(eff, d.Level)
			default:
				effInst = effect.New(eff, d.Level, d.Duration)
			}

			if d.ParticlesHidden {
				effInst = effInst.WithoutParticles()
			}
		default:
			effInst = effect.NewInstant(eff, d.Level)
		}
		effects = append(effects, effInst)
	}
	return effects
}
