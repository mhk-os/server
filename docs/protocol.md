# MHK:OS online protocol

Binary protocol between Moorhuhn Kart: Open Source (Unity client, `Packages/org.mhkose.sdk/Runtime/Online`) and
`mhk-server`. This file is the contract: the Go codec (`internal/wire`, `internal/proto`) and the C# codec must match it
byte for byte. Change both sides and this file together; bump `Protocol` for incompatible changes.

## Transport

- **Control connection**: one TCP connection per client, URI `tls://host:port` (TLS 1.2+, the server certificate must
  validate against the system roots) or `tcp://host:port` (plaintext). Default port **7350**.
  - Clients refuse plaintext unless the host is `localhost`, a loopback address or a private/link-local address
    (10/8, 172.16/12, 192.168/16, 169.254/16, fc00::/7, fe80::/10). Passwords never cross the internet unencrypted.
  - Default endpoint: editor and unstamped builds (`BuildInfo.Number == 0`) `tcp://localhost:7350`, release builds
    `tls://mhk-os.svit.ac:7350`. Overrides: command line `-server <uri>`, then `UserSettings.onlineServer`.
  - A bare `host[:port]` means `tls://` unless the host qualifies for plaintext, then `tcp://`.
- **Realtime**: UDP on the server's `udpPort` (announced in `HelloOk`), phase 3. Specified in its own section later.

## Frames

Every frame is `u32 length` (little-endian, number of bytes that follow) and then:

| Field  | Type | Meaning |
|--------|------|---------|
| `kind` | u8   | 0 = request (client→server), 1 = response (server→client), 2 = push (server→client), 3 = notify (client→server, never answered) |
| `type` | u16  | message type (table below); a response carries the type of its request |
| `id`   | u32  | request id chosen by the client: non-zero, unique among its requests in flight; echoed by the response; 0 for push and notify |
| body   | …    | message payload |

A **response** body starts with `u16 status`. Status 0 (`Ok`) is followed by the response payload of the message;
any other status is followed by `string message` (English, shown to the player).

Limits: a frame longer than **64 KiB** before login or **16 MiB** after login makes the receiver close the
connection. A request with an unknown `type` is answered with `Unsupported`.

Bodies are **append-only**: newer protocol revisions only add fields at the end, readers ignore trailing bytes.

## Primitive encoding

| Type | Encoding |
| ------ | ---------- |
| `u8 u16 u32 u64 i32 i64` | fixed width, little-endian, two's complement for signed |
| `f32` | IEEE 754 binary32, little-endian; NaN and ±Inf are invalid unless a field says otherwise |
| `bool` | u8, 0 or 1 (anything else is invalid) |
| `varuint` | unsigned LEB128, at most 5 bytes, value ≤ 2^31−1 (lengths and counts) |
| `string` | `varuint byteLength` + UTF-8 bytes. Invalid UTF-8 is invalid. Each field has a max byte length (default 256) |
| `bytes` | `varuint length` + raw bytes, max length per field |
| `list<T>` | `varuint count` + items, max count per field |
| `time` | i64 Unix milliseconds UTC |

A malformed body (truncated, over a limit, invalid value) is answered with `BadRequest` (requests) or ignored
(notify). The server closes connections that keep sending malformed frames.

## Status codes (u16)

| Code | Name | Meaning |
| ------ | ------ | --------- |
| 0 | `Ok` | |
| 1 | `BadRequest` | malformed or invalid request |
| 2 | `NotLoggedIn` | the request needs a logged-in account |
| 3 | `InvalidCredentials` | wrong username or password |
| 4 | `UsernameTaken` | |
| 5 | `InvalidUsername` | does not follow the username rules |
| 6 | `InvalidPassword` | does not follow the password rules |
| 7 | `RateLimited` | too many attempts, try later |
| 8 | `AccountDisabled` | disabled by a moderator; message holds the reason |
| 9 | `VersionMismatch` | protocol version differs: update the game |
| 10 | `NotFound` | |
| 11 | `Forbidden` | logged in but not allowed (e.g. not a moderator) |
| 12 | `TooLarge` | payload over a limit |
| 13 | `ServerError` | unexpected server failure |
| 14 | `SessionInvalid` | session token unknown, expired or revoked: log in again |
| 15 | `Unsupported` | unknown message type |

## Message type ranges

| Range | Area |
| ------- | ------ |
| 1–15 | connection |
| 16–63 | accounts |
| 64–127 | moderation (phase 2/3) |
| 128–255 | time trials, leaderboards, ghosts (phase 2) |
| 256–511 | lobbies (phase 3) |
| 512–767 | race control over TCP (phase 3) |

Push types use their own numbering in the same ranges (kind distinguishes them).

## Versions and track variants

- **Rules version** (`RulesVersion.Current`, `Hello.rulesVersion`): what every race shares (physics, race rules of
  `GameConfig`, the kart root chassis). The game bumps it rarely; clients of different rules versions never race
  together and their records never mix.
- **Content versions**: race tracks, karts, battle arenas and track overlays carry a content version (int ≥ 1) that
  their pack bumps when a change alters lap times for identical inputs. Pack manifests list those of tracks, arenas
  and karts (see "Content agreement"); ghosts record the track's (the variant's, below) and the kart's (see "Time
  trials"). Overlays and track options are not in the manifests: clients refuse uploads and lobbies themselves when
  a mod replaces a variant's option or overlay (by id, or another pack's overlay for the same track and option).
- **Variant keys**: a track variant is the set of options (direction, time of day, weather, … one per modifier)
  that differ from the track's defaults, as option ids, lowercase, ordered by modifier order then modifier id, joined
  by `+`; `""` is the track's default variant (examples: `core.reverse`, `core.night+core.rain`). A variant's
  version is the track's content version plus the bumps of its selected overlays:
  `track.contentVersion + Σ(overlay.contentVersion − 1)`. The server checks the syntax only, wherever a variant is
  sent: empty, or 1–8 distinct tokens of 1–64 characters of `[a-z0-9_.-]` joined by `+`, at most 128 characters in
  all (`string ≤ 128` on the wire). Which options a track offers is client content.

## Connection

### Hello (request 1)

Must be the first request of a connection; anything else first closes the connection.

| Field | Type | |
| ------- | ------ | - |
| magic | u32 | `0x4F4B484D` (bytes `M H K O`) |
| protocol | u16 | **7** |
| gameCommit | string ≤ 40 | `BuildInfo.Commit` |
| gameBuild | i32 | `BuildInfo.Number` |
| rulesVersion | i32 | `RulesVersion.Current` |
| modApi | i32 | `ModSdk.ApiLevel` |
| platform | string ≤ 32 | `Application.platform` name |

Lobbies, pack manifests and time-trial boards are per rules version (see "Versions and track variants").

Response `HelloOk`:

| Field | Type | |
| ------- | ------ | - |
| protocol | u16 | server protocol |
| serverVersion | string ≤ 64 | build label of the server |
| udpPort | u16 | realtime port, 0 = none |
| serverTime | time | |

Status `VersionMismatch` when `protocol` differs (message tells the player to update).

### Ping (request 2)

Request `clientTime: time`; response `clientTime: time` (echo), `serverTime: time`. Clients ping every **15 s**;
the server closes a connection that sent nothing for **45 s**. Clients reconnect with backoff (1, 2, 4, 8, 15, 30 s)
and resume their session with `Resume`.

### Push: Disconnect (push 1)

`status: u16`, `message: string`. The server is closing the connection (account disabled, session revoked, server
shutting down). The client does not reconnect automatically after `AccountDisabled` or `SessionInvalid`.

## Accounts

Rules (server-enforced, clients pre-check for messages):

- **Username**: 3–20 characters of `A–Z a–z 0–9 _ . -`, first and last a letter or digit. Unique case-insensitively;
  the account keeps the case it was registered or renamed with (`ChangeUsername`). Reserved: `admin`,
  `administrator`, `moderator`, `mod`, `system`, `server`, `root`, `mhk`, `mhkos`, `mhk-os`, `anonymous` and every
  name starting with `anon-` (anonymous accounts, see `DeleteAccount`).
- **Password**: 8–128 characters (Unicode code points), not equal to the username ignoring case. Stored as argon2id.
- **Country**: ISO 3166-1 alpha-2 (`DE`, `SK`, …) looked up from the registration IP (GeoIP database, `""` when
  unknown). The player may choose another one; choosing `""` returns to the IP-detected country.
- Registration needs only username + password (the client asks for the password twice). No e-mail, no recovery.

### Structures

`Account`:

| Field | Type | |
| ------- | ------ | - |
| id | u64 | |
| username | string ≤ 20 | |
| country | string ≤ 2 | effective country, `""` = unknown |
| countryFromIp | bool | true while the country is the IP-detected one |
| role | u8 | 0 = player, 1 = moderator, 2 = anonymous (see `DeleteAccount`; only moderators see it, in `ModGetAccount`) |
| created | time | |

`Session`:

| Field | Type | |
| ------- | ------ | - |
| token | string ≤ 128 | opaque; the client stores it and sends it with `Resume` |
| expires | time | sliding: every `Resume` extends it to now + 90 days |
| account | Account | |

### Register (request 16)

`username: string ≤ 64`, `password: string ≤ 512` → `Session`. Errors: `InvalidUsername`, `InvalidPassword`,
`UsernameTaken`, `RateLimited` (3 registrations per IP per hour).

### Login (request 17)

`username: string ≤ 64` (any case), `password: string ≤ 512` → `Session`. Errors: `InvalidCredentials`,
`AccountDisabled` (message = reason), `RateLimited` (10 failures per 10 min per IP, and per username).

### Resume (request 18)

`token: string ≤ 128` → `Session` (same token, new expiry, current account data). Errors: `SessionInvalid`,
`AccountDisabled`.

### Logout (request 19)

Empty → empty. Revokes the session of this connection; the connection stays open, logged out.

### SetCountry (request 20)

`country: string ≤ 2` (`""` or two letters A–Z of a known ISO 3166-1 code) → `Account`. Needs login.

### DeleteAccount (request 26)

`password: string ≤ 512`, `deleteRuns: bool` → empty. Needs login. Deletes the logged-in account for good (GDPR):

- A wrong password answers `InvalidCredentials` ("Wrong password.") and counts toward the `Login` failure limits
  (per IP and per username); while they block, `RateLimited`.
