package builtin

import (
	"github.com/dm-vev/adamant/server/cmd"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/world"
)

type rideCommand struct {
	srv     serverAdapter
	Target  cmd.OneEntity  `cmd:"target"`
	Mount   cmd.SubCommand `cmd:"mount"`
	Vehicle cmd.OneEntity  `cmd:"vehicle"`
}

type rideTargetInfo struct {
	ok    bool
	world *world.World
	name  string
}

type rideMountResult struct {
	mounted        bool
	diffDim        bool
	invalidTarget  bool
	invalidVehicle bool
	vehicleName    string
}

func (rideCommand) RequiredLevel() cmd.Level { return cmd.LevelGameMaster }
func (c rideCommand) Run(src cmd.Source, o *cmd.Output, tx *world.Tx) {
	vehicleSel := c.Vehicle
	cmd.ForEach(src, o, tx, c.Target,
		func(rtx *world.Tx, t cmd.Target) rideTargetInfo {
			e, ok := t.(world.Entity)
			if !ok {
				return rideTargetInfo{}
			}
			var w *world.World
			if rtx != nil {
				w = rtx.World()
			}
			return rideTargetInfo{ok: true, world: w, name: entityName(e)}
		},
		func(src cmd.Source, o *cmd.Output, tx *world.Tx, rs []cmd.Result[rideTargetInfo]) {
			if len(rs) != 1 {
				o.Errort(cmd.MessageNoTargets)
				return
			}
			riderInfo := rs[0].Value
			riderHandle := rs[0].Handle
			if !riderInfo.ok || riderHandle == nil {
				o.Errort(cmd.MessageParameterInvalid, "target")
				return
			}
			cmd.ForEach(src, o, tx, vehicleSel,
				func(vtx *world.Tx, t cmd.Target) rideMountResult {
					vehicle, ok := t.(world.Entity)
					if !ok {
						return rideMountResult{invalidVehicle: true}
					}
					if vtx == nil || vtx.World() != riderInfo.world || riderHandle.World() != vtx.World() {
						return rideMountResult{diffDim: true}
					}
					rider, ok := riderHandle.Entity(vtx)
					if !ok {
						return rideMountResult{invalidTarget: true}
					}
					if !entity.MountVehicle(vtx, vehicle, rider) {
						return rideMountResult{invalidVehicle: true}
					}
					return rideMountResult{mounted: true, vehicleName: entityName(vehicle)}
				},
				func(_ cmd.Source, o *cmd.Output, _ *world.Tx, rs []cmd.Result[rideMountResult]) {
					if len(rs) != 1 {
						o.Errort(cmd.MessageNoTargets)
						return
					}
					res := rs[0].Value
					switch {
					case res.diffDim:
						o.Errorf("Can't mount entity from a different dimension")
					case res.invalidTarget:
						o.Errort(cmd.MessageParameterInvalid, "target")
					case !res.mounted || res.invalidVehicle:
						o.Errort(cmd.MessageParameterInvalid, "vehicle")
					default:
						o.Printf("%s is now riding %s.", riderInfo.name, res.vehicleName)
					}
				},
			)
		},
	)
}

type dismountCommand struct {
	srv      serverAdapter
	Target   cmd.OneEntity  `cmd:"target"`
	Dismount cmd.SubCommand `cmd:"dismount"`
}

type dismountResult struct {
	ok   bool
	name string
}

func (dismountCommand) RequiredLevel() cmd.Level { return cmd.LevelGameMaster }
func (c dismountCommand) Run(src cmd.Source, o *cmd.Output, tx *world.Tx) {
	cmd.ForEach(src, o, tx, c.Target,
		func(rtx *world.Tx, t cmd.Target) dismountResult {
			rider, ok := t.(world.Entity)
			if !ok || !entity.DismountRider(rider, rtx) {
				return dismountResult{}
			}
			return dismountResult{ok: true, name: entityName(rider)}
		},
		func(_ cmd.Source, o *cmd.Output, _ *world.Tx, rs []cmd.Result[dismountResult]) {
			if len(rs) != 1 {
				o.Errort(cmd.MessageNoTargets)
				return
			}
			if !rs[0].Value.ok {
				o.Errort(cmd.MessageParameterInvalid, "target")
				return
			}
			o.Printf("%s dismounted.", rs[0].Value.name)
		},
	)
}

func entityName(e world.Entity) string {
	if n, ok := e.(interface{ Name() string }); ok {
		return n.Name()
	}
	return "Entity"
}
