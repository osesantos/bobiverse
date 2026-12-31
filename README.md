# ⬢ Bobiverse Command Center

A command center for a [Replicant Space](https://replicant.space) fleet.
It is a Go TUI today. A backend, web dashboard and agents come later.

<img src="assets/bobiverse.png" alt="Bobiverse icon" width="128">

![Bridge](docs/screenshots/bridge.png)

<table>
  <tr>
    <td><img src="docs/screenshots/fleet.png" alt="Fleet"><p align="center">Fleet</p></td>
    <td><img src="docs/screenshots/starmap.png" alt="Starmap"><p align="center">Starmap</p></td>
    <td><img src="docs/screenshots/comms.png" alt="Comms"><p align="center">Comms</p></td>
  </tr>
</table>

## Install

```sh
make install     # bobctl in ~/.local/bin, icon, and a launcher entry
make uninstall
```

On Omarchy, **Bobiverse** shows up in the app launcher (`Super + Space`) as a game (`Categories=Game`).
It opens in your default terminal.

## Run from source

```sh
make run     # bobctl on simulated (mock) data
make test
```

Tests never reach the real API: a `TestMain` guard blocks every non-loopback request.

The terminal must be at least 100×28.

## Stations

| Key | Station | What it shows |
|---|---|---|
| `1` | BRIDGE | Fleet list, selected vessel (hull, energy, task ETA, devices), cargo, objectives, alerts, live comms |
| `2` | FLEET | All replicants with gauges and task progress, plus the selected replicant's devices |
| `3` | STARMAP | Local sector map: visited, explored and uncharted stars, with replicant markers |
| `4` | COMMS | Full event log, filtered by category with `f`, and details for the selected event |
| `5` | BLUEPRINTS | Unlocked blueprints, costed at your replicant's location |
| `6` | UPLINK | API token setup, plus sync and cache telemetry |

Navigate with `tab`/`h`/`l`, select with `j`/`k`, and quit with `q`.

## API token

On UPLINK, press `r` to open the account popup.
A toggle at the top switches between two forms:

| Mode | Fields | API call |
|---|---|---|
| **Create account** | email, name, timezone (pre-filled from your system) | `POST /v1/accounts` |
| **Rotate token** | email | `POST /v1/accounts/recover` |

Both send you an email. Paste the link from it into the popup.
bobctl calls `GET /v1/accounts/verify/{token}` and stores the API token in the OS keyring.
The token never shows on screen.
Rotating invalidates the old token once you verify.

Already have a token? Press `enter` on UPLINK to paste it. Press `d` to delete it.

The keyring entry is Secret Service, service `bobctl`.
The token never goes to disk, config or git.

## Local data

bobctl follows the XDG base directories.

| Path | What |
|---|---|
| `~/.config/bobctl/config.json` | Settings: data source and `bobd_url` |
| `~/.local/state/bobctl/profile.json` | Email, name, timezone, replicant code and name |
| `~/.local/state/bobctl/read.json` | IDs of the COMMS events you opened |
| `~/.local/state/bobctl/comms.jsonl` | Every event received, one raw JSON object per line, oldest first, each logged once (LOCAL mode only) |
| `~/.cache/bobctl/<key>.json` | Cached responses and state, each with `stored_at` and `expires_at` |

`$XDG_CONFIG_HOME`, `$XDG_STATE_HOME` and `$XDG_CACHE_HOME` are honoured. Deleting the cache folder is always safe.

- 🔐 The API token is **never** written here. It stays in the keyring.
- 📝 Files are written atomically and are readable only by you (`0600`, folder `0700`).
- ⏳ Expired entries still load, so the TUI can show the last known value while it refreshes.
- 🔁 A pending register or rotate request is cached for an hour, so bobctl reopens straight at the verify step after a restart.

## Fleet commands

On FLEET, `enter` drills from a replicant into its devices, and `esc` comes back. `a` opens the command menu for whatever is selected.

| Selection | Commands (first slice) |
|---|---|
| Replicant | `travel` (costly, dry run first), `scan`, `print` (costly) |
| Device | `deploy`, `stow`, `recall`, `start_mining` (optional `target` names the site, needed where several salvage sites share a location: ←/→ picks from the salvage sites the system lists there and the resource sites of that location, or type it when none are known), `retarget`, `deactivate`, `travel` (costly, dry run first), survey drones `scan` and `search`, maintenance drones `repair` (←/→ picks the target from your devices in the same system, most damaged first), transports `collect_resources` (one row per resource stocked where the transport stands: ↑/↓ resource, ←/→ 10 less/more, digits set the amount, capped by the stock and free cargo; starts with what fits, or what a mission still needs; text field when no stock is known) and `deposit_resources` (amounts like `250 conductive, 100 silicates`; blank deposit empties the hold); carriers (`surge_plate`, `surge_platform`, `surge_carrier`, `mobile_fleet`) `attach` (←/→ picks from your devices at the carrier's location) and `detach` (releases everything), large devices `compact` and `unfurl` (costly: offline for 30% of the print time); offered only when the device's `available_commands` includes them. Surge plates also get `taxi_on` / `taxi_off`, which add or remove the `taxi` tag (`PATCH /v1/devices/{code}`) so transport controllers can use the plate for ferry runs |
| AMI controller | `adopt`/`release` as a checklist (`space` ticks): adopt lists the devices in the system the controller can take, its own kind first and ticked; release lists the devices it manages, `launch`, `withdraw`, `assemble`, `activate`, `clear_directive`, and `directive …` entries for the controller's type: transport `delivery`, `shuttle`, `ferry`, `consolidate`; mining `gather_resources`, `gather_evenly`, `maintain_ratios`, `deplete_smallest`, `gather_salvage`; survey `survey_system`, `belt_search`; maintenance drones `patrol` (repairs the most damaged device, then the next). Directives are offered only on the device types that run them. FLEET's DIRECTIVE column shows the running directive (from `ami.*.digest` events, or what bobctl just set) and `↳ CODE` on managed devices |
| Mission | `resolve` (costly): `POST /v1/locations/{loc}/events/{designation}` |

- 🧭 The host vessel is listed first among the devices (`⬢ host`).
- 🔍 `enter` on a device opens it with two tabs, switched with `tab`:
  - **DETAILS**: status, wear (operational capacity), task progress, mining totals, cargo and hold, features, available commands, tags, then the blueprint's characteristics (directives, attach slots, print time) and its short and long description. These come from the device and blueprint lists bobctl already fetches, so they cost no extra request and stay live. `j`/`k` scroll.
    A spinning braille wireframe sits beside the facts. Each known type is drawn from its blueprint description (the mining drone's six arms, the transport drone's syringe of hoppers, the heaven vessel's long probe…). Types bobctl does not know yet are built from their `features` (drill for `mine`, engines for `cruise`, a surge ring, sensor dish…), so new ones still get a fitting model.
  - **LOGS**: the latest 20 entries from `GET /v1/devices/{code}/logs`, fetched only when the tab opens and cached for 15 s. `enter` reads an entry in full, `r` refreshes.
- 🔎 Type to filter the menu. Resources are picked from the API's list; other values are typed.
- 🛡️ Every command shows its exact request before sending. Costly commands preview first where the API supports `dry_run`. Irreversible commands (none yet) need the target code typed.
- 🔂 Commands are sent once and never retried. Afterwards only the affected cache entries are refetched.
- 🚫 Commands need LOCAL mode and a token. In BOBD mode, bobd will own writes.
- 🤖 The catalogue lives in `internal/commands` as plain data, ready to become an agent tool list.

## Star systems

bobctl remembers every star the game has listed (`~/.local/state/bobctl/stars.json`), because the API only lists the stars near your replicant; the map keeps sectors you have left, at their real relative positions, and names explored stars and the selected one. A replicant travelling to another system is drawn on a dashed route between the two stars, its ▲ moving along it with the trip's progress. On STARMAP, every known star is listed nearest first with its distance in light years from the selected replicant. `enter` opens an explored star's SYSTEM view (`esc` goes back); `a` travels there: the vessel, or any surge-capable device, flies to the star (the game plans the cruise, surge and arrival legs; the dry run shows the route first).

```
✹ ━━━━●━━━━━━━━━━━◉━⁘⁘⁘⁘⁘━━━━◍━━━━━━━━┊━━━━━━━━━━━━━━━━━━━━⋯⋯⋯
       1          2 [BELT-1]  3       KUIPER                OORT
       ▲                      ···
```

- 🪐 One orbit line on a log scale, so a planet at 0.08 AU and the Oort cloud at 2,676 AU fit together. The habitable zone is shaded above.
- 🔭 `j`/`k` (or `↑`/`↓`) picks a body; `←`/`→` and `h`/`l` switch station as everywhere else. Its panel shows type, distance, moons, salvage and belt resources as gauges. The system panel shows the star, habitable zone, entry point, life, mining bonus, stations and shops.
- ▲ marks your replicants; dots under a planet are its moons.
- 🎯 `a` on a mission card (COMMS or the EVENTS list) opens its actions: **resolve** with a readiness note (what's missing, whether a replicant is there), plus **collect** for each transport you own, prefilled with what's still missing (capped by the stock where it is and its free cargo), and **deposit** for loaded transports.
- ★ `enter` on a body lists the location events (missions) discovered there, from `GET /v1/locations/{body}/events` (cached, cleared when an event is found or completed). `enter` on one opens its mission card; `esc` goes back.
- 🚀 `a` on a body offers travel there for **every unit that can travel**: each replicant's vessel and every device whose `available_commands` include `travel`, units in this system first. Type part of a name or code to filter. The destination is filled in and the dry run runs first. Scan is offered too when the system is unscanned.
- 🧭 Places are picked with steppers: `location` and, on a planet, `lagrange` (L4 first, `—` for the planet itself); `↑/↓` moves between them, `←/→` steps. A replicant's travel and the ferry route add `system`, starting at the current one and stepping out nearest first. Device travel, shuttle, delivery, consolidate, salvage and detonate stay in the system; rename names the body itself.
- 🪨 Opening a system reads every body's details from `GET /v1/locations/{body}` (closest first, spaced by the rate budget): physical facts (gravity, temperature, atmosphere, water, orbit), life, tags, belt scarcity, moons, resource and salvage sites (each with its salvage type, then a five-step gauge per resource of what is left, like belt scarcity: left/start from `salvage.discovered` amounts times the % left (older discoveries are found by following the `archive:` cursor, up to three pages, cached a day), else the %; salvage sites show their name; places your drones are mining are re-read every minute, and depletion events drop them at once), your devices there, the stock at that location, and any ★ mission. Switching bodies never waits.
- 💾 Systems and bodies are cached for 10 minutes. New events clear exactly what they change (a scan or a found event clears the system and that body; arrivals, deploys and mining clear the body), and an open SYSTEM view re-reads every 15 s, so results show up by themselves. `r` forces a fresh read. A scan result offers `v` to open the map.

## Blueprints

Station `5` lists every blueprint you have unlocked.

- 🧾 The right panel shows print time, features, capacities, description and the resource cost.
- 📍 Costs are checked against the inventory **at the selected replicant's location**, because a printer only uses resources where it is. Each resource shows have/need and any shortfall; the list marks ✓ printable here or ✘. `[` and `]` switch replicant.
- 🖨️ `a` opens print for that replicant with the device type filled in.
- 💾 `GET /v1/blueprints` is cached for 30 minutes, and a new `blueprint.unlocked` event clears it at once.

## Reading messages

On COMMS, `enter` opens the selected event in a scrollable popup and marks it read with ✓.

- Read marks are kept in `~/.local/state/bobctl/read.json`, so they survive restarts.
- For inbox messages (`message.new`) in LOCAL mode, bobctl also tells the game with `POST /v1/messages/read`.
- To save actions, marks are batched: one request 5 s after the first, for every message opened in between. Pending marks are sent when bobctl quits.
- A rate-limited batch is queued again, which is safe because marking read twice changes nothing. Other errors are shown and the local ✓ stays.

## Theme

- 🌈 **Follows Omarchy.** bobctl reads the active palette from `~/.local/state/omarchy/current/theme/colors.toml`, like kb and Skipper.
- 🔁 **Repaints live.** Run `omarchy theme set <name>` and a running bobctl changes colour straight away.
- 🌍 **Works anywhere.** Without Omarchy, it uses gruvbox-material.

## Data sources

Switch on UPLINK with `s`. The choice is saved in `~/.config/bobctl/config.json`.

| Source | What it does |
|---|---|
| **LOCAL** | bobctl reads the Replicant Space API itself, with the token from the keyring. Without a token it shows mock data. |
| **BOBD** | bobctl polls `GET {bobd_url}/api/v1/snapshot` and does no API work itself. `bobd_url` defaults to `http://localhost:8080`. |

How LOCAL treats the API:

| Screen | Endpoint | Cache TTL |
|---|---|---|
| Fleet | `GET /v1/accounts/me` | 60 s |
| Vessel, task ETAs | `GET /v1/replicants/{code}` | 20 s |
| Devices, hull | `GET /v1/devices` | 60 s |
| Cargo | `GET /v1/inventory` | 30 s |
| Comms | `GET /v1/events?limit=50` | 15 s |
| Starmap | `GET /v1/replicants/{code}/stars` | 10 min |
| Objectives | `GET /v1/tutorials` | 5 min |

- 📖 Read-only: LOCAL only sends `GET` requests.
- 🚦 One rate budget inside the API client covers **every** request bobctl makes: the live feed, token checks, account setup and read marks. Reads stay under 100 a minute and actions under 50, below the documented 120 and 60 per token. A `429` stops all calls until its `Retry-After` time; blocked calls are refused locally and never reach the server. UPLINK shows this minute's usage of both buckets.
- 💾 Responses go through `~/.cache/bobctl`. On an error, the last known value stays on screen and UPLINK shows the error.
- 🛡️ The API has no hull or energy. Hull is the hosting vessel's `operational_capacity`. Energy shows as `—`.

## Layout

| Path | Role |
|---|---|
| `cmd/bobctl` | Entry point |
| `internal/game` | Read-only fleet model the clients render |
| `internal/commands` | Command catalogue: scope, args, risk tier, request |
| `internal/live` | LOCAL feed (API → cache → snapshot) and BOBD feed |
| `internal/mock` | Deterministic simulated universe |
| `internal/replicant` | Replicant Space API client |
| `internal/localstate` | Profile (`~/.local/state/bobctl`) and response cache (`~/.cache/bobctl`) |
| `internal/secret` | API token in the OS keyring |
| `internal/tui` | Bubble Tea v2 views and the Omarchy-aware theme |
| `assets/` | Icon and desktop entry used by `make install` |
