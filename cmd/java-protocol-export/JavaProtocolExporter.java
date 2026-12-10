package tools.javaprotocol;

import java.io.ByteArrayOutputStream;
import java.io.DataOutput;
import java.io.DataOutputStream;
import java.io.FileOutputStream;
import java.io.IOException;
import java.io.OutputStream;
import java.lang.reflect.Array;
import java.lang.reflect.Constructor;
import java.lang.reflect.Field;
import java.lang.reflect.Method;
import java.lang.reflect.Modifier;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.Base64;
import java.util.Collection;
import java.util.Comparator;
import java.util.IdentityHashMap;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.Optional;
import java.util.Set;
import java.util.TreeMap;
import java.util.concurrent.CompletableFuture;
import java.util.concurrent.Executor;
import java.util.function.BiConsumer;

/**
 * Exports authoritative Minecraft: Java Edition protocol tables,
 * built-in registries, block-state mappings, synchronized registry payloads
 * (with fallback NBT for clients lacking the minecraft:core known pack),
 * and vanilla network tags directly from Mojang's runtime classes.
 *
 * Uses pure reflection so it compiles under JDK 21+ while executing on JRE 25.
 */
public final class JavaProtocolExporter {
    private static final String[] BUILTIN_REGISTRIES = {
        "block",
        "item",
        "entity_type",
        "sound_event",
        "particle_type",
        "mob_effect",
        "menu",
        "data_component_type",
        "block_entity_type",
        "fluid",
        "attribute",
        "potion",
        "game_event",
        "villager_profession",
        "villager_type",
        "command_argument_type",
        "number_format_type"
    };

    private JavaProtocolExporter() {}

    public static void main(String[] args) throws Exception {
        java.io.PrintStream origOut = System.out;
        System.setOut(System.err);
        String outPath = parseOutputPath(args);
        Class<?> sharedConstants = cls("net.minecraft.SharedConstants");
        sharedConstants.getMethod("tryDetectVersion").invoke(null);
        cls("net.minecraft.server.Bootstrap").getMethod("bootStrap").invoke(null);

        Object version = sharedConstants.getMethod("getCurrentVersion").invoke(null);
        String verId = (String) version.getClass().getMethod("id").invoke(version);
        int protocolVersion = (Integer) version.getClass().getMethod("protocolVersion").invoke(version);
        Object dataVer = version.getClass().getMethod("dataVersion").invoke(version);
        int worldVersion = (Integer) dataVer.getClass().getMethod("version").invoke(dataVer);

        String expected = System.getProperty("adamant.java.expectedVersion", "26.3");
        if (!expected.isEmpty() && !expected.equals(verId)) {
            throw new IllegalStateException("Expected Minecraft " + expected + ", got " + verId);
        }

        Object layered = loadLayeredRegistries();
        String json = buildExportJson(verId, protocolVersion, worldVersion, layered);
        byte[] bytes = json.getBytes(StandardCharsets.UTF_8);
        if (outPath == null || outPath.equals("-")) {
            origOut.write(bytes);
            origOut.flush();
        } else {
            try (OutputStream out = new FileOutputStream(outPath)) {
                out.write(bytes);
            }
        }
        System.exit(0);
    }

    private static String parseOutputPath(String[] args) {
        for (int i = 0; i < args.length; i++) {
            if ("-o".equals(args[i]) && i + 1 < args.length) {
                return args[i + 1];
            }
        }
        return null;
    }

    private static Class<?> cls(String name) throws ClassNotFoundException {
        return Class.forName(name);
    }

    @SuppressWarnings({"unchecked", "rawtypes"})
    private static Object enumValueAny(Class<?> enumCls, String... names) {
        for (String name : names) {
            try {
                return Enum.valueOf((Class<Enum>) enumCls, name);
            } catch (IllegalArgumentException ignored) {
            }
        }
        throw new IllegalArgumentException("No enum constant among " + String.join(", ", names) + " in " + enumCls.getName());
    }

    private static Object staticFieldAny(Class<?> owner, String... names) throws IllegalAccessException {
        for (String name : names) {
            try {
                return owner.getField(name).get(null);
            } catch (NoSuchFieldException ignored) {
            }
        }
        throw new IllegalStateException("No public field among " + String.join(", ", names) + " on " + owner.getName());
    }

