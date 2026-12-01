# Protocol coverage

What this server implements for **Wii Sports Club** (Wii U), and how sure we
are. Nothing here is console-verified yet. See [RECON.md](RECON.md).

## Authentication endpoint (`PN_WIISPORTSCLUB_AUTH_PORT`)

| Protocol | Coverage |
|---|---|
| Ticket Granting | Login / LoginEx / RequestTicket via the common handler; `ValidateLoginData` accepts the account-server token (anything, in local mode). Raw `LoginEx` parameters are dumped to stdout for wire-format checks. |

## Secure endpoint (`PN_WIISPORTSCLUB_SECURE_PORT`)

| Protocol | Coverage |
|---|---|
| Secure Connection | stock, insecure `Register` enabled |
| Utility | stock |
| NAT Traversal | stock |
| MatchMaking / MatchMakingExt | common `MatchmakingManager` (Postgres) |
| MatchmakeExtension | stock common handlers; `Cleanup*` callbacks set to no-ops so `AutoMatchmake*Postpone` do not fail |
| Ranking | Postgres-backed generic store (`wiisportsclub_*` tables): range / user / near modes, upload score, common data. Category numbers and score semantics are not tuned to this title. |
| DataStore | Postgres object store, S3 presigned upload/download via the vendored fork in `internal/`; `GetRatings` returns empty slots. Uploads need `PN_S3_ENDPOINT`; reads work without it. |

Anything the game calls that is not listed returns the library default
(`Core::NotImplemented`); the per-call log line names it.
