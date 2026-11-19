"""Writes examples/aion2_main_quest/recipe.json; then run
`aliceloop recipe generate examples/aion2_main_quest` for the pipeline.

    python examples/aion2_main_quest/gen/generate.py examples/aion2_main_quest/recipe.json

The main quest on an estimated state (docs/state-design.md §13). The state
block (facts.py) reads the screen into fields; the dispatch (decide.py)
decides on them in four tiers: staying alive, what blocks the screen, the
activity under way, the quest's next step by the tracker's verb. The
dungeons and the Subspace are dungeons.py. The recipe before this rebuild
is the tag aion2-main-quest-v1.
"""
import hashlib
import json
import os
import sys

import decide
import facts
import farm
import readings
from aion2 import nodes, screens

readings.define()

# The game's fight (docs/combat.md §9, §13), declared once; each fight's
# node adds its own limits. The owner's settings (2026-11-17): the game's
# macro on F10 runs every attack skill, an attack selects an enemy nearby
# and walks the character to it, turning it; the camera is the player's.
# The engine holds F10 and watches the target's health fall.
COMBAT = {
    "roles": {
        "target.present": decide.f("target.present", **{"is": True}),
        # an enemy within the chase, never a trap or a quest object. A
        # distance OCR does not read (a Baby Forest Slink's read "m" or
        # nothing for seconds, and the fight gave its Tab target up as
        # unknown, live 2026-11-17) does not hold the fight back: only one
        # read beyond 25 m does
        "target.wanted": decide.all_(decide.ENEMY, decide.not_(decide.FORBIDDEN),
                                     decide.any_(decide.NEAR(25), decide.f("target.distance", known=False))),
        "target.forbidden": decide.FORBIDDEN,
        "self.hit": decide.HIT,
        # a conversation or a death ends a fight at once (ui.halt: three
        # readings, not every window's OCR)
        "fight.exit": decide.f("ui.halt", **{"in": ["dialogue", "choice", "dead"]}),
        # a cut-in hides the HUD: no input, the fight's clock stops
        "fight.frozen": decide.f("ui.hud", **{"is": False}),
    },
    "numbers": {"target.hp": "target.hp", "target.distance": "target.distance", "self.hp": "self.hp"},
    # Tab selects the nearest enemy; the game's own selection on attack
    # reaches only the monsters beside the character, and with those dead
    # the held macro swung at the air while others stood 10 m off (live,
    # 2026-11-17). A Tab that selects nothing: the camera turns 90 degrees
    # and Tab again, a whole turn at most, as a player looks round. Three
    # Tabs 1.5 s apart before a look, and a look at 120 degrees a second,
    # were too slow to watch (live, the same day).
    "acquire": {"kind": "key", "key": "TAB", "tries": 1, "look_deg": 90},
    "face": "auto",
    # The engine walks in as a player does (owner, 2026-11-17): the camera
    # turns smoothly at the selected enemy's plate and W is held while it
    # is nearly ahead; within 2 m of the reach the macro starts (lead), and
    # there the game turns the character.
    # A target whose plate is not on the screen (off it, or a plate without
    # a health bar) is walked to by the game on the held macro, in place of
    # a look round: a watchstone's barless plate was looked for in circles
    # (live, 2026-11-17).
    # The walk runs now and then (owner, 2026-11-20: rush at the monster,
    # sprinting with Shift at times): Shift held with W from 12 m, a second
    # at least (a short press is the evasion), 4 s on full stamina, 6 s to
    # get it back, as the route's follow does.
    "approach": {"kind": "manual", "key": "F10",
                 "sprint": {"key": "SHIFT", "stamina_s": 4, "rest_s": 6, "from": 12}},
    "rotation": {"kind": "hold", "key": "F10"},
    # Shift is the evasion on foot; the macro's key is let go first
    "evade": {"key": "SHIFT", "release": True, "min_interval_ms": 3000},
    "deselect": "ESC",
    # blows land from 2-5 m on the distance's reading; one dash struck from
    # 11 m (own recording, 2026-11-17)
    "reach": 5, "lead": 2,
    # a potion while the macro is held, the macro kept (owner, 2026-11-17)
    "keys": [{"name": "potion", "key": "X", "phase": "any", "min_interval_ms": 3000,
              "when": decide.f("self.hp", max_ratio=0.4)}],
    "move": {"forward": "W", "back": "S", "left": "A", "right": "D", "jump": "SPACE"},
    # The selected enemy's name plate: its health bar under the name,
    # exactly (240, 49, 76) on a live capture (2026-11-17: a range from 50
    # green up missed it, and the camera followed nothing), (248-255, 66-82,
    # 72-95) on the owner's compressed recording of the same day, 1000-
    # 1420 pixels at full health and some 160 at an eighth, followed on
    # every frame with a target; an enemy fighting nearby shows one too, the
    # character's own bar the same red at the screen's centre (ignored, with
    # the red "Select target." over it). The old range, measured on
    # 2026-11-03, stopped at 72 green and lost the plate on many frames.
    # Searched over the middle of the screen, y 120-900: the chat's red lines
    # at the bottom left and the key hints at the right were taken for plates
    # (live, 2026-11-17). A plate's bar is solid and 7-11 px tall at full or
    # hurt; red text, a chat line, a flash or red ground is taller and sparse
    # (fill 0.23-0.37): max_height 14, min_fill 0.7.
    # Across the screen's whole width since 2026-11-20: a target at the
    # screen's left or right edge (x below 150 or past 2190) went unread and
    # the camera never turned to it, its plate cut by the edge. Left out at
    # the top right, x 2160-2560 and y 90-540: the minimap, whose enemies
    # are dots of the bar's red, and the quest tracker's red progress bar.
    "marker": {"boxes": [[0, 120, 2560, 780]],
               "color": {"lo": [225, 35, 55], "hi": [255, 100, 115]}, "min": 60, "max_height": 14, "min_fill": 0.7,
               # The crosshair, the white dot between the character's name
               # and its bar, is at (1280, 618) live; the owner wants it kept
               # on the monster (2026-11-17). The plate is over the monster's
               # head, so the camera holds the plate's bar 60 px above the
               # crosshair, y 558 (aim_y 0.3875): the dot lands on the body.
               # Held at y 461 instead, the camera looked down from above.
               # Left out: the character's own name and bar under the dot
               # (x 1220-1340, y 599-632 live; it drifts as the character
               # runs, read at x 1100-1190 and down to y 690). The red
               # "Select target." is no bar by its shape: a box over it hid
               # a target's plate.
               "ignore": [[1060, 595, 440, 140], [2160, 90, 400, 450]], "hfov_deg": 74.8, "aim_y": 0.3875},
    # The enemies' name plates by the detector (docs/sight.md; the weights
    # are not in the repository: ~/.aliceloop/sight/models/aion2-plates.onnx).
    # Live 2026-11-20 on CUDA: 17.7 ms a frame in the model. Its boxes are
    # the marker's less the top right: the quest tracker's title was taken
    # for a plate on the public recordings.
    "sight": {"model": "aion2-plates", "foes": ["mob_plate"], "conf": 0.35,
              "boxes": [[0, 120, 2160, 780], [2160, 540, 400, 360]]},
    # the camera follows the target while the game walks in and turns the
    # character, as a player watches what they fight (owner, 2026-11-17)
    # a look turns at up to 240 degrees a second, easing in and out.
    # lag_ms: how long a mouse move takes to show on a frame. A fight's
    # frame comes 20 times a second (43 ms a capture, live 2026-11-18);
    # guessed at the default 150 ms the engine took moves already on the
    # screen for moves to come, stopped short of the target and crept the
    # rest in jerks. 40 ms settles in one motion for a real lag of 40-300 ms
    # in the simulated world. 80 since 2026-11-20: with frames stamped as
    # their capture starts and every tick's move logged live, each frame
    # showed 2-5 degrees more turn left than the engine expected at the
    # rate it turned, a real lag of 65-85 ms (the helper's glide adds to
    # the game's own), and the aim jumped up a frame apart.
    # pitch_band_deg, pitch_limit_deg: the view went high and low in a fight
    # and at times looked straight down (owner, 2026-11-18); the pitch leaves
    # the plate where it is within 6 degrees of its line and a fight's pitch
    # stays within 12 of where it began.
    # face_deg: the crosshair is put on an enemy seen within 4 degrees, in
    # yaw and pitch, before Tab selects it (owner, 2026-11-20: a person puts
    # the crosshair on the monster and locks it); 12 left it beside it.
    "camera": {"yaw_px_per_degree": 7.2, "pitch_px_per_degree": 13.6, "follow": True, "look_deg_per_s": 240,
               "lag_ms": 80, "pitch_band_deg": 6, "pitch_limit_deg": 12, "face_deg": 4},
    # a level 4 monster dies to one or two blows: its bar goes full, half,
    # gone within half a second and the chat names no kill, so a target
    # that went after its health fell at all was killed
    # a fight's frame takes 0.2-0.4 s to read here (the OCR): facts up to a
    # second old still hold the macro, where 0.5 s let it go between frames
    # and the macro fired its first skill alone (live, 2026-11-17)
    # a Tab's target shows on the next frame or two: 0.7 s, not 1.5
    # lost_ms: a frame is read every 0.3 s or so, and a plate that blinks
    # out for one must not start a look for the target (half a second did)
    "timing": {"kill_hp": 0.95, "stale_ms": 1000, "select_every_ms": 700, "lost_ms": 1000},
}