    @SuppressWarnings({"unchecked", "rawtypes"})
    private static Object loadLayeredRegistries() throws Exception {
        Object repo = cls("net.minecraft.server.packs.repository.ServerPacksSource")
            .getMethod("createVanillaTrustedRepository").invoke(null);
        repo.getClass().getMethod("reload").invoke(repo);
        repo.getClass().getMethod("setSelected", Collection.class).invoke(repo, List.of("vanilla"));
        List<?> packs = (List<?>) repo.getClass().getMethod("openAllSelected").invoke(repo);

        Class<?> packTypeCls = cls("net.minecraft.server.packs.PackType");
        Object serverData = Enum.valueOf((Class<Enum>) packTypeCls, "SERVER_DATA");
        Object rm = cls("net.minecraft.server.packs.resources.MultiPackResourceManager")
            .getConstructor(packTypeCls, List.class).newInstance(serverData, packs);

        Class<?> rlCls = cls("net.minecraft.server.RegistryLayer");
        Object layered = rlCls.getMethod("createRegistryAccess").invoke(null);
        Object staticLayer = Enum.valueOf((Class<Enum>) rlCls, "STATIC");
        Object worldLayer = enumValueAny(rlCls, "WORLD", "WORLDGEN");

        Class<?> rmIface = cls("net.minecraft.server.packs.resources.ResourceManager");
        Class<?> raIface = cls("net.minecraft.core.RegistryAccess");
        Class<?> rafIface = cls("net.minecraft.core.RegistryAccess$Frozen");
        Class<?> tlCls = cls("net.minecraft.tags.TagLoader");

        Object staticAccess = layered.getClass().getMethod("getLayer", Object.class).invoke(layered, staticLayer);
        List<?> staticTags = (List<?>) tlCls.getMethod("loadTagsForExistingRegistries", rmIface, raIface)
            .invoke(null, rm, staticAccess);
        Object worldLoadAccess = layered.getClass().getMethod("getAccessForLoading", Object.class).invoke(layered, worldLayer);
        List<?> lookups = (List<?>) tlCls.getMethod("buildUpdatedLookups", rafIface, List.class)
            .invoke(null, worldLoadAccess, staticTags);

        Class<?> rdlCls = cls("net.minecraft.resources.RegistryDataLoader");
        List<?> worldRegData = (List<?>) staticFieldAny(rdlCls, "WORLD_REGISTRIES", "WORLDGEN_REGISTRIES");
        Executor exec = (Executor) cls("net.minecraft.util.Util").getMethod("backgroundExecutor").invoke(null);
        CompletableFuture<?> fut = (CompletableFuture<?>) rdlCls.getMethod(
            "load", rmIface, List.class, List.class, Executor.class
        ).invoke(null, rm, lookups, worldRegData, exec);
        Object worldFrozen = fut.join();

        Object frozenArr = Array.newInstance(rafIface, 1);
        Array.set(frozenArr, 0, worldFrozen);
        layered = layered.getClass().getMethod("replaceFrom", Object.class, frozenArr.getClass())
            .invoke(layered, worldLayer, frozenArr);

        Method applyTag = cls("net.minecraft.core.Registry$PendingTags").getMethod("apply");
        for (Object pt : staticTags) {
            applyTag.invoke(pt);
        }
        List<?> worldTags = (List<?>) tlCls.getMethod("loadTagsForExistingRegistries", rmIface, raIface)
            .invoke(null, rm, worldFrozen);
        for (Object pt : worldTags) {
            applyTag.invoke(pt);
        }
        return layered;
    }

