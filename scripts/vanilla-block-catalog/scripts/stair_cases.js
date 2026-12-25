import { BlockPermutation, ItemStack, system, world } from "@minecraft/server";

const directions = [[1, 0], [-1, 0], [0, 1], [0, -1]];
const right = [2, 3, 1, 0];
const cases = [];
for (let facing = 0; facing < 4; facing++) {
  for (const upsideDown of [false, true]) {
    cases.push({ facing, upsideDown, neighbors: [] });
    for (const front of [true, false]) {
      for (const turnRight of [true, false]) {
        for (const blocker of [undefined, "minecraft:stone_brick_stairs", "minecraft:oak_stairs"]) {
          const turn = turnRight ? right[facing] : right[facing] ^ 1;
          const forward = directions[front ? facing : facing ^ 1];
          const neighbors = [{ x: forward[0], z: forward[1], facing: turn, upsideDown }];
          if (blocker) {
            const side = directions[front ? turn ^ 1 : turn];
            neighbors.push({ x: side[0], z: side[1], facing, upsideDown, type: blocker });
          }
          cases.push({ facing, upsideDown, neighbors });
        }
      }
    }
    const forward = directions[facing];
    cases.push({ facing, upsideDown, neighbors: [
      { x: forward[0], z: forward[1], facing: right[facing], upsideDown: !upsideDown },
    ] });
  }
}

world.afterEvents.playerSpawn.subscribe(({ player }) => {
  const origin = {
    x: Math.floor(player.location.x / 16) * 16 + 8,
    y: Math.floor(player.location.y) + 12,
    z: Math.floor(player.location.z / 16) * 16 + 8,
  };
  const dimension = player.dimension;
  const air = BlockPermutation.resolve("minecraft:air");
  let index = 0;
  let samples = [];
  const arrows = new Map();
  let impacts = [];
  let pending;
  world.afterEvents.projectileHitBlock.subscribe(event => {
    const sample = arrows.get(event.projectile.id);
    if (!sample) return;
    const block = event.getBlockHit().block.location;
    impacts[sample.index] = {
      target: block.x === origin.x && block.y === origin.y && block.z === origin.z,
      x: event.location.x - origin.x, y: event.location.y - origin.y,
      z: event.location.z - origin.z,
    };
  });
  console.log("ADAMANT_STAIRS_START " + JSON.stringify({ cases: cases.length }));
  function place() {
    try {
      const scenario = cases[index];
      for (let x = -2; x <= 2; x++) {
        for (let z = -2; z <= 2; z++) {
          for (let y = -2; y <= 3; y++) {
            dimension.getBlock({ x: origin.x + x, y: origin.y + y, z: origin.z + z }).setPermutation(air);
          }
        }
      }
      dimension.getBlock(origin).setPermutation(BlockPermutation.resolve("minecraft:oak_stairs", {
        weirdo_direction: scenario.facing, upside_down_bit: scenario.upsideDown,
      }));
      for (const neighbor of scenario.neighbors) {
        dimension.getBlock({ x: origin.x + neighbor.x, y: origin.y, z: origin.z + neighbor.z })
          .setPermutation(BlockPermutation.resolve(neighbor.type ?? "minecraft:stone_brick_stairs", {
            weirdo_direction: neighbor.facing, upside_down_bit: neighbor.upsideDown,
          }));
      }
      system.runTimeout(drop, 2);
    } catch (error) {
      console.error("ADAMANT_STAIRS_ERROR " + String(error));
    }
  }
  function drop() {
    try {
      let item = 0;
      const types = ["minecraft:stone", "minecraft:dirt", "minecraft:stick", "minecraft:feather"];
      for (const x of [0.25, 0.75]) {
        for (const z of [0.25, 0.75]) {
          const entity = dimension.spawnItem(new ItemStack(types[item++]), {
            x: origin.x + x, y: origin.y + 2, z: origin.z + z,
          });
          entity.clearVelocity();
          samples.push(entity);
        }
      }
      system.runTimeout(sample, 20);
    } catch (error) {
      console.error("ADAMANT_STAIRS_ERROR " + String(error));
    }
  }
  function sample() {
    try {
      const scenario = cases[index];
      const heights = [];
      for (const x of [0.25, 0.75]) {
        for (const z of [0.25, 0.75]) {
          const hit = dimension.getBlockFromRay(
            { x: origin.x + x, y: origin.y + (scenario.upsideDown ? -1.5 : 2), z: origin.z + z },
            { x: 0, y: scenario.upsideDown ? 1 : -1, z: 0 },
            { maxDistance: 3, includePassableBlocks: true });
          if (!hit || hit.block.location.x !== origin.x || hit.block.location.y !== origin.y || hit.block.location.z !== origin.z) {
            throw new Error(`ray missed target in case ${index}: ${JSON.stringify(hit && { block: hit.block.location, face: hit.faceLocation })}`);
          }
          heights.push(hit.faceLocation.y);
        }
      }
      const settled = samples.map(entity => ({
        x: entity.location.x - origin.x, y: entity.location.y - origin.y,
        z: entity.location.z - origin.z, onGround: entity.isOnGround,
      }));
      for (const entity of samples) entity.remove();
      samples = [];
      pending = {
        ...scenario,
        corner: dimension.getBlock(origin).permutation.getState("minecraft:corner"),
        heights, settled,
      };
      impacts = Array(4).fill(null);
      for (const x of [0.25, 0.75]) {
        for (const z of [0.25, 0.75]) {
          const entity = dimension.spawnEntity("minecraft:arrow", {
            x: origin.x + x, y: origin.y + (scenario.upsideDown ? -1.5 : 2),
            z: origin.z + z,
          });
          arrows.set(entity.id, { entity, index: arrows.size });
          const projectile = entity.getComponent("minecraft:projectile");
          projectile.gravity = 0;
          projectile.shoot({ x: 0, y: scenario.upsideDown ? 1 : -1, z: 0 });
        }
      }
      system.runTimeout(finish, 5);
    } catch (error) {
      console.error("ADAMANT_STAIRS_ERROR " + String(error));
    }
  }
  function finish() {
    try {
      if (impacts.some(hit => !hit || !hit.target)) {
        throw new Error(`projectile missed target in case ${index}: ${JSON.stringify(impacts)}`);
      }
      for (const { entity } of arrows.values()) entity.remove();
      arrows.clear();
      console.log("ADAMANT_STAIRS_CASE " + JSON.stringify({ ...pending, projectileImpacts: impacts }));
      index++;
      if (index === cases.length) {
        console.log("ADAMANT_STAIRS_COMPLETE " + JSON.stringify({ cases: index }));
        player.sendMessage("ADAMANT_STAIRS_COMPLETE");
      } else {
        system.run(place);
      }
    } catch (error) {
      console.error("ADAMANT_STAIRS_ERROR " + String(error));
    }
  }
  place();
});