decide.define()
# the fight alone, for testing it: --entry Farm (farm.py)
farm.define()

# The camera's calibration at the start of a run (docs/selfcal.md) on a calm
# view of the world: the HUD up, nothing selected, no menu.
nodes.append({"name": "Calib.Calm", "recognition": decide.cond(decide.all_(
    decide.f("ui.screen", eq="world"), decide.f("target.kind", eq="none"))), "action": {"type": "DoNothing"}})
self_calibrate = {"when": "Calib.Calm",
                  "mask": [[0, 0, 520, 70], [2140, 0, 420, 620], [0, 1060, 640, 380], [700, 1200, 1100, 240],
                           [2290, 1100, 270, 340], [1140, 440, 280, 660]],
                  "yaw_px_per_degree": 7.2, "pitch_px_per_degree": 13.6, "hfov_deg": 74.8}

game = {"id": "aion2", "title": "Aion 2 (Steam JP client, English UI, 2560x1440 client area)",
        "window_title": "AION2", "process_name": "AION2.exe", "language": "en", "platform": "windows",
        "start_screen": "world", "other_start_screens": ["dialogue"], "elevated": True}
entries = [{"name": "MainQuest", "description": f"Advance the main quest: up to {decide.GO_MAX} auto-moves with their dialogues, interactions and fights",
            "timeout": "60m"}]