    private static String buildExportJson(String verId, int proto, int worldVer, Object layered) throws Exception {
        Object blockStateReg = cls("net.minecraft.world.level.block.Block").getField("BLOCK_STATE_REGISTRY").get(null);
        int blockStateCount = (Integer) cls("net.minecraft.core.IdMap").getMethod("size").invoke(blockStateReg);
        int dataMajor = packFormatMajor(verId, "SERVER_DATA");
        int resMajor = packFormatMajor(verId, "CLIENT_RESOURCES");

        StringBuilder sb = new StringBuilder(1 << 20);
        sb.append("{\n");
        kv(sb, "  ", "version", q(verId), true);
        kv(sb, "  ", "protocol_version", Integer.toString(proto), true);
        kv(sb, "  ", "world_version", Integer.toString(worldVer), true);
        kv(sb, "  ", "data_pack_version", Integer.toString(dataMajor), true);
        kv(sb, "  ", "resource_pack_version", Integer.toString(resMajor), true);
        kv(sb, "  ", "block_state_count", Integer.toString(blockStateCount), true);
        kv(sb, "  ", "packets", exportPacketsJson(), true);
        kv(sb, "  ", "entity_data_serializers", exportEntityDataSerializersJson(), true);
        kv(sb, "  ", "blocks", exportBlocksJson(blockStateReg), true);
        kv(sb, "  ", "registries", exportBuiltinRegistriesJson(), true);
        kv(sb, "  ", "synchronized_registries", exportSyncRegistriesJson(layered, verId), true);
        kv(sb, "  ", "tags", exportTagsJson(layered), false);
        sb.append("}\n");
        return sb.toString();
    }

    @SuppressWarnings({"unchecked", "rawtypes"})
    private static int packFormatMajor(String verId, String packTypeName) throws Exception {
        Class<?> scCls = cls("net.minecraft.SharedConstants");
        Object ver = scCls.getMethod("getCurrentVersion").invoke(null);
        Class<?> ptCls = cls("net.minecraft.server.packs.PackType");
        Object pt = Enum.valueOf((Class<Enum>) ptCls, packTypeName);
        Object packVer = ver.getClass().getMethod("packVersion", ptCls).invoke(ver, pt);
        return (Integer) packVer.getClass().getMethod("major").invoke(packVer);
    }

    private static String exportPacketsJson() throws Exception {
        Class<?> prCls = cls("net.minecraft.data.info.PacketReport");
        Constructor<?> ctor = prCls.getDeclaredConstructor(cls("net.minecraft.data.PackOutput"));
        Object report = ctor.newInstance((Object) null);
        Method ser = prCls.getDeclaredMethod("serializePackets");
        ser.setAccessible(true);
        Object jsonElem = ser.invoke(report);
        return jsonElem.toString();
    }

    private static String exportEntityDataSerializersJson() throws Exception {
        Class<?> edsCls = cls("net.minecraft.network.syncher.EntityDataSerializers");
        Class<?> edSerCls = cls("net.minecraft.network.syncher.EntityDataSerializer");
        Method getSerId = edsCls.getMethod("getSerializedId", edSerCls);
        TreeMap<Integer, String> ordered = new TreeMap<>();
        for (Field f : edsCls.getDeclaredFields()) {
            if (Modifier.isStatic(f.getModifiers()) && edSerCls.isAssignableFrom(f.getType())) {
                f.setAccessible(true);
                Object s = f.get(null);
                int id = (Integer) getSerId.invoke(null, s);
                ordered.put(id, f.getName());
            }
        }
        StringBuilder sb = new StringBuilder("[");
        int idx = 0;
        for (var e : ordered.entrySet()) {
            if (e.getKey() != idx) {
                throw new IllegalStateException("Non-contiguous EntityDataSerializers ID at " + idx);
            }
            if (idx > 0) sb.append(", ");
            sb.append(q(e.getValue()));
            idx++;
        }
        sb.append("]");
        return sb.toString();
    }

