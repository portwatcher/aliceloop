# Importing BetterGI data (`aliceloop import bettergi`)

[BetterGI](https://github.com/babalae/better-genshin-impact) is a Genshin
Impact automation tool whose community repository,
[bettergi-scripts-list](https://github.com/babalae/bettergi-scripts-list),
holds thousands of coordinate routes (`repo/pathing`) and combat strategies
(`repo/combat`). `aliceloop import bettergi` converts a local checkout into an
**attachment pack**: `node.Route` and `node.MapFrame` attachments for a recipe
(design §8.3), the BetterGI files kept verbatim, per-character combat macro
data, and a report of which routes can run today and why the others cannot.

No command consumes a pack yet. Its attachments go into a recipe's
`recipe.json` (`attachments`) and its action nodes into the recipe's nodes;
`aliceloop recipe check` then validates the references and digests. Choosing
runnable routes and placing them automatically is the job of the cook
harness (`aliceloop cook`): attach a route file and it is copied into the
recipe's `attachments/` for the model to register with `put_attachment`.

```sh
aliceloop import bettergi --scripts path/to/bettergi-scripts-list --out genshin-pack \
  [--map path/to/BetterGI/map/dir] [--combat path/to/strategies]
```

The command reads only local files and downloads nothing. `--out` must not
exist or must be empty. `--combat` defaults to `<scripts>/repo/combat`.
`--map` is optional: when given, the importer looks for an image whose name
contains `Teyvat` (preferring the 2048-scale one), records its path and
SHA-256 as an external `world_map` attachment, and lists BetterGI's
`*_SIFT.*` feature files. It never copies them.

## Pack layout

~~~text
genshin-pack/
  manifest.json                 pack manifest (aliceloop.attachments/1)
  map.json                      the BetterGI Teyvat frame in BetterGI's terms
  map/bettergi_teyvat.json      node.MapFrame attachment
  routes/<info.name>.json       node.Route attachment per route
  bettergi/pathing/<origin>     the BetterGI file, verbatim plus "frame": "map.json"
  combat/<strategy>.json        per-character macro data
  import-report.md              what runs, what does not, and why
~~~

`manifest.json` holds:

- `attachments`: `recipe.Attachment` entries (`route`, `map_frame`) with SHA-256, ready to copy into a recipe.
- `external`: attachments the pack refers to but never contains. `bettergi_teyvat_map` (`world_map`) is `supplied` (with the owner's local path and hash), `not_supplied` or `ambiguous`.
- `files`: the other pack files with their hashes.
- `routes`: one entry per BetterGI file, broken ones included, with the origin path, `map_name`, `bgi_version`, the execution plan (`steps`), the gaps and a status.
- `action_nodes`: every recipe node a waypoint names as its arrival action, with a verdict and, for `combat_script`, the translated script.
- `combat`: one entry per strategy file.

The command validates the pack before it returns: every hash, the route and
frame files decoded strictly against their `pkg/node` types, the
route → frame → world_map references, the plan's waypoint ids, and that every
action node a route names is listed.

## Frame

BetterGI localizes on a Teyvat map image of 22 × 19 blocks of 2048 px.
`TeyvatMap.cs` puts the game origin at image pixel
(16 × 2048, 12 × 2048) = (32768, 24576), and `SceneBaseMap.cs` converts with
`game = (origin − image_px) / (2048 / 1024)` on both axes: BetterGI game
coordinates are at the "1024 level", two image pixels per unit.

`node.MapFrame` relates coordinates to the image as
`image_px = origin + coordinate × scale` and can flip only y. BetterGI flips
both axes (its x grows west), so the frame `bettergi_teyvat` uses
`frame_x = −game_x`, `frame_y = game_y` with origin (32768, 24576), scale 2
and `y_axis: up`. Its units, `bettergi_game_east_north`, are BetterGI game
units with x east and y north. The verbatim BetterGI file keeps the original
coordinates.

The frame constants were read from BetterGI 0.66.3-alpha.1 (`main` at
`39bb31b`). Routes are flagged `out_of_frame` when `map_name` is not
`Teyvat` (a missing `map_name` means Teyvat, as in BetterGI) or `bgi_version`
is newer than that version or unreadable. Their routes are still written, in
BetterGI's own units without a frame.

## Routes

Each waypoint becomes a `node.RouteWaypoint`: id `p<id>`, frame coordinates,
`move` = BetterGI's `move_mode` unchanged, `action` = the recipe node that
runs BetterGI's action on arrival, named `BetterGI.<action>` plus a digest of
`action_params` when there are any. A route's `steps` say how the waypoints
run: consecutive `path`/`target` waypoints form a `navigate` leg (an
`AliceNavigate` with `target.waypoints` restricted to them, `targets` marking
precise stops), and `teleport` and `orientation` waypoints are steps of their
own between legs.

Every construct is classified:

| Class | Meaning |
| --- | --- |
| `mapped` | an existing node type runs it from the pack's data |
| `needs_data` | an existing node type runs it once the owner or game supplies data the pack lacks (team slots, a pickup template) |
| `engine_gap` | no AliceLoop node type does it yet |
| `out_of_frame` | the route is not on the pack's frame |
| `invalid` | BetterGI itself would reject it, or the file is not a route |

A route's status is `runnable` or its most severe gap. Move modes and the
localizer are classified by asking `node.Route.Validate` and
`node.NavigateParams.Validate`, so the report changes as AliceLoop's
node types implement them. Mapped today: waypoint types `path` and `target`, move mode
`walk`, actions `log_output` (a `DoNothing` node) and inline `combat_script`
macros on the current character. BetterGI's realtime auto-pick (on unless a
route's `config` turns it off) is `needs_data`: an `AliceNavigate` reflex that
presses F on the pickup prompt, whose template the pack cannot carry.

No BetterGI route runs today. Genshin's HUD shows no coordinates, so routes
on the Teyvat frame localize with the `minimap` localizer (design §5). It runs
since 2026-10-31, but it needs data a pack cannot carry: the minimap's
circle, pointer and scale measured on the owner's client, and the Teyvat
world map image (`bettergi_teyvat_map`), so it is a `needs_data` gap on
every route on the frame. Every route in the repository also contains a
`teleport` waypoint, and teleport to a coordinate has no node yet. The
report's summary shows the counts today and with the localizer's data
supplied.

Against `bettergi-scripts-list` at `0a16996` (5315 routes): 0 runnable,
5108 `engine_gap`, 204 `out_of_frame`, 3 `invalid`. These counts were taken
while the localizer was still an engine gap; every route on the frame there
also has a `teleport` waypoint, so the reclassification does not change them.

BetterGI constructs with no AliceLoop node type: `teleport` and
`orientation` waypoints; move modes `run`, `dash`, `fly`, `jump`, `climb`,
`swim`; actions `fight`, `stop_flying`, `up_down_grab_leaf`, `force_tp`,
`pick_around`, `nahida_collect`, `hydro_collect`, `electro_collect`,
`anemo_collect`, `pyro_collect`, `mining`, `linnea_mining`, `fishing`,
`exit_and_relogin`, `wonderland_cycle`, `set_time`, `use_gadget`,
`pick_up_collect`, `normal_attack`, `elemental_skill`; and inline
`combat_script` that uses an unsupported command.

## Combat strategies

The parser follows BetterGI's `CombatScriptParser` and `CombatCommand`:
lines split on newlines and `;`, `//` and `#` comment lines, full-width
`（），` normalized; `<character> <commands>` split at the first space outside
parentheses (strategy files require the character; a waypoint's inline
script defaults to the current character); `|` separates parts, `,` separates
commands, and `round(1,3-5)` at the start of a part limits the rest of that
part to those fight rounds. Commands BetterGI rejects (unknown methods,
missing arguments, unbalanced parentheses, a missing character) make the
script `invalid`.

Each command becomes a macro step naming the Maa action that performs it.
Keys are Win32 virtual-key codes, since BetterGI runs only on Windows:

| BetterGI | Step | Maa action |
| --- | --- | --- |
| `e`, `skill` | tap E | `ClickKey` |
| `e(hold)` | hold E 1000 ms (BetterGI's `KeyType.Hold`) | `LongPressKey` |
| `q`, `burst` | tap Q (BetterGI first checks readiness and retries) | `ClickKey` |
| `attack(s)` | left click every 200 ms while time remains | `Click` |
| `charge(s)` | hold the left button, 1000 ms by default | `LongPress` |
| `wait(s)`, `after(s)` | wait (BetterGI reads only the first argument) | `DoNothing` + `post_delay_ms` |
| `walk(dir,s)`, `w/a/s/d(s)` | hold W/A/S/D | `LongPressKey` |
| `jump`, `j` | tap Space | `ClickKey` |
| `click`, `click(left)` | left click | `Click` |
| `keydown/keyup/keypress(K)` | key down/up/tap | `KeyDown`/`KeyUp`/`ClickKey` |
| `scroll(n)` | wheel n notches (n × 120) | `Scroll` |

Unsupported (the step records why): `e(wait)` and `e(fast)` (skill-cooldown
recognition), `ready` and `check` (BetterGI's fight loop), `dash` (right
mouse button), `mousedown`/`mouseup` (no button state), `moveby` (relative
mouse move), `click(right|middle)` and mouse buttons in key commands.
BetterGI's per-character special actions (`AvatarSpecialAction`) are not
reproduced. JSON strategies (`JsonCombatStrategyParser`) are listed but not
translated. A script that switches to named characters is `needs_data`: the
owner's team decides which slot key each character is on.

## Licenses

- **bettergi-scripts-list** has no license file at the time of writing, so
  its routes and strategies are all rights reserved by their contributors.
  A pack contains copies and derivatives of them and is for the owner's
  local use only; the report says so, using the license file it finds (or
  does not find) in the checkout. AliceLoop's tests use synthesized fixtures
  in the same shape (`pkg/bettergi/testdata`), not copied routes.
- **better-genshin-impact** is GPL-3.0. AliceLoop uses facts read from its
  source (map constants, enum names, the DSL grammar), not its code.
- **Map images, SIFT feature files, templates and models** are game artwork
  or BetterGI build outputs. A pack never contains them; the world map is an
  external attachment the owner places in their own recipe.
