import { BlockPermutation, BlockStates, BlockTypes, system, world } from "@minecraft/server";

const PREFIX = "ADAMANT_BLOCK_CATALOG ";
const emit = (record) => console.log(PREFIX + JSON.stringify(record));

function compare(a, b) {
  return a < b ? -1 : a > b ? 1 : 0;
}

function valueKey(value) {
  return `${typeof value}:${JSON.stringify(value)}`;
}

function stableStateKey(states) {
  const ordered = {};
  for (const key of Object.keys(states).sort(compare)) ordered[key] = states[key];
  return { key: JSON.stringify(ordered), states: ordered };
}

function* exportCatalog() {
  let types;
  try {
    types = BlockTypes.getAll().slice().sort((a, b) => compare(a.id, b.id));
  } catch (error) {
    emit({ event: "error", scope: "catalog", message: String(error) });
    return;
  }

  const unique = new Set();
  let stateCount = 0;
  let rejectedCombinations = 0;
  let incompleteTypes = 0;
  let structure;
  let structureCount = 0;
  let structureStates = 0;
  const worldOnly = [];
  world.afterEvents.playerSpawn.subscribe(({ player }) => {
    try {
      const origin = {
        x: Math.floor(player.location.x / 16) * 16,
        y: Math.floor(player.location.y),
        z: Math.floor(player.location.z / 16) * 16,
      };
      for (let i = 0; i < worldOnly.length; i++) {
        const entry = worldOnly[i];
        const position = {
          x: origin.x + (i & 15), y: origin.y + (i >> 8), z: origin.z + ((i >> 4) & 15),
        };
        const block = player.dimension.getBlock(position);
        if (!block) throw new Error(`probe chunk unavailable at ${JSON.stringify(position)}`);
        block.setPermutation(entry.permutation);
        emit({ event: "world-state", index: entry.index, type: entry.permutation.type.id });
      }
      emit({ event: "world-complete", states: worldOnly.length });
      player.sendMessage("ADAMANT_BLOCK_CATALOG_CAPTURE_COMPLETE");
    } catch (error) {
      emit({ event: "error", scope: "world-capture", message: String(error) });
    }
  });
  function flushStructure() {
    if (!structure) return;
    structure.saveToWorld();
    emit({ event: "structure", id: structure.id, states: structureStates });
    structure = undefined;
    structureStates = 0;
  }
  function storePermutation(permutation, canonicalKey) {
    if (!structure) {
      structure = world.structureManager.createEmpty(
        `adamant_catalog:blocks_${structureCount++}`, { x: 16, y: 16, z: 16 });
    }
    const index = structureStates++;
    const location = { x: index & 15, y: (index >> 8) & 15, z: (index >> 4) & 15 };
    let storageError;
    try {
      structure.setBlockPermutation(location, permutation);
      const restored = structure.getBlockPermutation(location);
      if (!restored || restored.type.id !== permutation.type.id ||
          stableStateKey(restored.getAllStates()).key !== canonicalKey) {
        storageError = "Structure did not preserve the requested permutation";
      }
    } catch (error) {
      storageError = String(error);
    }
    if (storageError) worldOnly.push({ permutation, index: stateCount });
    if (structureStates === 4096) flushStructure();
    return storageError;
  }
  emit({ event: "start", schema: 2, expectedTypes: types.length });

  for (const type of types) {
    let properties;
    let allowedValues;
    let initial;
    let initialStates;
    try {
      initial = BlockPermutation.resolve(type.id);
      initialStates = initial.getAllStates();
      properties = Object.keys(initialStates).sort(compare);
      allowedValues = properties.map((name) => {
        const definition = BlockStates.get(name);
        if (!definition) throw new Error(`BlockStates.get(${JSON.stringify(name)}) returned no definition`);
        const values = Array.from(definition.validValues);
        if (values.length === 0) throw new Error(`property ${JSON.stringify(name)} has no valid values`);
        values.sort((a, b) => compare(valueKey(a), valueKey(b)));
        return values;
      });
    } catch (error) {
      incompleteTypes++;
      emit({ event: "type-error", type: type.id, message: String(error) });
      yield;
      continue;
    }

    let generated = 0;
    let rejected = 0;
    let typeStateCount = 0;
    emit({ event: "type-start", type: type.id, properties: properties.length,
      defaultType: initial.type.id, defaultStates: initialStates });
    const selected = new Array(properties.length);

    function* visit(index) {
      if (index === properties.length) {
        generated++;
        const requested = {};
        for (let i = 0; i < properties.length; i++) requested[properties[i]] = selected[i];
        let permutation;
        try {
          permutation = BlockPermutation.resolve(type.id, requested);
        } catch (error) {
          rejected++;
          if ((generated & 127) === 0) yield;
          return;
        }
        const canonical = stableStateKey(permutation.getAllStates());
        const key = `${permutation.type.id}\u0000${canonical.key}`;
        if (!unique.has(key)) {
          unique.add(key);
          const storageError = storePermutation(permutation, canonical.key);
          stateCount++;
          typeStateCount++;
          emit({ event: "state", type: type.id, resolvedType: permutation.type.id,
            states: canonical.states, storageError });
        }
        if ((generated & 127) === 0) yield;
        return;
      }

      for (const value of allowedValues[index]) {
        selected[index] = value;
        yield* visit(index + 1);
      }
    }

    try {
      yield* visit(0);
      rejectedCombinations += rejected;
      emit({ event: "type-complete", type: type.id, generated, rejected, states: typeStateCount });
    } catch (error) {
      incompleteTypes++;
      emit({ event: "type-error", type: type.id, message: String(error) });
    }
    yield;
  }

  try {
    flushStructure();
  } catch (error) {
    emit({ event: "error", scope: "structure-save", message: String(error) });
    return;
  }

  emit({
    event: "complete",
    expectedTypes: types.length,
    completedTypes: types.length - incompleteTypes,
    incompleteTypes,
    states: stateCount,
    rejectedCombinations,
    structures: structureCount,
    worldStates: worldOnly.length,
  });
}

system.runJob(exportCatalog());