    private static String exportBlocksJson(Object stateIdMap) throws Exception {
        Class<?> biRegCls = cls("net.minecraft.core.registries.BuiltInRegistries");
        Object blockReg = biRegCls.getField("BLOCK").get(null);
        Class<?> regCls = cls("net.minecraft.core.Registry");
        Class<?> idMapCls = cls("net.minecraft.core.IdMap");
        Method byId = idMapCls.getMethod("byId", int.class);
        Method regSize = idMapCls.getMethod("size");
        Method getKey = regCls.getMethod("getKey", Object.class);
        Method getStateId = idMapCls.getMethod("getId", Object.class);

        Class<?> blockCls = cls("net.minecraft.world.level.block.Block");
        Method getStateDef = blockCls.getMethod("getStateDefinition");
        Method defaultStateM = blockCls.getMethod("defaultBlockState");

        Class<?> sdCls = cls("net.minecraft.world.level.block.state.StateDefinition");
        Method getProps = sdCls.getMethod("getProperties");
        Method getPossibleStates = sdCls.getMethod("getPossibleStates");

        Class<?> shCls = cls("net.minecraft.world.level.block.state.StateHolder");
        Method getVal = shCls.getMethod("getValue", cls("net.minecraft.world.level.block.state.properties.Property"));

        Class<?> propCls = cls("net.minecraft.world.level.block.state.properties.Property");
        Method propName = propCls.getMethod("getName");
        Method propValues = propCls.getMethod("getPossibleValues");
        Method propValName = propCls.getMethod("getName", Comparable.class);

        int count = (Integer) regSize.invoke(blockReg);
        StringBuilder sb = new StringBuilder("[\n");
        for (int blockId = 0; blockId < count; blockId++) {
            Object block = byId.invoke(blockReg, blockId);
            String name = getKey.invoke(blockReg, block).toString();
            Object sd = getStateDef.invoke(block);
            List<?> states = (List<?>) getPossibleStates.invoke(sd);
            Object defState = defaultStateM.invoke(block);
            int defId = (Integer) getStateId.invoke(stateIdMap, defState);
            int startId = (Integer) getStateId.invoke(stateIdMap, states.get(0));

            Collection<?> props = (Collection<?>) getProps.invoke(sd);
            List<Object> propList = new ArrayList<>(props);
            List<List<String>> propValNames = new ArrayList<>(propList.size());
            List<Map<String, Integer>> propValIndex = new ArrayList<>(propList.size());
            for (Object p : propList) {
                List<?> vals = (List<?>) propValues.invoke(p);
                List<String> names = new ArrayList<>(vals.size());
                Map<String, Integer> vIdx = new LinkedHashMap<>();
                for (int vi = 0; vi < vals.size(); vi++) {
                    String vn = (String) propValName.invoke(p, vals.get(vi));
                    names.add(vn);
                    vIdx.put(vn, vi);
                }
                propValNames.add(names);
                propValIndex.add(vIdx);
            }

            // Assert contiguous IDs and exact mixed-radix order across all possible states.
            for (int si = 0; si < states.size(); si++) {
                Object st = states.get(si);
                int sid = (Integer) getStateId.invoke(stateIdMap, st);
                if (sid != startId + si) {
                    throw new IllegalStateException("Non-contiguous block state IDs for " + name);
                }
                int computed = 0;
                for (int pi = 0; pi < propList.size(); pi++) {
                    Object p = propList.get(pi);
                    Comparable<?> v = (Comparable<?>) getVal.invoke(st, p);
                    String vn = (String) propValName.invoke(p, v);
                    int vi = propValIndex.get(pi).get(vn);
                    computed = computed * propValNames.get(pi).size() + vi;
                }
                if (computed != si) {
                    throw new IllegalStateException("Property radix mismatch for " + name + " state " + sid);
                }
            }

            sb.append("    {\"name\": ").append(q(name))
              .append(", \"id\": ").append(blockId)
              .append(", \"start_state_id\": ").append(startId)
              .append(", \"default_state_id\": ").append(defId)
              .append(", \"state_count\": ").append(states.size())
              .append(", \"properties\": [");
            for (int pi = 0; pi < propList.size(); pi++) {
                if (pi > 0) sb.append(", ");
                String pn = (String) propName.invoke(propList.get(pi));
                sb.append("{\"name\": ").append(q(pn)).append(", \"values\": [");
                List<String> vns = propValNames.get(pi);
                for (int vi = 0; vi < vns.size(); vi++) {
                    if (vi > 0) sb.append(", ");
                    sb.append(q(vns.get(vi)));
                }
                sb.append("]}");
            }
            sb.append("]}");
            if (blockId + 1 < count) sb.append(",");
            sb.append("\n");
        }
        sb.append("  ]");
        return sb.toString();
    }

