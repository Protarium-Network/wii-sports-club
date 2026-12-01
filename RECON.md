# Wii Sports Club (Wii U) — online-stack recon

Static analysis of the retail executable `S_PLUS1.rpx` (USA copy), plus
[kinnay.github.io](https://kinnay.github.io/)'s Wii U NEX database. No packet
capture of this title was used, so anything about the wire layout is
inference from the NEX version. See [PROTOCOL_COVERAGE.md](PROTOCOL_COVERAGE.md).

`tools/rpx_dump.py <in.rpx> <out.bin>` inflates the RPX sections (zlib) so the
strings below can be re-checked with any `strings`/regex tool.

## NEX configuration

kinnay's `nexwiiu.json` entry:

| Field | Value |
|---|---|
| `id` | 269676800 = `0x1012f100` |
| `aid` | 1407375153230080 = `0x0005_0000_1012f100` (title ID) |
| `key` | `4d324052` (access key) |
| `branch` / `build` | `origin/project/appsp` / `3_4_24_4_0` → NEX **3.4.24** |

## Game server IDs — all regions

A Wii U game server ID is the low 32 bits of the title ID. kinnay's database
lists one. The RPX contains **three** title ID strings, contiguous in
`.rodata` just before the language-suffix table (`EN/ FR/ GE/ ...`):

```
0005000010144D00
000500001012F100   <- kinnay's entry
0005000010144E00
```

| Game server ID | Decimal |
|---|---:|
| `10144d00` | 269503744 |
| `1012f100` | 269676800 |
| `10144e00` | 269504000 |

Which ID is which region was not determined (not needed: the server treats
them identically). **NASC / the token issuer must map all three IDs to this
server**, otherwise the game only works in the region(s) that are mapped.
Mapping them is deployment, not code: this process never inspects the ID.

Also in the RPX: the platform tag `NEX_3_4_7AWSJ` (the NEX SDK tag; `AWSJ` is
the Japanese product code prefix) and `AcquireNexServiceToken` /
`GameID:%08x`, i.e. the standard NASC → nex_token → PRUDP flow.

## Linked protocol families

NEX is statically linked. The DDL declarations present in the RPX:
TicketGranting, SecureConnection, Utility, MatchmakeExtension, MatchMaking(Ext),
NAT Traversal, Ranking, DataStore (+ the usual Health / Monitoring /
Notification / ServiceItem / AccountManagement stubs). A linked client
library does not prove the game calls it, so the server registers the set a
retail game is known to need (see coverage doc) and logs every RMC call
(`protocol=0x.. method=0x..`) so the real usage shows up on first console run.

## Version-dependent wire choices (all unverified on console)

| Setting | Chosen | Why / how to flip |
|---|---|---|
| `LegacyConnectionSignature` | `true` | 3.4.x siblings (Trine 2, Mario & Sonic) need it; symptom of wrong value is error 106-0502 |
| `UseStructureHeader` | `false` | same siblings write no structure-header version byte; symptom of wrong value is "Structure content length longer than data size" on LoginEx |
| Ranking library | 3.6.0 | needed for `RankingRankData.UpdateTime` on the 3.4.x titles |
| MatchMaking library | default (3.4.24) | 3.4.13 siblings use the pre-3.4 `MatchmakeSession` layout; `PN_WIISPORTSCLUB_MM_LEGACY=1` pins 3.3.0 if this build does too |