- The account's time-trial runs move to a new **anonymous account** (role 2, username `anon-` + 10 lowercase hex
  digits, none is created when there are no runs). Anonymous accounts never log in, are in no list or ranking,
  `GetProfile`/`GetProfiles`/`PlayerRuns` treat them as unknown (`PlayerRuns` still answers moderators), and every
  `RunEntry` of theirs carries username `Anonymous` and country `""`. Their runs stay ranked: one leaderboard row per
  anonymous account, like any account; the leaderboard username filter matches `Anonymous`.
- With `deleteRuns` the moved runs are also hidden as if a moderator had hidden them, with reason
  `Deleted by the player` and marked as deleted by their owner (`RunHiddenReason.deletedByOwner`). Moderators still
  see them and may unhide them.
- Everything else of the account is deleted: sessions, score, achievements, reports, cheat kicks. The moderation
  audit log keeps an entry "account deleted by the player" with the old username. The
  username is free again right away.
- The account's other connections get push `Disconnect(SessionInvalid, "This account was deleted.")`; this
  connection stays open, logged out.

### ChangeUsername (request 29)

`username: string ≤ 64` → `Account` (renamed). Needs login. The new name follows the `Register` rules: errors
`InvalidUsername` (message = the rule) and `UsernameTaken`; a case-only change of one's own name is allowed, the
exact current name changes nothing (answers the account, counts toward no limit). `RateLimited` ("You have changed
your username too often. Please try again later.") after **3 changes per account within 30 days** (case-only changes
count); the server counts them in the audit log, so restarts keep them.