    private static String exportBuiltinRegistriesJson() throws Exception {
        Class<?> biRegCls = cls("net.minecraft.core.registries.BuiltInRegistries");
        Object rootReg = biRegCls.getField("REGISTRY").get(null);
        Class<?> regCls = cls("net.minecraft.core.Registry");
        Class<?> idMapCls = cls("net.minecraft.core.IdMap");
        Method rootGetValue = regCls.getMethod("getValue", cls("net.minecraft.resources.Identifier"));
        Method parseId = cls("net.minecraft.resources.Identifier").getMethod("withDefaultNamespace", String.class);
        Method regSize = idMapCls.getMethod("size");
        Method byId = idMapCls.getMethod("byId", int.class);
        Method getKey = regCls.getMethod("getKey", Object.class);

        StringBuilder sb = new StringBuilder("{\n");
        for (int ri = 0; ri < BUILTIN_REGISTRIES.length; ri++) {
            String regName = BUILTIN_REGISTRIES[ri];
            Object rkId = parseId.invoke(null, regName);
            Object reg = rootGetValue.invoke(rootReg, rkId);
            if (reg == null) {
                throw new IllegalStateException("Missing built-in registry minecraft:" + regName);
            }
            int size = (Integer) regSize.invoke(reg);
            sb.append("    ").append(q("minecraft:" + regName)).append(": [");
            for (int id = 0; id < size; id++) {
                Object entry = byId.invoke(reg, id);
                String name = getKey.invoke(reg, entry).toString();
                if (id > 0) sb.append(", ");
                sb.append(q(name));
            }
            sb.append("]");
            if (ri + 1 < BUILTIN_REGISTRIES.length) sb.append(",");
            sb.append("\n");
        }
        sb.append("  }");
        return sb.toString();
    }

    private static String exportSyncRegistriesJson(Object layered, String verId) throws Exception {
        Object composite = layered.getClass().getMethod("compositeAccess").invoke(layered);
        Class<?> dynOpsCls = cls("com.mojang.serialization.DynamicOps");
        Object nbtOps = cls("net.minecraft.nbt.NbtOps").getField("INSTANCE").get(null);
        Object regOps = composite.getClass().getMethod("createSerializationContext", dynOpsCls).invoke(composite, nbtOps);

        Class<?> raIface = cls("net.minecraft.core.RegistryAccess");
        Class<?> rsCls = cls("net.minecraft.core.RegistrySynchronization");
        Method packReg = rsCls.getMethod("packRegistries", dynOpsCls, raIface, Set.class, BiConsumer.class);

        Object corePack = cls("net.minecraft.server.packs.repository.KnownPack")
            .getConstructor(String.class, String.class, String.class)
            .newInstance("minecraft", "core", verId);

        Map<String, List<String>> knownEntries = new LinkedHashMap<>();
        packReg.invoke(null, regOps, composite, Set.of(corePack), (BiConsumer<Object, List<?>>) (rk, entries) -> {
            try {
                String k = rk.getClass().getMethod("identifier").invoke(rk).toString();
                List<String> list = new ArrayList<>(entries.size());
                for (Object pe : entries) {
                    Optional<?> data = (Optional<?>) pe.getClass().getMethod("data").invoke(pe);
                    if (data.isEmpty()) {
                        list.add(pe.getClass().getMethod("id").invoke(pe).toString());
                    }
                }
                knownEntries.put(k, list);
            } catch (Exception e) {
                throw new RuntimeException(e);
            }
        });

        Method writeAnyTag = cls("net.minecraft.nbt.NbtIo")
            .getMethod("writeAnyTag", cls("net.minecraft.nbt.Tag"), DataOutput.class);
        Map<String, List<String[]>> fullEntries = new LinkedHashMap<>();
        packReg.invoke(null, regOps, composite, Set.of(), (BiConsumer<Object, List<?>>) (rk, entries) -> {
            try {
                String k = rk.getClass().getMethod("identifier").invoke(rk).toString();
                Set<String> coreSet = Set.copyOf(knownEntries.getOrDefault(k, List.of()));
                List<String[]> list = new ArrayList<>(entries.size());
                for (Object pe : entries) {
                    String id = pe.getClass().getMethod("id").invoke(pe).toString();
                    Optional<?> data = (Optional<?>) pe.getClass().getMethod("data").invoke(pe);
                    String b64 = "";
                    if (data.isPresent()) {
                        ByteArrayOutputStream baos = new ByteArrayOutputStream();
                        writeAnyTag.invoke(null, data.get(), new DataOutputStream(baos));
                        b64 = Base64.getEncoder().encodeToString(baos.toByteArray());
                    }
                    list.add(new String[]{id, coreSet.contains(id) ? "1" : "0", b64});
                }
                fullEntries.put(k, list);
            } catch (Exception e) {
                throw new RuntimeException(e);
            }
        });

        StringBuilder sb = new StringBuilder("[\n");
        int ri = 0;
        for (var e : fullEntries.entrySet()) {
            sb.append("    {\"name\": ").append(q(e.getKey())).append(", \"entries\": [\n");
            List<String[]> rows = e.getValue();
            for (int i = 0; i < rows.size(); i++) {
                String[] r = rows.get(i);
                sb.append("      {\"name\": ").append(q(r[0]))
                  .append(", \"known_pack_core\": ").append("1".equals(r[1]) ? "true" : "false")
                  .append(", \"fallback_nbt_b64\": ").append(q(r[2])).append("}");
                if (i + 1 < rows.size()) sb.append(",");
                sb.append("\n");
            }
            sb.append("    ]}");
            if (++ri < fullEntries.size()) sb.append(",");
            sb.append("\n");
        }
        sb.append("  ]");
        return sb.toString();
    }

