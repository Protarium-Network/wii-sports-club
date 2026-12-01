# Wii Sports Club (Wii U) — NEX server

A preservation-oriented NEX server for the Wii U title **Wii Sports Club**
(Nintendo, 2013). It speaks the game's PRUDP authentication and secure
protocols so online play (matchmaking), rankings and shared data can work
again after the official servers went away.

Built on the [Pretendo Network](https://github.com/PretendoNetwork) NEX
libraries (`nex-go`, `nex-protocols-go`, `nex-protocols-common-go`) and
[kinnay's NEX documentation](https://kinnay.github.io/), the same stack as
this org's other Wii U servers. `internal/nex-protocols-common-go-patch/` is a
vendored fork carrying the DataStore/S3 changes.

Evidence for every constant: [RECON.md](RECON.md). Per-protocol status:
[PROTOCOL_COVERAGE.md](PROTOCOL_COVERAGE.md).

> **Status: builds, boots, connects to Postgres and listens. Not yet tested on
> a console.** The wire settings are inherited from the NEX 3.4.x sibling
> servers and are flagged in RECON.md as the first things to flip if the
> console errors out.

## Configuration

| Field | Value |
|---|---|
| Access key | `4d324052` (kinnay `nexwiiu.json`) |
| NEX version | `3.4.24` (`origin/project/appsp`, build `3_4_24_4_0`) |
| Game server IDs (all regions) | `10144d00`, `1012f100`, `10144e00` — read from the RPX |

The game server ID is the low 32 bits of the title ID, and the RPX contains
three of them. Your NASC / `nex_token` layer **must map all three to this
server**; otherwise only the mapped region(s) can connect. The server process
itself does not look at the ID.

## Scope

Ticket Granting, Secure Connection, Utility, NAT Traversal, MatchMaking +
MatchMakingExt + MatchmakeExtension, Ranking (generic Postgres store) and
DataStore (Postgres + optional S3). Every RMC call is logged
(`protocol=0x.. method=0x..`), which is the quickest way to learn what the
game really uses.

```
console ── LoginEx ───────────▶ authentication server  :27900
        ◀─ ticket + secure address
        ── ticket, Register ─▶ secure server          :27901  ── PostgreSQL (+ S3)
```

## Running

```bash
cp .env.example .env                     # LOCAL_MODE=1 by default
cp settings.example.json settings.json   # your console's PID + NEX password
docker compose up --build
```

Local mode has no account server: NEX passwords come from `settings.json` and
the login token is accepted unconditionally — isolated networks only. For a
shared deployment set `PN_WIISPORTSCLUB_LOCAL_MODE=0` plus
`PN_WIISPORTSCLUB_NEX_TOKEN_AES_KEY` (64 hex) and
`PN_WIISPORTSCLUB_NEX_PASSWORD_SECRET` (≥32 bytes hex), matching your account
server.

`PN_WIISPORTSCLUB_SECURE_HOST` is the address consoles are sent to and **must
be short (~15 chars)**: the retail binary truncates it.

Without Docker: export the variables from `.env.example`, then
`go build -o wsc-nex . && ./wsc-nex`.

Optional knobs: `PN_WIISPORTSCLUB_MM_LEGACY=1` (pin MatchMaking to the
pre-3.4 layout), `PN_S3_*` (DataStore uploads).

## Tools

`tools/rpx_dump.py` inflates an RPX so you can grep it. Bring your own RPX;
none is distributed.

## License

AGPL-3.0, see [LICENSE](LICENSE) and [NOTICE](NOTICE). No proprietary Nintendo
code or assets are included.
