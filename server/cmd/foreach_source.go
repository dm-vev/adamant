package cmd

import (
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// sourceRef snapshots a command Source across transaction boundaries without
// retaining a world.Entity pointer.
type sourceRef struct {
	ctx          *ExecutionContext
	execHandle   *world.EntityHandle
	base         Source
	handle       *world.EntityHandle
	name         string
	level        Level
	pos          mgl64.Vec3
	interceptors []func(*Output)
}

func captureSource(src Source) sourceRef {
	var ref sourceRef
	if src == nil {
		return ref
	}
	ref.pos = src.Position()
	ref.level = SourceLevel(src)
	if ec, ok := ExecutionContextOf(src); ok {
		ref.execHandle = ec.EntityHandle()
		ec.Executor = nil
		ec.ExecutorHandle = ref.execHandle
		ref.ctx = &ec
	}
	inner := src
	for {
		cs, ok := inner.(ContextSource)
		if !ok {
			break
		}
		inner = cs.Source
	}
	base := inner
	for {
		if _, ok := base.(world.Entity); ok {
			break
		}
		if ic, ok := base.(interface{ OnCommandOutput(*Output) }); ok {
			ref.interceptors = append(ref.interceptors, ic.OnCommandOutput)
		}
		w, ok := base.(Wrapper)
		if !ok {
			break
		}
		base = w.Unwrap()
	}
	if e, ok := base.(world.Entity); ok {
		ref.handle = e.H()
		ref.name = targetDisplayName(base)
		ref.pos = base.Position()
		return ref
	}
	ref.interceptors = nil
	ref.base = inner
	return ref
}

func (r sourceRef) resolve(tx *world.Tx) Source {
	var base Source
	if r.handle != nil {
		if e, ok := handleEntityInTx(r.handle, tx); ok {
			if s, ok := e.(Source); ok {
				base = s
			}
		}
		if base == nil {
			base = standInSource{
				handle: r.handle,
				name:   r.name,
				level:  r.level,
				pos:    r.pos,
			}
		}
		if len(r.interceptors) > 0 {
			base = interceptingSource{Source: base, interceptors: r.interceptors}
		}
	} else {
		base = r.base
	}
	if r.ctx == nil {
		return base
	}
	ec := *r.ctx
	ec.ExecutorHandle = r.execHandle
	if e, ok := handleEntityInTx(r.execHandle, tx); ok {
		ec.Executor = e
	} else {
		ec.Executor = nil
	}
	return WithContext(base, ec)
}

// interceptingSource replays wrapper output interceptors (such as
// storeSource) that were preserved across sourceRef capture and resolution.
type interceptingSource struct {
	Source
	interceptors []func(*Output)
}

func (s interceptingSource) Unwrap() Source { return s.Source }

func (s interceptingSource) OnCommandOutput(o *Output) {
	for _, ic := range s.interceptors {
		ic(o)
	}
}

func (s interceptingSource) SendCommandOutput(o *Output) {
	s.OnCommandOutput(o)
	s.Source.SendCommandOutput(o)
}

// standInSource stands in for an entity source that moved worlds or left the
// server before an asynchronous command's then callback ran.
type standInSource struct {
	handle *world.EntityHandle
	name   string
	level  Level
	pos    mgl64.Vec3
}

func (s standInSource) Name() string                      { return s.name }
func (s standInSource) Position() mgl64.Vec3              { return s.pos }
func (s standInSource) PermissionLevel() Level            { return s.level }
func (s standInSource) EntityHandle() *world.EntityHandle { return s.handle }

func (s standInSource) SendCommandOutput(o *Output) {
	if s.handle == nil {
		return
	}
	s.handle.Do(func(_ *world.Tx, e world.Entity) {
		if src, ok := e.(Source); ok {
			src.SendCommandOutput(o)
		}
	})
}
