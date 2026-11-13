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
import readings
from aion2 import nodes, screens

readings.define()

# A fight (docs/combat.md): the fields every fight shares. Boxes are client
# pixels of the 2560x1440 client, measured on live frames on 2026-11-03
# unless said otherwise; the name colour is widened for the walkthroughs and
# not yet measured live (docs/aion2_facts.md §8).
COMBAT_SPEC = {
    "client_size": [2560, 1440],
    "name": [1000, 30, 600, 50], "name_color": {"lo": [165, 135, 0], "hi": [255, 235, 115]}, "name_min": 300,
    # the field above the HUD, the minimap and the tracker; the character's
    # own bar, the same red at the screen's centre, is ignored
    "marker": [[150, 120, 2040, 440], [150, 560, 2260, 640]],
    "marker_color": {"lo": [210, 35, 60], "hi": [255, 72, 165]}, "marker_min": 30,
    "ignore": [[1180, 520, 200, 230]],
    # 984-1226 red at 774/919 HP: full is 288 px from 939
    "hp": [939, 1284, 288, 3], "hp_color": {"lo": [170, 0, 20], "hi": [255, 90, 160]},
    "skills": [
        # each slot's ready level is learned from its icon; R and T are
        # guesses for the two slots after E (docs/aion2_facts.md §2)
        {"name": "potion", "key": "X", "slot": [932, 1312, 36, 36], "hp_below": 0.4, "no_target": True, "interval_ms": 3000},
        {"name": "skill_e", "key": "E", "slot": [1488, 1378, 42, 40]},
        {"name": "skill_2", "key": "R", "slot": [1550, 1378, 42, 40]},
        {"name": "skill_3", "key": "T", "slot": [1613, 1378, 42, 40]},
        {"name": "left", "key": "LMB", "interval_ms": 500},
        {"name": "right", "key": "RMB", "interval_ms": 500},
    ],
}
# level_deg: every fight first pushes the camera down to its limit and
# raises it 55 degrees, the view ahead (live test, 2026-11-14: a camera
# left facing the sky saw no enemy); look_deg: with nothing to select it
# turns 60 degrees and selects again, all round
COMBAT = {"spec": COMBAT_SPEC, "hfov_deg": 74.8, "yaw_px_per_degree": 7.2, "pitch_px_per_degree": 13.6,
          "level_deg": 55, "look_deg": 60,
          # the pitch holds the target's overhead bar at 40% of the screen's
          # height: walking in slid it off the bottom (live, 2026-11-14)
          "aim_y": 0.4,
          # the checks (far, unwanted, forbidden, hit, the target) once a
          # second; the frames between aim: a check costs half a second
          "check_every_ms": 1000,
          # the camera holds the target tight and the character walks in
          # only when nearly facing it: a 3 degree dead band and walking
          # within 30 degrees left the target off to one side, sliding
          # off the screen as the character closed in (live, 2026-11-14)
          "face_deg": 12, "aim_deadband_deg": 1.5, "aim_response": 8, "camera_lag_ms": 150,
          # A and D in turn while in reach, as a player moves in a fight
          # (the owner wants it kept, 2026-11-14); the camera must hold
          # the target meanwhile
          "strafe_ms": 2500, "evade": "SHIFT", "exit": ["Dlg.Icon", "Dead"], "end_after_ms": 3000}

decide.define(COMBAT)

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
          "self_calibrate": self_calibrate, "state": facts.STATE}
with open(sys.argv[1], "w", encoding="utf-8", newline="\n") as f:
    json.dump(recipe, f, ensure_ascii=False, indent=2)
