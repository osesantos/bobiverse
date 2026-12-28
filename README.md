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
| `5` | UPLINK | API token setup, plus sync and cache telemetry |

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
| `~/.local/state/bobctl/profile.json` | Email, name, timezone, replicant code and name |
| `~/.cache/bobctl/<key>.json` | Cached responses and state, each with `stored_at` and `expires_at` |

`$XDG_STATE_HOME` and `$XDG_CACHE_HOME` are honoured. There is no config file yet. Deleting the cache folder is always safe.

- 🔐 The API token is **never** written here. It stays in the keyring.
- 📝 Files are written atomically and are readable only by you (`0600`, folder `0700`).
- ⏳ Expired entries still load, so the TUI can show the last known value while it refreshes.
- 🔁 A pending register or rotate request is cached for an hour, so bobctl reopens straight at the verify step after a restart.

## Theme

- 🌈 **Follows Omarchy.** bobctl reads the active palette from `~/.local/state/omarchy/current/theme/colors.toml`, like kb and Skipper.
- 🔁 **Repaints live.** Run `omarchy theme set <name>` and a running bobctl changes colour straight away.
- 🌍 **Works anywhere.** Without Omarchy, it uses gruvbox-material.

## Data

All data is simulated by `internal/mock` for now.
Event names, location codes and device codes follow the formats in the Replicant Space docs.
Live data will come from `bobd` (see the milestone 1 plan).

## Layout

| Path | Role |
|---|---|
| `cmd/bobctl` | Entry point |
| `internal/game` | Read-only fleet model the clients render |
| `internal/mock` | Deterministic simulated universe |
| `internal/replicant` | Replicant Space API client (account calls for now) |
| `internal/localstate` | Profile (`~/.local/state/bobctl`) and response cache (`~/.cache/bobctl`) |
| `internal/secret` | API token in the OS keyring |
| `internal/tui` | Bubble Tea v2 views and the Omarchy-aware theme |
| `assets/` | Icon and desktop entry used by `make install` |