- The old name is free again right away and no longer logs in; the moderation audit log gets an entry
  `account.rename` (actor and target the account, target ref the new name, reason "username changed by the player
  from <old> to <new>").
- Every list shows the new name at once: profiles, `ListPlayers` (and its search), `ScoreLeaderboard`, leaderboards
  (and their username filter), `PlayerRuns`, `MyRuns`. Runs belong to the account, not to a name: existing runs list
  under the new name. The `playerName` signed into ghost files stays what it was at recording (files are never
  rewritten); clients show the `RunEntry` username for downloaded runs.
- The lobby or room the player is in pushes `LobbyState` with the new name in its member list and last results. A
  race already running keeps the name it started with (its grid, results and the room name a private room got from
  its owner's name are not changed).
- The account's other connections get push `AccountUpdated` with the renamed `Account`; sessions that are not
  connected see it on their next `Resume`.

### Push: AccountUpdated (push 16)

`Account`: the logged-in account changed on another connection (`ChangeUsername`). Clients replace their account
data; older clients ignore the unknown push and get the change with their next `Resume`.

## Profiles and score

Every account has a public mini-profile. **Score** grows with online races (race sets, battle sets, championship
rooms): after each race with at least **two human racers** the server adds the race's points (the position points
of `RaceResultRow.points`: 15, 12, 10, 8, 7, 6, 5, 4, 3, 2 for places 1–10, finished or DNF, nothing for later places)
to the score of every human racer; places count AI karts like humans. A race with one human (against AI or alone)
awards nothing, AI drivers have no score, kicked racers get nothing. The same race also counts `races` (every human
who raced it, whatever the outcome), `wins` (position 1, finished) and `podiums` (position 1–3, finished). **Rank** =
1 + the number of accounts with a higher score, among
accounts with score > 0 that are not disabled (equal scores share a rank); 0 = unranked (score 0 or disabled).
**Last active** is the last login, resume or end of a logged-in connection; `online` is true while the account has a
logged-in connection. A player may take their profile off the players list (`ListPlayers`, default: listed); it stays
reachable everywhere their name appears (lobbies, leaderboards, rankings). Disabled accounts appear in no list and
are `NotFound` for everyone except moderators. Anonymous accounts (see `DeleteAccount`) appear in no list or ranking
and are `NotFound` for everyone.

**Playtime** is the account's total of the `playtime.s` achievement counter (see "Achievements"): the seconds the
game ran in the foreground on every device that synced to the account, including play on a device before logging
in; 0 = none synced. The server reads no other achievement stat. It is not a `PlayerSummary` field, so lists of
summaries keep their layout: every response carrying summaries (`ListPlayers`, `GetProfiles`, `GetProfile`,
`ScoreLeaderboard`) ends with `playtimes: list<u64>`, the playtime of each of its summaries in the order they appear
(the list, then `mine` when present). A body that ends before `playtimes` (an older server) has no playtimes; a
list of another length is invalid.

`PlayerSummary`:

| Field | Type | |
| ------- | ------ | - |
| accountId | u64 | |
| username | string ≤ 20 | |
| country | string ≤ 2 | |
| role | u8 | 0 = player, 1 = moderator |
| created | time | registration |
| lastActive | time | 0 = never |
| online | bool | |
| score | u32 | |
| rank | u32 | 0 = unranked |

`PlayerProfile`:

| Field | Type | |
| ------- | ------ | - |
| player | PlayerSummary | |
| listed | bool | shown in `ListPlayers` |
| races | u32 | online races raced |
| wins | u32 | |
| podiums | u32 | |
| ttRuns | u32 | visible uploaded time-trial runs |
| ttBoards | u32 | boards with a visible run |
| ttBestRank | u32 | best board rank of any of its runs (as `RunEntry.rank` outside leaderboards), 0 = none |
| disabled | bool | moderators only, else false |
| disabledReason | string ≤ 256 | moderators only, else `""` |
| cheatKicks | u32 | moderators only, else 0 |
| hiddenRuns | u32 | moderators only, else 0 |
| flaggedRuns | u32 | runs with flags ≥ 1; moderators only, else 0 |
| playtimes | list<u64> | one item: the player's playtime (see above) |

| Type | Name | Request | Response |
| ------ | ------ | --------- | ---------- |
| 21 | SetProfileListed | `listed: bool` | empty. Needs login |
| 22 | ListPlayers | `offset: u32`, `limit: u16` (1–100), `search: string ≤ 20` (case-insensitive username substring, `""` = all), `sort: u8` (0 newest registration first, 1 username A–Z) | `total: u32`, `list<PlayerSummary>`: listed accounts only, `playtimes` |
| 23 | GetProfiles | `list<u64> ≤ 100` (account ids) | `list<PlayerSummary>` of the ids that exist (any order; unknown and, for non-moderators, disabled ids are left out), `playtimes`. For names shown in lists (rank next to the name) |
| 24 | GetProfile | `accountId: u64` | `PlayerProfile` (`NotFound` when unknown, or disabled for a non-moderator) |
| 25 | ScoreLeaderboard | `offset: u32`, `limit: u16` (1–100), `search: string ≤ 20` | `total: u32` (rows after the search), `list<PlayerSummary>` ranked (rank, then username), `hasMine: bool`, then `mine: PlayerSummary` when `hasMine` (the logged-in account, when ranked), `playtimes` |

None but `SetProfileListed` needs login.

## Achievements

Achievements are defined by the game and its mods; the server knows nothing about them but ids (it only reads the
`playtime.s` counter for the profiles' playtime, see "Profiles and score"). It stores, per account, the **stats** the
game counts and the achievements it unlocked, so progress follows the player across devices and survives
uninstalling a mod (whatever the game no longer shows stays stored).

- **Ids**: stat ids 1–64, set items and achievement ids 1–96 characters of `A–Z a–z 0–9 _ . -`, compared exactly
  (case-sensitive). Anything else is `BadRequest`.
- **Counter** stats add up: a sync sends the delta since the last successful sync (u32), the server keeps the u64
  total. **Maximum** stats keep the highest value ever sent (u32). **Set** stats are sets of item ids (e.g. finished
  track ids); a sync sends items to add, nothing is ever removed. **Unlocked** achievements keep the earliest unlock
  time sent; times in the future count as now, times ≤ 0 are `BadRequest`.
- **Caps per account**: 500 stats (counters, maxima and set stats together), 5000 set items over all sets, 2000
  unlocked achievements. A sync that would exceed one is refused whole with `BadRequest`.

### SyncAchievements (request 27)

Needs login. Request:

| Field | Type | |
| ------- | ------ | - |
| counters | list<(stat: string ≤ 64, delta: u32)> ≤ 256 | added to the account totals (a stat listed twice adds both) |
| maxima | list<(stat: string ≤ 64, value: u32)> ≤ 256 | |
| sets | list<(stat: string ≤ 64, items: list<string ≤ 96> ≤ 2000)> ≤ 64 | items to add |
| unlocked | list<(id: string ≤ 96, at: time)> ≤ 2000 | |

Response, the account's whole merged progress, every list sorted by id (byte order):

| Field | Type | |
| ------- | ------ | - |
| counters | list<(stat: string ≤ 64, value: u64)> ≤ 500 | totals |
| maxima | list<(stat: string ≤ 64, value: u32)> ≤ 500 | |
| sets | list<(stat: string ≤ 64, items: list<string ≤ 96> ≤ 5000)> ≤ 500 | full sets, items sorted |
| unlocked | list<(id: string ≤ 96, at: time)> ≤ 2000 | earliest times |

An empty request just fetches. The merge is atomic per request (a refused request stores nothing); syncs of one
account apply one after another. A client keeps the deltas it sent until the response arrives and sends them again
after a failure other than `BadRequest`; only a response lost after the server applied the request counts them twice.

### AchievementShares (request 28)

`ids: list<string ≤ 96> ≤ 2000` → `players: u32`, `list<(id: string ≤ 96, unlocked: u32)> ≤ 2000`. No login needed.
`players` counts the accounts that ever sent `SyncAchievements` (disabled and anonymous accounts excluded),
`unlocked` how many of them unlocked the achievement; a client shows `unlocked / players` as the share of players.
With ids the answer lists each requested id once, in request order, 0 when nobody unlocked it; an empty list asks
for the 2000 most unlocked achievements (most first, ties by id).

## Time trials (phase 2)

### Concepts

- **Run**: one uploaded ghost file (`.mhkghost`, the game's own format, see the game repo
  `Packages/org.mhkose.sdk/Runtime/Ghosts/GhostFile.cs`, `GhostHeaderCodec.cs`, `GhostBodyCodec.cs`,
  `GhostChannelCodec.cs`). The server parses and validates the whole file; the owner is the uploading account, never
  the `playerName`/`playerId` inside the file, and runs show the account's current name (see `ChangeUsername`).
  Identified by `runId` (u64). The file's header `id` (32 hex) is unique across the server: the same account
  uploading it again gets the existing run back (`duplicate`), another account gets `Forbidden`.
- **Versions** (see "Versions and track variants"): a ghost header records the run's `rulesVersion`, `trackVersion`
  (the version of the run's track variant) and `kartVersion`.
- **Board**: runs that are comparable: same `trackId` (case-insensitive), `trackVersion`, `variant`, `laps`,
  `engineClass` (0–4) and `rulesVersion`. A new version of any of these starts a new board; older boards stay
  browsable ("archived" in the client: a board whose versions differ from the client's installed content).
- **Ranked runs**: a run is ranked when it is visible (not hidden, see below) and **current**: its `kartVersion` is
  the highest `kartVersion` ever uploaded for its `kartId` (case-insensitive) on any board. Once a kart's new version
  is uploaded, every run of an older version of that kart leaves leaderboards, ranks, personal bests and board
  statistics for good (also for moderators); such runs stay downloadable and are listed by `MyRuns`/`PlayerRuns`
  with `rank` 0 and `hidden` false. Uploads of an outdated kart version are accepted and never ranked.
- A leaderboard lists **every ranked run** on the board (an account may appear several times), fastest `finishMs`
  first, ties by earlier upload, filtered as requested, ranked from 1.
- **Flags**: game clients validate ghosts while they play back and report what they detect (`ReportRun`). `flags` =
  number of distinct accounts that reported the run. Reports from accounts that were ever kicked from a race for
  cheating, and reports on one's own run, are accepted and ignored. Nothing is hidden automatically. **Only
  moderators see flags**: every `RunEntry` and `ReportRun` answer carries `flags` 0 for anybody else.
- **Hidden**: a moderator hid the run, its player deleted it with their account (`DeleteAccount` with `deleteRuns`,
  reason `Deleted by the player`), or the owner's account is disabled. Hidden runs are excluded for everyone except
  moderators, who list them with `ModListHidden` (the game's Hidden tab) or see them with `hidden` set when they ask
  for `includeHidden`; `RunHiddenReason` tells why. Nothing a moderator does is permanent; only the sysadmin CLI
  deletes.
- **Anonymous runs**: the runs of a deleted account belong to an anonymous account (see `DeleteAccount`) and show
  username `Anonymous`, country `""`.

### Upload validation (server)

Rejected with `BadRequest` and a message naming the problem when any check fails:

- compressed size ≤ 8 MiB, inflated size ≤ 48 MiB (GZip), magic `MHKG`, format version (u16) **2** (any other
  version is rejected), header and body block lengths within the inflated data, no trailing garbage beyond the two
  blocks;
- header fields, in order (strings are .NET `BinaryWriter` strings: 7-bit encoded byte length, UTF-8): `id` string,
  `gameBuild` string, `rulesVersion` i32, `playerName` string, `playerId` string, `dateUtcTicks` i64, `trackId`
  string, `trackPackId` string, `trackPackVersion` string, `trackVersion` i32, `variant` string, `kartId` string,
  `kartVersion` i32, `characterId` string, `engineClass` i32, `engineClassLabel` string, `laps` i32, `tickSeconds`
  f32, `speedScale` f32, `finishTime` f32, lap time count i32 + that many f32 `lapTimes`, `frameCount` i32, and
  only when the driver wore cosmetics a cosmetic count u8 ≤ 8 + that many `Cosmetic` (`id` string, `color` u8 × 4,
  see "Content agreement"), which games before cosmetics never read;
- header: `id` 32 hex chars; `trackId`, `trackPackId`, `kartId`, `characterId` and every cosmetic `id` 1–96 chars
  of `[A-Za-z0-9_.-]`;
  `rulesVersion`, `trackVersion` and `kartVersion` ≥ 1; `variant` a valid variant key (see "Versions and track
  variants"); `engineClass` 0–4; `laps` 1–100 and equal to the lap time count;
  `tickSeconds` within 1e-6 of 1/60 … 1/30 (any `1/n`, n = 30…240); `finishTime` > 0 and < 3 h; every lap time
  > 0; `sum(lapTimes) ≤ finishTime + 0.05 s` and the run-up from the grid to the first line crossing
  `finishTime − sum(lapTimes)` ≤ 60 s; `speedScale` finite and > 0; `frameCount` > 0,
  ≤ (finishTime + 10 s) / tickSeconds and ≥ finishTime / tickSeconds; all floats finite;
- body: effect string table ≤ 4096 entries of ≤ 128 bytes, every channel decodes exactly `frameCount` values,
  positions finite and within ±100 km, events ≤ 1,000,000 with valid kinds, effect indexes in range and times within
  [−10 s, finishTime + 10 s];
- the account uploaded ≤ 30 runs in the last hour (`RateLimited` otherwise).

Then the uploading **connection's** content announcement (`ContentHello` plus every requested manifest, see
"Content agreement") decides whether the run's header values may be used. An upload of a ghost already stored for
the same account answers `duplicate` before these checks. All refusals but the first are `Forbidden`:

- The announcement is incomplete (no `ContentHello` on this connection yet, or manifests still owed): `BadRequest`
  "Your game hasn't sent its content yet. Try again in a moment." Clients announce first and retry.
- The header `rulesVersion` differs from the announced one.
- One of `kartId`, `characterId` (kind 3) and `trackId` (kind 1 or 8) is **replaced** on this connection: an announced
  pack P lists an item of that kind and id whose pack (`PackOf(id)`, the text before the first dot) is not P ("This
  run uses <id> replaced by <P>. Runs with modified content can't be uploaded.").
- The announced manifest of `PackOf(trackId)` lists the track neither as a race track (kind 1) nor as a raceable arena
  (kind 8), or lists it with a version **above** the header `trackVersion` (a header version above the item's is
  fine: the variant's overlays add their bumps).
- The announced manifest of `PackOf(kartId)` does not list the kart, or lists it with a version **other than** the
  header `kartVersion`.

These checks see what is enabled at upload time, not what the run was recorded with; viewers' ghost validation is
the backstop for that.

### Structures

`BoardInfo`:

| Field | Type | |
| ------- | ------ | - |
| boardId | u64 | |
| trackId | string ≤ 96 | |
| trackVersion | i32 | |
| variant | string ≤ 128 | variant key, `""` = default variant |
| engineClass | u8 | |
| laps | u8 | |
| rulesVersion | i32 | |
| players | u32 | accounts with a ranked run |
| bestMs | i32 | fastest ranked finish, 0 when none |
| lastUpload | time | newest ranked upload, 0 when none |

`RunEntry`:

| Field | Type | |
| ------- | ------ | - |
| runId | u64 | |
| rank | u32 | position in the requested (filtered) leaderboard, elsewhere among the ranked runs of its board; 0 when not ranked (hidden or outdated kart version) |
| accountId | u64 | |
| username | string ≤ 20 | |
| country | string ≤ 2 | |
| finishMs | i32 | |
| bestLapMs | i32 | |
| lapMs | list<i32> ≤ 100 | |
| kartId | string ≤ 96 | |
| kartVersion | i32 | header `kartVersion` |
| characterId | string ≤ 96 | |
| ghostId | string ≤ 32 | header `id` |
| recorded | time | header date |
| uploaded | time | |
| flags | u32 | distinct reporters; 0 unless the asking account is a moderator |
| hidden | bool | only ever true for moderators |
| fileSize | u32 | compressed bytes |
| boardId | u64 | |
| trackId | string ≤ 96 | the board's track |
| engineClass | u8 | the board's engine class |
| trackVersion | i32 | the board's track version |
| variant | string ≤ 128 | the board's variant |
| laps | u8 | the board's laps |
| rulesVersion | i32 | the board's rules version |

`LeaderboardFilter`:

| Field | Type | |
| ------- | ------ | - |
| username | string ≤ 20 | case-insensitive substring, `""` = any |
| country | string ≤ 2 | `""` = any |
| continent | string ≤ 2 | `AF AN AS EU NA OC SA`, `""` = any |
| kartId | string ≤ 96 | `""` = any |
| characterId | string ≤ 96 | `""` = any |
| includeHidden | bool | honoured for moderators only |

A kart/character (or any other) filter narrows the list before ranking: ranks are positions in the filtered list.

### ListBoards (request 128)

`trackId: string ≤ 96`, `engineClass: u8` (255 = any), `rulesVersion: i32` (0 = any), `variant: string ≤ 128`
(`*` = any; anything else, `""` included, must be a valid variant key and matches exactly, `BadRequest` otherwise)
→ `list<BoardInfo> ≤ 200`, most recent ranked upload first. No login needed.

### GetLeaderboard (request 129)

`boardId: u64`, `offset: u32`, `limit: u16` (1–100), `filter: LeaderboardFilter` →
`total: u32` (rows in the filtered list), `entries: list<RunEntry>`, `hasMine: bool`, then `mine: RunEntry` when
`hasMine` (the logged-in account's best ranked run matching the filter, with its rank). No login needed.
`includeHidden` adds hidden runs of current kart versions with rank 0; runs of outdated kart versions never appear.

### UploadRun (request 130)

`file: bytes ≤ 8 MiB` → `run: RunEntry` (rank among the ranked runs of its unfiltered board), `personalBest: bool`
(the run is now the account's best ranked run on its board), `duplicate: bool`. The run is filed under the board of
its header's (`trackId`, `trackVersion`, `variant`, `laps`, `engineClass`, `rulesVersion`); a `kartVersion` above
the highest seen for the kart makes the older versions' runs outdated. Needs login and the connection's
complete content announcement. Errors (see "Upload validation"): `BadRequest` (invalid file, content not announced
yet), `Forbidden` (ghost id uploaded by another account, other rules version, content not installed, other
version or modified), `RateLimited`.

### DownloadRun (request 131)

`runId: u64` → `run: RunEntry`, `file: bytes`. No login needed. Hidden runs are `NotFound` except for moderators.
Clients may keep many downloads in flight.

### ReportRun (request 132)

`runId: u64`, `reason: u8`, `atSeconds: f32` (ghost time of the detection), `detail: string ≤ 512` →
`flags: u32` (current count). Needs login. One report per account and run counts; repeating it updates nothing.

Reasons (u8): 1 `Speed` (above the kart's possible speed), 2 `Acceleration`, 3 `Teleport` (moved without a respawn
cut), 4 `WallClip` (inside static geometry), 5 `Flying` (airborne without cause), 6 `Checkpoints` (lap without
all checkpoints, wrong finish), 7 `LapTimes` (lap times disagree with the frames), 8 `Divergence` (re-simulation
from the recorded inputs ends elsewhere), 9 `Data` (inconsistent data), 255 `Other`.

### MyRuns (request 133)

`trackId: string ≤ 96` → `list<RunEntry> ≤ 500`: every run of the logged-in account on that track (all boards,
hidden ones included with `hidden` set), so the client can mark local ghosts as uploaded. Needs login.

### PlayerRuns (request 134)

`accountId: u64`, `offset: u32`, `limit: u16` (1–100) → `total: u32`, `list<RunEntry>`: the account's visible runs
on every board (moderators: hidden ones too, with `hidden` set), newest upload first; `rank` is the run's position
among the ranked runs of its board, 0 for hidden runs and outdated kart versions. `NotFound` when the account is unknown, or disabled or
anonymous for a non-moderator. No login needed.

### RunHiddenReason (request 135)

`runId: u64` → why the run is hidden. Needs login; answers moderators and the run's owner (`NotFound` for anybody
else, and for unknown runs; runs of anonymous accounts therefore answer moderators only).

| Field | Type | |
| ------- | ------ | - |
| hiddenAt | time | 0 = not hidden |
| moderator | string ≤ 20 | username of the moderator who hid it; `""` = the sysadmin, the player's own deletion, a disabled owner, or a moderator account deleted since |
| reason | string ≤ 256 | the moderator's reason, `Deleted by the player`, or the disable reason |
| deletedByOwner | bool | the player deleted it with their account (`DeleteAccount` with `deleteRuns`) |
| accountDisabled | bool | hidden because the owner's account is disabled (`hiddenAt` = when it was disabled, `reason` = why) |

A run hidden by a moderator or its player reports that; `accountDisabled` is only set for a run not hidden itself
whose owner is disabled.

## Moderation (phase 2)

All need a moderator account (`Forbidden` otherwise) and write the audit log. Moderators cannot disable moderator
accounts. `reason` is shown to the affected player where applicable.

| Type | Name | Request | Response |
| ------ | ------ | --------- | ---------- |
| 64 | ModHideRun | `runId: u64`, `reason: string ≤ 256` | empty |
| 65 | ModUnhideRun | `runId: u64` | empty |
| 66 | ModDisableAccount | `accountId: u64`, `reason: string ≤ 256` | empty (revokes the account's sessions, connected clients get push `Disconnect(AccountDisabled, reason)`) |
| 67 | ModEnableAccount | `accountId: u64` | empty |
| 68 | ModListFlagged | `offset: u32`, `limit: u16` (1–100), `includeHidden: bool` | `total: u32`, `list<RunEntry>` (flags ≥ 1, most flags first, then newest) |
| 69 | ModRunReports | `runId: u64` | `list<RunReport> ≤ 500` |
| 70 | ModGetAccount | `accountId: u64` | `ModAccountInfo` |
| 71 | ModListHidden | `boardId: u64` (0 = every board), `offset: u32`, `limit: u16` (1–100) | `total: u32`, `list<RunEntry>` (hidden runs, `hidden` set, most recently hidden first; runs of disabled accounts included) |

`RunReport`: `reporter: string ≤ 20`, `reason: u8`, `atSeconds: f32`, `detail: string ≤ 512`, `created: time`,
`counted: bool` (false when the reporter's reports are ignored).

`ModAccountInfo`: `account: Account`, `disabled: bool`, `disabledReason: string ≤ 256`, `runs: u32`,
`hiddenRuns: u32`, `cheatKicks: u32` (phase 3), `created: time`, `lastLogin: time`.

## Multiplayer (phase 3)

### Overview

- Up to **50 players** per lobby and up to **50 karts** per race: the humans plus AI drivers (see "AI drivers").
  Every client simulates its **own kart** (client authority over its own motion) and renders the other humans from
  UDP snapshots; one human's client, the AI host, simulates the AI karts and the others render them from its snapshots
  too. Kart-vs-kart contacts are resolved by each client against kinematic stand-ins of the karts it does not
  simulate.
- The server decides everything that has a single truth: lobby phases, which track, the GO instant, the AI drivers,
  item box pickups and item rolls, which items a racer (human or AI) holds, hit arbitration, finish order, points,
  kicks.
- Clients simulate projectiles locally from the use events; the server keeps them in sync by the **median** of the
  positions clients report and flags outliers.
- **Anticheat** (lobbies with anticheat on): every member races with identical content (see "Content agreement"),
  so each observer's own definitions are the racers'. Clients check other humans' motion with the plausibility engine
  (the ghost validator's core) and report; the server kicks on reports from enough distinct eligible observers and
  stores every report for moderators. Server-side checks (items held, pickup distance, projectile outliers, ignored
  hits) add strikes. Accounts that were ever kicked for cheating have their reports ignored forever. Nobody is banned
  by this; moderators can still disable accounts. AI karts are never struck themselves: what they do comes from the
  AI host, so the server checks the host's `AiStates` and counts reports about AI karts against the host (see "AI
  drivers").
- An anticheat-off lobby skips report processing, strikes and kicks; item and hit arbitration and the AI host's
  plausibility check still run so the race stays consistent.

### Eligibility and thresholds

| Rule | Value |
| ------ | ------- |
| observer RTT (UDP, server-measured) for a check or report to count | ≤ 200 ms |
| observed racer's RTT for a check or report to count | ≤ 200 ms, except Speed and Acceleration (any RTT: latency does not change those magnitudes, and a faked RTT must not shield them) |
| client: report a kart after | 3 strikes within 10 s from its own checks |
| server: kick a racer for cheating when within 15 s | distinct eligible reporters ≥ max(2, ⌈eligible observers / 2⌉) |
| eligible observers | other human racers in the race, RTT ≤ 200 ms, never kicked for cheating |
| server strikes (item use without holding it, pickup too far, projectile outlier, ignored forced hit, AI host replaced for implausible `AiStates` or AI cheat reports) | kick at 5 within 30 s |
| AI host: implausible `AiStates` | 15 rejected states within 5 s → the AI karts go to another human, the host gets a strike (once per 5 s while nobody can take over) |
| AI host: cheat reports about AI karts | within 15 s, distinct eligible reporters other than the host ≥ max(2, ⌈eligible observers of the host / 2⌉), over all AI karts → the AI karts go to another human, the host gets a strike |
| projectile outlier | > max(4 m, 3 × median absolute deviation) from the component-wise median, ≥ 3 reporters; never for an AI kart's projectile (corrected only) |
| unknown content | ≥ 2 distinct reporters about racer X → X leaves the race; exactly 1 reporter → the reporter leaves the race (desync); neither counts as cheating unless the item is absent from the stored manifest of X's announced pack version (fabricated) |

Hit claims and unknown-content reports about an AI slot are ignored; cheat reports about one count against the AI
host.

### Content agreement

Clients describe the gameplay content of every enabled mod pack as a **pack manifest**: `packId`, `commit`
(`ContentPack.version`), the client's `rulesVersion` and the items `(kind, id, version)` the pack registers, by the
**effective** definition (after load-order overrides). Kinds: 1 race track, 2 kart, 3 character, 4 powerup,
5 status effect, 6 cup, 7 battle arena (a track with the arena layout), 8 raceable arena (a track with the arena
layout that also hosts races). `version` is the item's content version: ≥ 1 for race tracks, karts, arenas and
raceable arenas (see "Versions and track variants"), 0 for the other kinds. The built-in `game`
pack is announced like any other pack, with the game build's commit as its `commit`; lobbies do not list it but its
items are lobby content.

The server stores **one manifest per (`packId`, `commit`, `rulesVersion`)**: the first one a client sends is kept and
decides for everybody announcing that pack version (ids and commits compare case-insensitively). `ContentHello`
announces `(packId, commit)` pairs; the server answers with the pack ids whose manifests it does not hold yet, and the
client sends those (`ContentManifests`). Manifests nobody asked for are ignored. Lobby requests need a complete
announcement (`BadRequest` "content not announced" otherwise); the latest complete announcement of an account counts
for its lobby and race checks. Votes for Random draw a random race track (race and Last Man Standing lobbies) or
arena (battle lobbies) of the lobby's packs that the manifests of every racing human list. A raceable arena (kind 8)
counts as a race track and as an arena wherever lobbies check track kinds (votes, `StartRace`, Random draws, custom
championship lists and owner cups).

**Overrides**: an announced pack P **replaces** every item it lists whose id belongs to another pack
(`PackOf(id)` ≠ P): by load order P's definition is the effective one. The server derives these from the announced
manifests.

A lobby's **content** = the items of its packs (plus the built-in `game` pack). Rules for joining (`JoinLobby`,
`QuickJoin`, `CreateRoom`, a member's `SetLoadout`, every member on `UpdateRoom`), in every lobby:

- the lobby's `rulesVersion`; every pack of it enabled (extra packs are fine; their items are not selectable
  there);
- no announced pack replaces an item of a lobby pack or of `game`: `BadRequest` "<P> replaces content of this lobby
  (<id>[, …][ and N more]). Everybody must race with the same content: disable it on the Mods screen to join." (the
  client checks the same before joining).

Anticheat lobbies additionally require identical content: the lobby's **content set**, the `commit` of each lobby
pack and of `game`, equals the member's announced commits (case-insensitive): `Forbidden` "Your version of <pack>
differs from this lobby's (update your mods or pick another lobby)." Public instances have the content set they are
keyed by; a private room's is its owner's at creation (and at each `UpdateRoom`) and stays when ownership passes.

**Cosmetics** (hats, capes and other items a driver wears) are purely visual and no content in this sense. Clients
never announce them, they never decide who may race together, and a pack that adds nothing but cosmetics changes
nothing here. A client sends the cosmetics it wears after the kart of `SetLoadout`. The server keeps the entries whose
ids are content ids (1 to 96 characters of `[A-Za-z0-9_.-]`), checks nothing else and passes them to every racer in
`RaceSetup`. A client shows the ids it has and skips the others. The wire form is `Cosmetic`, with
`id: string ≤ 96` and `color: u8 × 4` (r, g, b, a), at most 8 per racer. Both lists trail their bodies, so a client
without cosmetics sends and reads none and a server without them drops them. A time-trial ghost keeps the cosmetics
of its run at the end of its header (see "Upload validation").

### Public lobby categories (u8)

| # | Mode | Packs | Anticheat | AI |
| --- | ------ | ------- | ----------- | ---- |
| 1 | Races | mhk2, mhk3, mhke, mhkt | on | no |
| 2 | Races | mhk2, mhk3, mhke, mhkt | off | no |
| 3 | Races | mhk2, mhk3, mhke, mhkt, tincan | on | no |
| 4 | Races | mhk2, mhk3, mhke, mhkt, tincan | off | no |
| 5 | Battles | mhk2, mhk3, mhke, mhkt | on | no |
| 6 | Battles | mhk2, mhk3, mhke, mhkt | off | no |
| 7 | Battles | mhk2, mhk3, mhke, mhkt, tincan | on | no |
| 8 | Battles | mhk2, mhk3, mhke, mhkt, tincan | off | no |
| 9 | Races | mhk2 | on | no |
| 10 | Races | mhk2 | off | no |
| 11–20 | as category − 10 | | | fills every free slot |

Categories 11–20 are the AI versions of 1–10 (same mode, packs and anticheat; names end in "+ AI"): `maxAi` =
`maxPlayers` − 1, so AI karts fill every slot no human takes (2 humans in a 10-kart lobby race 8 AI).

Instances exist per (category, `rulesVersion`) and, in anticheat categories, per content set (the commits of the
category's packs and of `game`): `ListLobbies` and `QuickJoin` use the caller's, so players with different
versions of a pack race in different instances. Per key there is always one instance with a free slot; when all are
full a new one opens; an empty instance closes while another one of its key has room. Public lobbies hold
**10 players**, race at **150cc** (engine class 2), track laps, items on with default odds and ghost items, finish
wait 30 s, end at the line off. Flow, while at least
**two humans** are in the lobby (**one** in AI categories): **Voting** (20 s or until everyone voted: each player
votes a track/arena with a variant key, or Random; one vote is drawn at random and races in its variant, Random
races a random lobby track in its default variant) → Loading → Countdown → Racing → Results (10 s) → after
**4 races** SetResults (15 s, points reset, the AI drivers are drawn again) → Voting. Otherwise the lobby waits
(phase Waiting, nothing starts by itself). Players joining during a race wait for the next one. Points per race by
position (AI karts included): 15, 12, 10, 8, 7, 6, 5, 4, 3, 2 for places 1–10, finished or DNF, nothing for later
places; battles rank survivors by health, then eliminated racers by reverse elimination order. Last Man Standing
and battles score with the same table.

**Alone in a lobby without AI**: the lone member of a waiting public lobby of categories 1–10 may start a **solo
race** (`StartRace`, own track and variant pick, or `""` = random lobby track in its default variant) against
**6 AI drivers**. A solo race is outside the set: no points (`RaceResultRow.points` 0), the set does not advance
(`RaceSetup.setRace`/`setSize` 0) and no
results phase follows. Whenever exactly one human races (a solo race, a private room's owner alone, the lone player
of an AI lobby) and someone joins the lobby, the server tells that racer (`SoloRaceJoinWaiting`) and the racer may
end the race early (`EndRaceEarly`: every kart still driving is DNF); afterwards the lobby carries on as after any
race.

### Private rooms

Created by a player with `RoomSettings`; joined by **code** (6 chars of `ABCDEFGHJKLMNPQRSTUVWXYZ23456789`) or link
`mhkos://join/<code>`. The owner changes settings while waiting, starts races (also alone: against the room's AI,
or alone without AI; these races belong to the set), may kick members. In owner-pick rooms the owner's `StartRace`
names the track and its variant (`""` draws a random lobby track in its default variant). When the owner leaves, the
longest-present member becomes owner; an empty room closes. Joining follows the content rules above (anticheat
rooms: the room's content set).

**Last Man Standing rooms** (`mode` 3) race sets on race tracks under the same track rules as race sets (owner pick
or vote, no owner cups). The server ignores `laps` (it stores 0) and races max(1, karts − 1) laps (see "Race rules
(server)").

**Championship rooms** (`mode` 2) race either a cup (`cupId`, the owner's client starts the cup's tracks in order)
or a **custom track list** (`cupId` `""`, `trackIds`: 1–35 race tracks of the room's content, duplicates allowed,
in race order). The set is the list: `racesPerSet` = the track count (the server sets it), and race n of the set
runs `trackIds[n − 1]`: the owner's `StartRace` names that track or sends `""`, any other track is `BadRequest`.
Championships and owner cups race every track in its default variant: a `StartRace` with a variant there is
`BadRequest`.

**Owner cups**: in a race room where the owner picks (`mode` 0, `trackPick` 0) the owner may start a **cup** instead
of a single track while the room waits between sets (`setRace` 0): `StartCup` names a cup of the room's content and
its tracks in race order (1–16 race tracks of the room's content; the client sends the cup's list, the catalog does
not know cups' tracks). Its first race starts at once and the set is the cup: `setSize` = its track count (not
`racesPerSet`), set points add up over it, and race n runs `cupTrackIds[n − 1]` (`StartRace` names that track or
sends `""`, any other track is `BadRequest`). `LobbyState.cupId`/`cupTrackIds` show the running cup. When its set
results end the room picks single tracks again in sets of `racesPerSet`. An `UpdateRoom` keeps a running cup while
the new settings still allow it (owner pick, race mode, cup and tracks of the new packs); otherwise the cup ends and
the set carries on as a normal one. Errors (`BadRequest` unless noted): not the owner or a public lobby
(`Forbidden`), not waiting, inside a set, a vote, battle, championship or Last Man Standing room, a cup or track outside the room's
content, no or more than 16 tracks, nobody with a loadout.

### AI drivers

- **How many**: `RoomSettings.maxAi` (0 = no AI, at most `maxPlayers` − 1). A race has every racing human (members
  with a loadout) plus min(`maxAi`, `maxPlayers` − humans) AI karts: room size 10 with up to 5 AI → 4 humans race
  5 AI (9 karts), 6 humans race 4 AI (10 karts). A solo race (see above) has 6.
- **Drivers**: the lobby keeps its AI drivers for a whole set (`LobbyState.aiDrivers`), so the same drivers race
  every race of the set and collect set points. A race uses the first n drivers; when it needs more than the set has
  (a new set starts with none), the server draws more: the character from the characters that are lobby content and
  that the catalog lists for every racing human (the announced manifests of the lobby packs and `game`, ids sorted
  ordinally), shuffled by the server RNG with characters no racing human chose first, repeating when there are more
  AI than characters; the kart a uniform random draw from the karts of that common content (any driver on any kart,
  as the game's `AiRoster`). A driver whose character or kart is not common content of a race's humans is drawn
  again before that race (its set points stay). Solo races draw 6 drivers for that race only. With no common
  character or kart the race has no AI.
- **Grid**: AI karts take the front of the grid (slots 0…n−1 in driver order), the humans follow in join order
  shuffled. `RaceSlot.ai` marks AI slots: `accountId` 0, `username` `""` (clients show the character's name),
  `country` `""`, `platform` 0.
- **Simulation**: the AI host's client (see below) simulates every AI kart with its normal AI driver and streams
  their states (UDP `AiStates`, 30 Hz, the `KartState` a human sends of its own kart); the server relays them in
  `World` to every other human, whose clients draw the AI karts like the other humans' karts (interpolated, about
  100 ms behind), so every racer sees the same AI race. The server takes the AI karts' lap, `raceDistance` and health
  from those states once they pass its plausibility check (see "AI host validation"). Hit claims, unknown-content
  reports and server strikes never concern an AI slot; cheat reports about one concern the AI host.
- **AI host**: one racer simulates and reports for every AI kart: the human with the lowest grid slot still in the
  race (`RaceSetup.aiHost`; a human that failed AI host validation only when no other human is left). When the host
  leaves the race, or its `AiStates` stop for **2 s** after GO while another human's own states still arrive (the
  lowest such slot whose latest `State` is at most 1 s old), or it fails validation (below), the server elects the
  next one and pushes `AiHost`; finishing or being eliminated does not end hosting. The host's client sends the AI
  karts' states (`AiStates`), item box pickups (`ItemPickup`), item uses (`ItemUse`, use id `(aiSlot + 1) << 24 | n`,
  n counted per AI slot), hits taken (`HitTaken`), battle eliminations (`EliminatedSelf`), finishes (`Finished`) and
  the end of their projectiles (`ProjectileGone`), each notify with the AI kart's slot in its `slot` field. Such
  datagrams and notifies from anybody else, or naming a human's slot, are ignored. The server arbitrates them like a
  human's (box availability, held item, roulette cooldown; no pickup distance check; never a strike; finish times it
  cannot believe are replaced by its clock) and broadcasts the outcome: `ItemGranted` (with the AI slot) to every
  racer, `ItemDenied` to the host, `ItemUsed` and `HitApplied` to everyone but the host, `PlayerFinished` and
  `Eliminated` to everyone.
- **Replay**: on every other client an AI kart follows the host's states and never takes boxes, uses items or takes
  hits by itself (track hazards and zones act on the host's AI karts only); those events reach it from the server:
  `ItemGranted` puts the item into its inventory (the box is taken), `ItemUsed` spawns the use from the reported pose
  and spends a charge, `HitApplied` shows the effect, `Eliminated` takes the kart out of the battle, `PlayerFinished`
  finishes it with the reported time when it still drives.
- **Takeover**: a new host simulates the AI karts on from where it draws them, with the inventories it replayed, and
  numbers an AI kart's next uses on from the highest n it saw in that kart's `ItemUsed` (the server rejects a reused
  use id); it first sends the finishes the old host never sent. A client that stops hosting (replaced while silent or
  after failing validation) follows the new host's states.
- **AI host validation**: the AI karts' motion has a single source, so the server validates it instead of trusting
  it (anticheat-off lobbies too, without strikes):
  - **Plausibility**: each AI kart's state from the host is judged against that kart's previous accepted state from
    the same host (the first one from a host, e.g. after a takeover, is taken as is). A tick not newer than the
    previous one is dropped silently. A state is **rejected** (not stored, not relayed in `World`) when its tick runs
    more than 1 s (60 ticks) ahead of the server's race clock; when, without the cut flag, it moved horizontally more
    than 150 m/s × elapsed ticks / 60 + 10 m (height never counts: falls and launches); when its `raceDistance` grew
    more than 150 m/s × elapsed + 50 m (cut or not); or when its lap skips one or goes back without the cut flag. A
    cut state may move the kart anywhere (respawns). 150 m/s is about 5× a 150cc kart's top speed: above the
    strongest stacked boosts, push zones and jumps of the shipped packs with clear headroom.
  - **Rejections**: 15 rejected states within 5 s replace the host (`AiHost`; the lowest eligible human, other than
    the host and never failed as one, whose own latest `State` is at most 1 s old) and strike it. Without such a
    human the host stays, struck once per 5 s; a later rejection in that window hands over once someone can.
  - **Reports**: a `CheatReport` naming an AI slot is about the host: stored with the host as suspect and the detail
    prefixed `AI kart slot N: `, counted under the usual rules with the host in the suspect's place (the host's own
    reports about AI karts are dropped). Reports about any AI kart add up per race against the current host, one
    vote per reporter (the latest within 15 s); max(2, ⌈eligible observers of the host / 2⌉) of them replace the
    host as above and strike it (kept and struck when nobody can take over; the votes start over). Votes reset when
    the host changes.
- **Results**: AI rows rank with the humans (`RaceResultRow.ai`, `accountId` 0, `username` `""`, `characterId`),
  earn position points and set points like humans (kept in `LobbyState.aiDrivers`); account score is for humans only
  (see "Profiles and score").

### Common structures

`vec3` = f32 x, y, z. `quat` = f32 x, y, z, w.

`RoomSettings`:

| Field | Type | |
| ------- | ------ | - |
| name | string ≤ 32 | |
| mode | u8 | 0 race set, 1 battle set, 2 championship (cup or custom track list), 3 Last Man Standing set |
| packs | list<string ≤ 64> ≤ 32 | content packs of the room |
| anticheat | bool | default true in the client |
| engineClass | u8 | 0–4 (0 50cc, 1 100cc, 2 150cc, 3 200cc, 4 250cc) |
| laps | u8 | 0 = each track's default, else 1–100 (ignored in Last Man Standing rooms) |
| items | bool | |
| itemOdds | list<(powerupId: string ≤ 96, percent: f32)> ≤ 64 | empty = default odds |
| maxAi | u8 | most AI karts in a race: 0 = no AI, at most `maxPlayers` − 1 (see "AI drivers") |
| maxPlayers | u8 | 2–50: humans plus AI karts in a race, and the most members |
| trackPick | u8 | 0 owner picks, 1 vote (championship rooms are always 0: the owner's client starts each track in order) |
| racesPerSet | u8 | 1–16; championship: the cup's track count (1–16), with a custom list the track count (set by the server) |
| cupId | string ≤ 96 | championship with a cup; `""` with a custom list and in other modes |
| trackIds | list<string ≤ 96> ≤ 35 | championship without a cup: 1–35 race tracks of the room's content in race order, duplicates allowed; empty otherwise |
| finishWait | u16 | seconds a race goes on after its first finisher, 10–300, default 30 (the server takes 0 as 30) |
| endAtLine | bool | default false. Once a kart finished, every other kart finishes the next time it crosses the line, lapped karts with fewer laps |
| ghostItems | bool | default true. Eliminated karts (battle, Last Man Standing) pick up light powerups, see "Race rules (server)" |

`LobbySummary`:

| Field | Type | |
| ------- | ------ | - |
| lobbyId | u64 | |
| kind | u8 | 0 public, 1 private |
| category | u8 | public category, 0 for private |
| instance | u16 | number within the category (#1, #2, …) |
| name | string ≤ 64 | |
| mode | u8 | as RoomSettings.mode |
| anticheat | bool | |
| packs | list<string ≤ 64> ≤ 32 | |
| players | u8 | humans in the lobby |
| maxPlayers | u8 | |
| phase | u8 | 0 Waiting, 1 Voting, 2 Loading, 3 Countdown, 4 Racing, 5 Results, 6 SetResults |
| rulesVersion | i32 | |
| engineClass | u8 | 0–4 |
| setRace | u8 | as `LobbyState.setRace` |
| setSize | u8 | as `LobbyState.setSize` |
| maxAi | u8 | as `RoomSettings.maxAi` (0 = no AI) |

`LobbyMember`:

| Field | Type | |
| ------- | ------ | - |
| accountId | u64 | |
| username | string ≤ 20 | |
| country | string ≤ 2 | |
| characterId | string ≤ 96 | `""` = not chosen |
| kartId | string ≤ 96 | |
| ready | bool | private rooms |
| owner | bool | |
| moderator | bool | |
| inRace | bool | racing in the current race |
| pingMs | u16 | 0 = unknown |
| setPoints | i32 | points in the current set |
| joined | time | |
| platform | u8 | the member's device, from the `platform` of its Hello: 0 unknown, 1 Windows, 2 macOS, 3 Linux, 4 Android, 5 iOS |

`LobbyState` (push 256 and the answer of joins):

| Field | Type | |
| ------- | ------ | - |
| summary | LobbySummary | |
| code | string ≤ 8 | private rooms (members only), else `""` |
| settings | RoomSettings | effective settings (public lobbies too) |
| members | list<LobbyMember> ≤ 50 | |
| phaseEnds | time | 0 = no timer |
| setRace | u8 | 1-based race number in the set, 0 between sets |
| setSize | u8 | races of the set: `racesPerSet` (4 in public lobbies), a running owner cup's track count |
| votes | list<(accountId: u64, trackId: string ≤ 96, variant: string ≤ 128)> ≤ 50 | `trackId` `""` = Random (variant `""`) |
| trackId | string ≤ 96 | drawn/current track, `""` before the draw |
| variant | string ≤ 128 | variant key of `trackId` (`""` = the track's default) |
| raceId | u64 | current race, 0 = none |
| lastResults | list<RaceResultRow> ≤ 50 | of the previous race, for the results phases |
| aiDrivers | list<AiDriver> ≤ 49 | the set's AI drivers in grid order (see "AI drivers"); empty between sets |
| cupId | string ≤ 96 | the owner cup the current set races (see "Owner cups"), `""` = none |
| cupTrackIds | list<string ≤ 96> ≤ 16 | that cup's tracks in race order; empty without one |

`AiDriver`: `characterId: string ≤ 96`, `kartId: string ≤ 96`, `setPoints: i32`.

`RaceResultRow`: `slot: u8`, `accountId: u64` (0 = AI), `username: string ≤ 20` (`""` for AI),
`position: u8` (1-based), `finishMs: i32` (0 = DNF), `points: i32`, `setPoints: i32`, `outcome: u8` (0 finished,
1 DNF, 2 left, 3 kicked: cheating, 4 kicked: moderator, 5 desync), `ai: bool`, `characterId: string ≤ 96`,
`lapsDown: u8` (whole laps a finisher was behind the winner when it finished at the line in an `endAtLine` race, 0
otherwise; clients show "+N laps" instead of a time gap).

### Content messages

| Type | Name | Request | Response |
|------|------|---------|----------|
| 256 | ContentHello | `rulesVersion: i32` (must equal the Hello's), `packs: list<(packId: string ≤ 64, commit: string ≤ 40)> ≤ 64` | `missing: list<string ≤ 64> ≤ 64` (ids of the announced packs whose manifests the server wants) |
| 257 | ContentManifests | `list<PackManifest> ≤ 64` | empty |

`PackManifest`: `packId: string ≤ 64`, `commit: string ≤ 40`, `rulesVersion: i32`,
`items: list<(kind: u8, id: string ≤ 96, version: i32)> ≤ 4096`. The server takes a manifest only when it asked for
it (same pack id, commit and rules version as announced); invalid items are `BadRequest`: kind 0, an id that is not
1–96 characters of `[A-Za-z0-9_.-]`, two items with the same kind and lowercased id, a version below 1 for kinds 1,
2, 7 and 8 or below 0 for the others. ContentHello errors (`BadRequest`): a pack id that is not 1–64 characters of
`[A-Za-z0-9_-]`, a commit with control characters, a pack announced twice.

ContentHello must succeed (and any requested manifests be sent) before lobby requests; lobby requests before it
answer `BadRequest` "content not announced". Needs login.

### Lobby messages (requests, need login)

| Type | Name | Request | Response |
| ------ | ------ | --------- | ---------- |
| 258 | ListLobbies | empty (uses the connection's `rulesVersion`) | `list<LobbySummary> ≤ 500` (public instances of every category, of the caller's content set in anticheat categories; joinable private rooms are not listed) |
| 259 | JoinLobby | `lobbyId: u64`, `code: string ≤ 8` (one of them; code wins when non-empty) | `LobbyState` |
| 260 | QuickJoin | `category: u8` | `LobbyState` (the fullest public instance with room, of the caller's content set in anticheat categories) |
| 261 | CreateRoom | `RoomSettings` | `LobbyState` |
| 262 | UpdateRoom | `RoomSettings` | empty (owner, Waiting only; the set's AI drivers are drawn again; a running owner cup ends when the new settings do not allow it) |
| 263 | LeaveLobby | empty | empty |
| 264 | SetLoadout | `characterId: string ≤ 96`, `kartId: string ≤ 96`, `cosmetics: list<Cosmetic> ≤ 8` (optional, see "Content agreement") | empty (must be lobby content; choosing anything also re-applies the content rules of joining; the cosmetics apply to the member's next races) |
| 265 | SetReady | `ready: bool` | empty |
| 266 | Vote | `trackId: string ≤ 96` (`""` = Random), `variant: string ≤ 128` (variant key; `""` for Random) | empty (Voting phase, lobby content; an invalid variant key or a variant with Random is `BadRequest`) |
| 267 | StartRace | `trackId: string ≤ 96`, `variant: string ≤ 128` (a solo race on that track and variant, `""` = random lobby track; private rooms: the track and variant in owner-pick rooms (`""` = random, championships with a cup must name the cup's next track), `""` in vote rooms (opens the voting), the listed track or `""` in custom-list championships and during an owner cup; variant `""` with a random track, in championships and during an owner cup) | empty (owner of a private room, also alone; the lone member of a waiting public lobby without AI) |
| 268 | EndRaceEarly | empty | empty (the only human racer of the current race) |
| 269 | KickMember | `accountId: u64`, `reason: string ≤ 256` | empty. Both kicks remove the member from the lobby for 10 min and, during a race, from the race (`PlayerLeftRace`). Room owners kick within their private room (outcome left); moderators kick anywhere (outcome kicked: moderator; audit-logged) |
| 270 | StartCup | `cupId: string ≤ 96`, `trackIds: list<string ≤ 96> ≤ 16` (the cup's tracks in race order) | empty (owner of a waiting owner-pick race room between sets: starts the cup's first race, the set is the cup; see "Owner cups") |

Join errors: `NotFound`, `Forbidden` (full, kicked from this lobby in the last 10 min, or in an anticheat lobby a
pack commit differing from the lobby's content set; message says which), `BadRequest` (missing packs: message lists
them; a mod replaces lobby content: message names it; `rulesVersion` differs: message says to update). A player is
in at most one lobby; joining another leaves the first without a `LobbyLeft` push (the join
answer replaces the state).

### Lobby pushes

| Type | Name | Body |
| ------ | ------ | ------ |
| 256 | LobbyState | `LobbyState` (after every change) |
| 257 | LobbyLeft | `reason: u8` (0 left, 1 kicked by owner, 2 kicked by moderator, 3 lobby closed), `message: string ≤ 256` |
| 258 | SoloRaceJoinWaiting | `username: string ≤ 20` (someone waits while you are the only human racing) |

### Race messages (TCP)

Server → client pushes:

| Type | Name | Body |
| ------ | ------ | ------ |
| 512 | RaceSetup | `RaceSetup` |
| 513 | RaceGo | `raceId: u64`, `go: time` (server clock instant of GO; the countdown shows the 3 s before it) |
| 514 | ItemGranted | `raceId: u64`, `boxId: u16` (65535 = no box, the answer to a random special use), `powerupId: string ≤ 96`, `charges: u8`, `tick: u32` (the pickup's or the use's), `slot: u8` (the kart that gets it: the receiver's own slot, sent only to the picker; or an AI slot, sent to every racer) |
| 515 | ItemBoxTaken | `raceId: u64`, `slot: u8`, `boxId: u16`, `tick: u32` (a human took it; to everyone else) |
| 516 | ItemDenied | `raceId: u64`, `boxId: u16` (65535 = a random special use got nothing), `reason: u8` (1 box not available, 2 too far, 3 cannot receive), `slot: u8` (the kart that asked: own or, to the AI host, an AI slot) |
| 517 | ItemUsed | `raceId: u64`, `slot: u8`, `useId: u32`, `powerupId: string ≤ 96`, `tick: u32`, `pos: vec3`, `rot: quat`, `backwards: bool`, `targetSlot: u8` (255 none) (to everyone but the sender) |
| 518 | ItemUseRejected | `raceId: u64`, `useId: u32`, `reason: u8` (1 not held, 2 cooldown) |
| 519 | ProjectileCorrect | `raceId: u64`, `useId: u32`, `tick: u32`, `pos: vec3`, `vel: vec3` |
| 520 | HitApplied | `raceId: u64`, `victimSlot: u8`, `attackerSlot: u8` (255 none), `useId: u32`, `effectId: string ≤ 96`, `tick: u32` (to everyone but the sender) |
| 521 | HitForce | `raceId: u64`, `attackerSlot: u8`, `useId: u32`, `effectId: string ≤ 96` (to the victim: apply it; never for AI) |
| 522 | PlayerFinished | `raceId: u64`, `slot: u8`, `finishMs: i32`, `lapMs: list<i32> ≤ 100` (one per lap completed) |
| 523 | RaceResults | `raceId: u64`, `rows: list<RaceResultRow> ≤ 50`, `setDone: bool` |
| 524 | PlayerLeftRace | `raceId: u64`, `slot: u8`, `outcome: u8` (as RaceResultRow.outcome), `message: string ≤ 256` |
| 525 | Eliminated | `raceId: u64`, `slot: u8`, `attackerSlot: u8`, `tick: u32` (battle and Last Man Standing, to every racer) |
| 526 | BridgeTriggered | `raceId: u64`, `bridgeId: u16`, `tick: u32` |
| 527 | AiHost | `raceId: u64`, `slot: u8` (the new AI host, see "AI drivers") |

`RaceSetup`:

| Field | Type | |
| ------- | ------ | - |
| raceId | u64 | |
| lobbyId | u64 | |
| trackId | string ≤ 96 | |
| variant | string ≤ 128 | variant key to load (`""` = the track's default) |
| mode | u8 | 0 race, 1 battle, 2 Last Man Standing |
| engineClass | u8 | |
| laps | u8 | 0 = track default |
| items | bool | |
| itemOdds | list<(string ≤ 96, f32)> ≤ 64 | as RoomSettings |
| anticheat | bool | |
| aiHost | u8 | grid slot of the AI host, 255 = no AI in the race |
| seed | u64 | race seed for deterministic cosmetic randomness |
| grid | list<RaceSlot> ≤ 50 | start order: grid slot = list index (AI first) |
| yourSlot | u8 | |
| udpPort | u16 | |
| udpToken | u64 | |
| udpKey | bytes ≤ 32 | 32 bytes HMAC key |
| setRace | u8 | 0 = outside the set (solo race) |
| setSize | u8 | |
| finishWait | u16 | seconds the race goes on after its first finisher (`RoomSettings.finishWait`) |
| endAtLine | bool | as `RoomSettings.endAtLine` |
| ghostItems | bool | as `RoomSettings.ghostItems` |
| cosmetics | list<list<Cosmetic> ≤ 8> ≤ 50 | optional: the cosmetics of each grid entry, in grid order (empty for AI karts) |

`RaceSlot`: `slot: u8`, `accountId: u64`, `username: string ≤ 20`, `country: string ≤ 2`,
`characterId: string ≤ 96`, `kartId: string ≤ 96`, `platform: u8` (as `LobbyMember.platform`), `ai: bool`.

Hello `platform` values the server maps (Unity `RuntimePlatform` names, editors included): `WindowsPlayer`,
`WindowsEditor` → 1; `OSXPlayer`, `OSXEditor` → 2; `LinuxPlayer`, `LinuxEditor` → 3; `Android` → 4; `IPhonePlayer` → 5;
anything else → 0.

Client → server notifies (TCP, kind 3; the server ignores those for a race the sender is not in). `slot` (u8) names
the kart the notify is about: 255 = the sender's own kart, an AI slot from the AI host (see "AI drivers").

| Type | Name | Body |
| ------ | ------ | ------ |
| 528 | RaceLoaded | `RaceLoaded` |
| 529 | ItemPickup | `raceId: u64`, `boxId: u16`, `tick: u32`, `pos: vec3`, `slot: u8` |
| 530 | ItemUse | `raceId: u64`, `useId: u32`, `tick: u32`, `pos: vec3`, `rot: quat`, `backwards: bool`, `targetSlot: u8`, `slot: u8` |
| 531 | HitTaken | `raceId: u64`, `attackerSlot: u8`, `useId: u32` (0 = track hazard/zone), `effectId: string ≤ 96`, `tick: u32`, `slot: u8` |
| 532 | HitSeen | `raceId: u64`, `victimSlot: u8`, `attackerSlot: u8`, `useId: u32`, `effectId: string ≤ 96`, `tick: u32` |
| 533 | Finished | `raceId: u64`, `finishMs: i32`, `lapMs: list<i32> ≤ 100`, `tick: u32`, `slot: u8` |
| 534 | CheatReport | `raceId: u64`, `suspectSlot: u8` (a human's or an AI kart's slot), `reason: u8` (FlagReason), `tick: u32`, `detail: string ≤ 256` |
| 535 | UnknownContent | `raceId: u64`, `slot: u8`, `kind: u8`, `id: string ≤ 96` |
| 536 | EliminatedSelf | `raceId: u64`, `attackerSlot: u8`, `tick: u32`, `slot: u8` |
| 537 | BridgeTrigger | `raceId: u64`, `bridgeId: u16`, `tick: u32` |
| 538 | ProjectileGone | `raceId: u64`, `useId: u32`, `tick: u32` |

`RaceLoaded`: `raceId: u64`, `trackVersion: i32` (version of the loaded track variant, see "Versions and track
variants"), `variant: string ≤ 128` (the variant key loaded), `laps: u8` (laps of this race, resolved from the track
default when `RaceSetup.laps` is 0), `boxes: list<ItemBoxInfo> ≤ 512`,
`pool: list<PoolEntry> ≤ 128`, `specials: list<(slot: u8, powerupId: string ≤ 96)> ≤ 50` (the special powerup of
each racer's character, AI included, that is lobby content; a special of another pack, e.g. a cross-pack reference
resolved only where that pack is installed, is left out), `rules: ItemRules`, `effects: list<string ≤ 96> ≤ 1024`
(status effect ids, the index table of UDP states), `specialPool: list<string ≤ 96> ≤ 128` (the special powerups of
every character of the lobby's content, whoever drives, battle-only ones in battles only, without the random specials)
and `randomSpecials: list<string ≤ 96> ≤ 128` (powerups of the lobby's content whose use grants a random special,
TINcan's question mark can).

- `ItemBoxInfo`: `pos: vec3`, `respawnTenths: u16` (respawn time in 0.1 s; in battles clients send at least their
  battle respawn time, 30 s by default), `fixed: string ≤ 96` (`""` random, a powerup id, `@special`, or a status
  effect id: boxes that apply an effect are not arbitrated). Battles have no fixed pickups: clients remove every box
  with a `fixed` id other than `@special` (random boxes may give the game's battle-only health pack instead) and the
  server denies pickups of them. Box ids are the index in this list (removed boxes included); clients order boxes by
  their stable hierarchy path.
- `PoolEntry`: `powerupId: string ≤ 96`, `charges: u8`, `battleCharges: u8`, `weights: 11 × f32` (weight at
  position fraction 0, 0.1, … 1; 0 = leader, 1 = last). Battle-only powerups (the health pack) are in battle pools only.
- `ItemRules`: `replacesHeld: bool`, `rouletteMs: u16`.

The server first drops every `specials`, `specialPool` and `randomSpecials` entry whose powerup id's pack (the part
before the first `.`) is neither one of the lobby's packs nor `game`, so clients with more packs installed agree with
the others. It then takes the majority of `trackVersion`, `variant`, `laps`, `boxes`, `pool`, `specials`, `rules`,
`effects`, `specialPool`, `randomSpecials` (compared as
canonical hashes) among the racers; racers that differ leave the race (`PlayerLeftRace`, outcome desync). Without a
strict majority (a tie) nobody leaves and everybody races with the lowest grid slot's content. A racer that did not
send `RaceLoaded` within 45 s leaves the race. The server then sends `RaceGo` with GO = now + 3.5 s.

Item roll: position fraction f = (position − 1) / (karts − 1) over every kart still in the race, AI included,
ranked by the latest `raceDistance`s (humans from their states, AI from `AiStates`; finished karts in finish
order; battles and single karts use 0.5); weight = linear interpolation of the 11 weights at f; a weighted random
draw (server RNG) among entries with weight > 0. `@special` boxes grant the slot's special powerup (random draw when
it has none). Ghosts (see "Race rules (server)") draw differently.

When a kart uses the last charge of a `randomSpecials` powerup, the server relays its `ItemUsed` as usual and then
grants the kart a uniformly random entry of `specialPool` other than its own special, as a box grant with `boxId`
65535 (the same recipients, the roulette starts again). Without such an entry it draws from the pool as a random box
would, and denies (`boxId` 65535) when that gives nothing. The client shows the roulette from its use on.

### Realtime UDP

All datagrams (≤ 1200 bytes):

| Field | Type | |
| ------- | ------ | - |
| type | u8 | |
| token | u64 | `udpToken` of the sender's race seat (server → client: the receiver's token) |
| seq | u32 | per-direction, per-token increasing; receivers drop packets not newer than the newest seen (except type 1/2) |
| payload | … | |
| mac | 8 bytes | first 8 bytes of HMAC-SHA256(`udpKey`, all preceding bytes) |

Datagrams with an unknown token or a bad MAC are dropped silently. The server learns the client's address from its
datagrams (latest valid one wins).

| Type | Direction | Payload |
| ------ | ----------- | --------- |
| 1 Ping | c → s | `clientTime: time`, `echoServerTime: time` (`serverTime` of the newest Pong received, 0 = none yet), `echoHoldMs: u16` (ms between receiving that Pong and sending this Ping, clamped to 65535). Sent 4×/s during loading and races; doubles as keepalive. The server's RTT sample = receive time − `echoServerTime` − `echoHoldMs` (ignored when the echo is 0, in the future or older than 5 s), smoothed with EWMA α = 1/8; it feeds `World.rttMs` and eligibility |
| 2 Pong | s → c | `clientTime: time`, `serverTime: time` |
| 3 State | c → s | `KartState`, `reports: u8 n` + n × `ProjectileReport` (as many as fit the datagram; the rest go with the next state) |
| 4 World | s → c | `serverTime: time`, `n: u8` + n × (`slot: u8`, `rttMs: u16`, `KartState`) (30 Hz, latest state of every other human racer and, except to the AI host, of every AI kart (`rttMs` 0); split over as many World datagrams as needed, each a whole entry list with its own `seq`) |
| 5 AiStates | c → s | `n: u8` + n × (`slot: u8`, `KartState`): the AI host's AI karts (30 Hz, as many as fit a datagram, the rest in further ones); ignored from anybody else. Each entry passes the plausibility check of "AI drivers" or is dropped; accepted ones are relayed in World and feed item rolls, DNF ranking and battle survivor ranking |

`KartState` (sent at 30 Hz):

| Field | Type | |
| ------- | ------ | - |
| tick | u32 | race tick (physics steps since GO; 0 before GO) |
| pos | vec3 | |
| rot | 4 × i16 | quaternion components × 32767, renormalised by the receiver |
| vel | 3 × i16 | cm/s |
| keys | u8 | `GhostInputKeys` bits |
| flags | u8 | bit 0 cut (teleport/respawn since the previous state), 1 controls enabled, 2 finished, 3 eliminated, 4 intangible, 5 airborne, 6 look back, 7 headlights on |
| steer | i8 | steer angle / max × 127 (visual) |
| lap | u8 | |
| raceDistance | f32 | metres along the race (ranking) |
| health | u8 | battle health (0–255 clamp) |
| effects | u8 n + n × u16 | active status effects as indexes into `RaceLoaded.effects` |

`ProjectileReport`: `useId: u32`, `tick: u32`, `pos: vec3`, `vel: vec3` (each live projectile every 0.5 s).

Clocks: clients estimate the server clock offset from Ping/Pong (minimum-RTT samples) and show the countdown and
start the race at GO in server time. Ticks are counted locally from GO at 60 Hz; remote karts are rendered about
100 ms behind the newest received tick.

`useId` = `(slot + 1) << 24 | n` with n the kart's own use counter (1-based) in this race: unique without a
round trip (AI karts: counted by the AI host per AI slot; a new host goes on from the highest n it saw in `ItemUsed`).
A client must not use an item before its `ItemGranted` arrived.

### Race rules (server)

- **Grid**: the lobby's racing humans (members with a loadout; waiting players and players without a loadout
  (character and kart) sit the race out) in join order shuffled, behind the race's AI karts (see "AI drivers"); at
  most 50 karts.
- **Hits**: the victim's client decides hits on its own kart (the AI host: on AI karts) and applies them at once,
  then sends `HitTaken`; the server forwards `HitApplied` to everyone else (once per victim and `useId`). Observers
  that see a projectile hit another human's kart send `HitSeen` and do not apply it. If, within victim RTT + 300 ms
  of the first claim, the server holds claims from ≥ max(2, ⌈eligible observers / 2⌉) distinct eligible observers
  but no `HitTaken`, it sends `HitForce` to the victim (a legit client applies it and answers with `HitTaken`) and
  adds an "ignored hit" strike when the victim still does not confirm within another RTT + 300 ms (anticheat lobbies
  only). Claims about AI karts are ignored.
- **Projectiles**: positions reported at ticks t_i are compared at the newest tick T after extrapolating
  `pos + vel × (T − t_i) / 60`; `ProjectileCorrect` goes to everyone when the reports spread more than 2 m from the
  median; clients blend towards the corrected state. `ProjectileGone` from the owner (the AI host for AI uses) or a
  majority of reporters ends tracking.
- **Finish**: a human's `Finished` whose time disagrees with the server's clock since GO by more than RTT + 1 s, or
  whose lap count differs from the race's, is a server strike and the finish is taken at the server's receive time
  (AI finishes: the same correction, never a strike). The race ends when every kart finished or left,
  `finishWait` seconds after the first finisher (human or AI), when no human is left in the race, or after 20 min.
  Unfinished karts are DNF, ranked by `raceDistance`. Finishers rank by laps completed (more first), then finish
  time.
- **End at the line** (`endAtLine`): once a kart finished, a `Finished` with fewer lap times than the race's laps is
  accepted (the time check stays). The kart finishes with that many laps and its `lapsDown` is the winner's laps
  minus its own. The race ends as soon as every kart still racing finished, or as above.
- **Battles** end when ≤ 1 kart is alive (of a battle that started with two or more karts: a lone kart battles
  until the time limit or `EndRaceEarly`), when no human racer is alive, or after 4 min. Survivors rank by health
  (AI: from `AiStates`). The victim reports its own elimination (`EliminatedSelf`; AI karts: the AI host); observers'
  kart states carry health; a human at health 0 in a majority of observers' views for 2 s without `EliminatedSelf`
  gets a strike and is eliminated.
- **Last Man Standing** (race mode 2) races max(1, karts − 1) laps. Lap n, the one after the knockouts so far, is
  decided once every kart still in but one has completed n laps (a kart's laps are its state's `lap` − 1, the race's
  laps once its state carries the finished flag). Then the kart furthest behind (lowest `raceDistance`) is knocked
  out with `Eliminated` (`attackerSlot` 255). Several laps decided at once knock out one kart each. Clients send no
  `Finished` there. The race ends when one kart is left, when no human is still in, when every kart still in
  finished, or after 20 min. Karts still in rank first by distance, then the knocked-out karts, the last one out
  first. Every row is finished, `finishMs` = the time of the knockout (or of the end, for karts still in). Points
  as in races.
- **Ghosts**: an eliminated kart (battle or Last Man Standing) drives on as a ghost and never counts as alive for
  the end checks. Its box pickups are denied (reason 3, the box is not consumed) unless `ghostItems`. With
  `ghostItems` it draws, whatever the box holds, with equal weights from the light pool `mhk3.soap_cannon`,
  `mhk2.turbo_can`, `tincan.turbooil`, `mhkt.oil`, `mhke.water_bomb`, keeping those in the agreed pool and the lobby's
  packs (with custom odds only those listed above 0). Nothing left is a denial too (reason 3). A ghost uses its items
  normally. Hits by other karts on a ghost (`HitTaken` with another attacker, `HitSeen`) are dropped. A ghost's
  hits on karts still in are relayed but score nothing, so an elimination it caused names no attacker (255).
- **Collapsing bridges**: the first `BridgeTrigger` (lowest tick, then arrival) of a bridge wins and is broadcast.
- **Disconnects**: a racer whose control connection drops leaves the race (outcome left); others remove the kart.
  AI karts never leave.
- **Kicks**: a cheating kick writes `cheat_kicks` (account, lobby, race, reason, reporters) and removes the racer from
  the race (outcome kicked: cheating); they stay in the lobby and may race again next race. Moderator kicks remove
  from race and lobby for 10 min and write the audit log.
- **Cheat reports**: every `CheatReport` about another racer of the race is stored in `cheat_reports` (lobby,
  race, reporter, suspect, reason, detail, time, whether it counted and why not), at most 100 per reporter and race,
  so moderators can review races where no kick was possible (`mhk-server admin cheat-reports [--account U]
  [--limit N]`). A report counts in a running anticheat race from an eligible reporter about a racer still in it;
  the suspect's RTT must be ≤ 200 ms except for Speed and Acceleration reports. A report about an AI slot names the
  AI host as suspect (detail `AI kart slot N: …`) and counts towards replacing the host, never a kick by itself (see
  "AI drivers", "AI host validation").
- **Races with one human** are arbitrated like any other (the human is the AI host); see "Alone in a lobby without
  AI" for solo races and `EndRaceEarly`.