avoid = ["Purchase", "Recharge", "Shop", "Auction", "Delete Character", "Buy", "Sell", "Spiritstone"]

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
SOURCES = {"dialogue_choice.png": "crop [1540 930 64 52] of a live 2560x1440 frame, a new character choosing Arisel's topic Lost Supplies (2026-11-14 00:41)",
           "dialogue_f.png": "crop [1238 1367 60 34] of the live 2560x1440 Nania dialogue frame (cook 20261103T062424Z-a99fea49 img-0015)",
           "menu_close.png": "crop [2491 36 37 37] of ep2 (YouTube AmupLryK21M) 30:50+38 s (the skill window), 1080p scaled to 2560x1440",
           "target_quest.png": "crop [1116 46 24 22] of a live 2560x1440 frame with a Daminu Forest Kerubar selected (2026-11-03 16:12)",
           "marker_red_18.png": "the red goal diamond at ep2 (YouTube AmupLryK21M) 35:35.9 [944 716 16 20] of 1080p, scaled to 2560x1440 at 18 px, outside it green",
           "marker_red_23.png": "the same diamond at 23 px",
           "marker_red_29.png": "the same diamond at 29 px",
           "target_flag.png": "crop [1492 66 24 32] of the walkthrough ep1 at 1774 s (a Forest Dratona selected), 1080p scaled to 2560x1440"}


def attachments():
    """Every template under image/, pinned by SHA-256."""
    out = []
    for name in sorted(os.listdir(os.path.join(ROOT, "image"))):
        with open(os.path.join(ROOT, "image", name), "rb") as f:
            digest = hashlib.sha256(f.read()).hexdigest()
        out.append({"id": "image." + name.rsplit(".", 1)[0], "kind": "image", "path": "image/" + name, "sha256": digest, "source": SOURCES[name]})
    return out


recipe = {"version": "aliceloop.recipe/1", "name": "aion2_main_quest", "game": game,
          "client_size": [2560, 1440], "entry": "MainQuest", "nodes": nodes, "screens": screens,
          "avoid": avoid, "attachments": attachments(), "entries": entries, "recoveries": decide.RECOVERIES,
          "self_calibrate": self_calibrate, "state": facts.STATE, "combat": COMBAT}
with open(sys.argv[1], "w", encoding="utf-8", newline="\n") as f:
    json.dump(recipe, f, ensure_ascii=False, indent=2)
