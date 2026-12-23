# Bedrock protocols

Adamant speaks five protocols of Bedrock Edition (the full NetherNet-capable 26.40–26.71 range):

| Protocol | Versions of the game | Notes |
|---|---|---|
| 2168 | 1.26.40, 1.26.41, 1.26.42, 1.26.43, 1.26.44 | reaches the session through `c2169` → `c2193` → `c2225` → `c2259` |
| 2169 | 1.26.45 | reaches the session through `c2193` → `c2225` → `c2259` |
| 2193 | 1.26.50, 1.26.51, 1.26.52 | reaches the session through `c2225` → `c2259` |
| 2225 | 1.26.60, 1.26.61, 1.26.62, 1.26.63, 1.26.64, 1.26.65, 1.26.66 | reaches the session through `c2259` |
| 2259 | 1.26.70, 1.26.71 | the model: the session is compiled against its packets |

Two keys of `[Network]` in `config.toml` choose what a server does with them:

- `Protocols` lists the protocols clients may join with. `"all"` is every protocol this build supports and is the default. A list of versions (`["1.26.50"]`) allows those alone. A client of a protocol that is not allowed is refused.
- `PrimaryProtocol` is the protocol the server speaks: the packets and fields it uses are those of that protocol, and clients of the other protocols get them converted. `"latest"` is the newest of `Protocols` that this build's session speaks, and is the default; an empty value means the same. A version pins the primary.

## The newest protocol is the primary

The defaults, `Protocols = ["all"]` and `PrimaryProtocol = "latest"`, follow the build. A build that adds a newer protocol allows it and speaks it, with no change to `config.toml`. So 1.26.70 is the primary today and older clients join through conversion.

A config written before that names versions. `Protocols = ["1.26.50"]` keeps allowing 1.26.50 alone, and `PrimaryProtocol = "1.26.50"` keeps speaking it, but the clients of newer protocols are refused. The server says so once as it starts: an info line with the protocols allowed and the primary, and a warning for each of

- `Protocols` leaving out a supported protocol newer than every one it lists: set `Protocols = ["all"]`;
- `PrimaryProtocol` pinning a protocol older than the newest allowed one that the build speaks: set `PrimaryProtocol = "latest"`.

With no `Protocols`, a pinned `PrimaryProtocol` is the only protocol allowed, as it was; with neither, both default as above. `StrictConfig` reports the same problems the server refuses to start on (an unknown version, a primary that is not one of `Protocols`, a primary newer than this build's session speaks).

## What clients are told

Whatever shows a version to a client that looks the server up names the primary:

- the status of the NetherNet listener (the server list entry and its message of the day);
- the LAN discovery answer;
- the Xbox Live session properties (the Friends tab);
- the `version` of a query.

When the primary is not the newest protocol allowed (a pinned primary), the server shows the older version and still lets clients of the newer protocols join.

A client that cannot join is refused with a `PlayStatus`: `LoginFailedClient` (outdated client) if its protocol is older than the oldest allowed or between two allowed ones, `LoginFailedServer` (outdated server) if it is newer than every one allowed. The packet holds no version, so the client's own message does the telling.

## Adding a protocol

`version.Minecraft` (`server/version`), the release the server calls itself in `/about`, the start log, the admin API, queries, crash reports, backups and level.dat, is the version of `versions.NewestPrimary()`, and `leveldat.NetworkVersion` is its number. A build that moves `NewestPrimary()` fails `TestBuildVersionIsNewestPrimary` (`protocol/bedrock`) until both are bumped, with the SHA-256 pin of the default level.dat (`server/world/mcdb/leveldat`), whose fields are those a fresh world of BDS of that release writes (`scripts/bds-run.sh`). `/about`, the start log and the admin API show what the listeners report instead: the primary and the clients that may join (`Server.GameVersions`).

A build that adds a protocol adds it to `versions.All()` and, once its content is served, to `versions.Configurable()` (`protocol/bedrock/internal/versions`). If the session is compiled against it, `versions.Model()` and `versions.NewestPrimary()` move to it; until the session speaks it as its primary, `"latest"` stays on the newest protocol the session does speak. The goldens of `protocol/bedrock/session/testdata/golden` are recorded for a primary and a client protocol each: the top directory is primary 2193 and clients of 2193, `primary2225/` holds primary 2225 with clients of 2193 and 2225, and `primary2259/` holds primary 2259 with clients of 2193, 2225 and 2259, the setup of the default config.

# Java Edition

Adamant speaks five protocols of Minecraft: Java Edition (**26.1–26.4.1**), sharing worlds, gameplay, commands, inventories, and the player roster (`server/client.Roster`) with Bedrock Edition:

| Protocol | Versions of the game | World version | Notes |
|---|---|---|---|
| 775 | 26.1, 26.1.1, 26.1.2 | 4790 | translated from `v777` via `net/java/proto/codec.V775` and `javadata` |
| 776 | 26.2 | 4903 | translated from `v777` via `net/java/proto/codec.V776` and `javadata` |
| 777 | 26.3 | 5023 | the model (`net/java/proto/v777` via `codec.V777`): the session compiles against its packets |
| 778 | 26.4 | 5136 | translated from `v777` via `net/java/proto/codec.V778`, X25519 + HKDF-SHA256 login encryption, and `javadata` |
| 779 | 26.4.1 | 5141 | translated from `v777` via `net/java/proto/codec.V779`, X25519 + HKDF-SHA256 login encryption, and `javadata` |

The `[Java]` table in `config.toml` configures the TCP listener:

- `Address`: TCP bind address (e.g. `":25565"`). Empty leaves the Java listener off.
- `AuthEnabled`: enables login encryption and Mojang session-server (`hasJoined`) verification (RSA-1024/AES-128-CFB8 on `775–777`, X25519/HKDF-SHA256 + AES-128-CFB8 with connection-options negotiation on `778–779`), keying online accounts as `java:<uuid>` (`true` by default).
- `CompressionThreshold`: minimum packet payload size in bytes before zlib compression (`256` by default; `-1` disables compression, `0` compresses all packets).
- `Protocols`: Java Edition protocols clients may join with, by release (`"26.1"`, `"26.1.1"`, `"26.1.2"`, `"26.2"`, `"26.3"`, `"26.4"`, `"26.4.1"`), protocol number (`"775"`, `"776"`, `"777"`, `"778"`, `"779"`), or `"all"` for every protocol this build speaks (`["all"]` by default).
- `PrimaryProtocol`: primary Java Edition protocol advertised when `StatusOnly` is `false`, or `"latest"` to follow the newest of `Protocols` (`"latest"` by default).
- `StatusOnly`: keeps the listener in Bedrock status-and-redirect mode (`false` by default).
- `Message`: custom disconnect message shown when `StatusOnly` is `true` (or when play is unavailable).

## Status negotiation and lossless fallbacks

When `StatusOnly` is `false`, `net/java` echoes any handshake protocol contained in `Status.SupportedProtocols` so `26.1`–`26.4.1` clients see a compatible ping, while out-of-range clients receive the configured `PrimaryProtocol` and the advertised range label (e.g. `"26.1–26.4.1"`).

Blocks, items, entities, biomes, sounds, particles, and block entities resolve via per-protocol fallback tables (`protocol/java/internal/javadata/data/v*/fallbacks.json`) during outbound wire encoding only. When an item uses an older fallback ID, the outbound item codec attaches a non-italic `minecraft:custom_name` if the stack has no custom name yet, leaving server-side `item.Stack` values, inventories, and world chunks unmodified.

