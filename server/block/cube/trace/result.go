package trace

import (
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
	"iter"
	"math"
)

// Result represents the result of a ray trace collision with a bounding box.
type Result interface {
	// BBox returns the bounding box collided with.
	BBox() cube.BBox
	// Position returns where the ray first collided with the bounding box.
	Position() mgl64.Vec3
	// Face returns the face of the bounding box that was collided on.
	Face() cube.Face
}

type EntityFilter func(iter.Seq[world.Entity]) iter.Seq[world.Entity]

// Perform performs a ray trace between start and end, checking if any blocks or entities collided with the
// ray. The physics.BBox that's passed is used for checking if any entity within the bounding box collided
// with the ray. The shape selects physical or ray-specific block geometry.
func Perform(start, end mgl64.Vec3, tx *world.Tx, box cube.BBox, filter EntityFilter, shape Shape) (hit Result, ok bool) {
	return perform(start, end, tx, box, filter, shape, nil)
}

// PerformProjectile uses a block's entity-specific projectile geometry when
// available and its ordinary ray geometry otherwise.
func PerformProjectile(start, end mgl64.Vec3, tx *world.Tx, box cube.BBox, filter EntityFilter, projectile world.Entity) (hit Result, ok bool) {
	return perform(start, end, tx, box, filter, RayShape, projectile)
}

func perform(start, end mgl64.Vec3, tx *world.Tx, box cube.BBox, filter EntityFilter, shape Shape, projectile world.Entity) (hit Result, ok bool) {
	if nonFiniteVec3(start) || nonFiniteVec3(end) || nonFiniteVec3(box.Min()) || nonFiniteVec3(box.Max()) {
		return nil, false
	}
	// Check if there's any blocks that we may collide with.
	TraverseBlocks(start, end, func(pos cube.Pos) (cont bool) {
		b, loaded := tx.BlockLoaded(pos)
		if !loaded {
			return false
		}

		// Check if we collide with the block's model.
		var result BlockResult
		var intersects bool
		if collider, custom := b.(world.ProjectileCollider); projectile != nil && custom {
			result, intersects = blockBoxesIntercept(pos, collider.ProjectileBBox(pos, tx, projectile), start, end)
		} else {
			result, intersects = BlockIntercept(pos, tx, b, start, end, shape)
		}
		if intersects {
			hit = result
			end = hit.Position()
			return false
		}
		return true
	})

	// Now check for any entities that we may collide with.
	dist := math.MaxFloat64
	bb := box.Translate(start).Extend(end.Sub(start))
	entities := tx.EntitiesWithin(bb.Grow(8.0))
	if filter != nil {
		entities = filter(entities)
	}
	for entity := range entities {
		if !entity.H().Type().BBox(entity).Translate(entity.Position()).IntersectsWith(bb) {
			continue
		}
		// Check if we collide with the entities bounding box.
		result, ok := EntityIntercept(entity, start, end)
		if !ok {
			continue
		}

		if distance := start.Sub(result.Position()).LenSqr(); distance < dist {
			dist = distance
			hit = result
		}
	}

	return hit, hit != nil
}