    @SuppressWarnings("unchecked")
    private static String exportTagsJson(Object layered) throws Exception {
        Map<?, ?> netTags = (Map<?, ?>) cls("net.minecraft.tags.TagNetworkSerialization")
            .getMethod("serializeTagsToNetwork", layered.getClass()).invoke(null, layered);
        TreeMap<String, TreeMap<String, int[]>> sorted = new TreeMap<>();
        for (var e : netTags.entrySet()) {
            Object rk = e.getKey();
            String regName = rk.getClass().getMethod("identifier").invoke(rk).toString();
            Map<?, ?> rawTags = extractPayloadTags(e.getValue());
            TreeMap<String, int[]> tagMap = new TreeMap<>();
            for (var te : rawTags.entrySet()) {
                String tagName = te.getKey().toString();
                Collection<Integer> ids = (Collection<Integer>) te.getValue();
                int[] arr = ids.stream().mapToInt(Integer::intValue).toArray();
                tagMap.put(tagName, arr);
            }
            sorted.put(regName, tagMap);
        }

        StringBuilder sb = new StringBuilder("[\n");
        int ri = 0;
        for (var e : sorted.entrySet()) {
            sb.append("    {\"registry\": ").append(q(e.getKey())).append(", \"tags\": [\n");
            int ti = 0;
            for (var te : e.getValue().entrySet()) {
                sb.append("      {\"name\": ").append(q(te.getKey())).append(", \"ids\": [");
                int[] ids = te.getValue();
                for (int i = 0; i < ids.length; i++) {
                    if (i > 0) sb.append(",");
                    sb.append(ids[i]);
                }
                sb.append("]}");
                if (++ti < e.getValue().size()) sb.append(",");
                sb.append("\n");
            }
            sb.append("    ]}");
            if (++ri < sorted.size()) sb.append(",");
            sb.append("\n");
        }
        sb.append("  ]");
        return sb.toString();
    }

    private static Map<?, ?> extractPayloadTags(Object payload) throws Exception {
        try {
            return (Map<?, ?>) payload.getClass().getMethod("tags").invoke(payload);
        } catch (NoSuchMethodException ignored) {
            Field f = payload.getClass().getDeclaredField("tags");
            f.setAccessible(true);
            return (Map<?, ?>) f.get(payload);
        }
    }

    private static void kv(StringBuilder sb, String indent, String key, String rawJsonVal, boolean comma) {
        sb.append(indent).append(q(key)).append(": ").append(rawJsonVal);
        if (comma) sb.append(",");
        sb.append("\n");
    }

    private static String q(String s) {
        StringBuilder out = new StringBuilder(s.length() + 4);
        out.append('"');
        for (int i = 0; i < s.length(); i++) {
            char c = s.charAt(i);
            switch (c) {
                case '"' -> out.append("\\\"");
                case '\\' -> out.append("\\\\");
                case '\b' -> out.append("\\b");
                case '\f' -> out.append("\\f");
                case '\n' -> out.append("\\n");
                case '\r' -> out.append("\\r");
                case '\t' -> out.append("\\t");
                default -> {
                    if (c < 0x20) {
                        out.append(String.format("\\u%04x", (int) c));
                    } else {
                        out.append(c);
                    }
                }
            }
        }
        out.append('"');
        return out.toString();
    }
}
