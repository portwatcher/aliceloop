"""Writes examples/aion2_main_quest/recipe.json; then run
`aliceloop recipe generate examples/aion2_main_quest` for the pipeline.

    python examples/aion2_main_quest/gen/generate.py examples/aion2_main_quest/recipe.json

The main quest as one dispatch loop (docs/aion2_main_quest.md). Every pass
judges a fresh frame and takes the first state that holds:

    dialogue   tap F fast until the world HUD is back
    cast bar   wait ("Searching...")
    F prompt   press F, only near the tracked objective
    target     LMB/RMB in range, aim and walk closer out of range
    combat     Tab to select an enemy at a "Defeat ..." objective
    auto move  wait while "Auto Move(Nm)" walks
    tracker    Alt+1 (a true chord): auto-move to the first main objective,
               which also opens an NPC's dialogue on arrival
    unknown    wait (loading, cut-ins)

Alt+1 is the run's unit of progress: after GO_MAX of them the loop ends
on the world screen.
"""
import hashlib
import json
import os
import sys

from aion2 import (ALT, ESC, KEY_1, KEY_F, KEY_W, LMB, RMB, SPACE, R_AUTOMOVE, R_CAST, R_DEATH, R_REVIVE, R_DLG_ICON, R_FIELD_PARTS, R_HP, R_HUD, R_PROMPT,
                   R_MODE, R_PLACE, R_POPUP, R_TARGET, R_TARGET_DIST, R_TARGET_DIST2, R_TRACK, R_TRACK_DIST, R_TRACK_ICON, TAB, absent, add, blocked, combo, color, done, entry,
                   fight, gated, idle, nodes, number, ocr, presence, refs, screen, screens, template, text)

# Alt+1 presses one run may make: a quest step takes one to three (walk,
# then arrive or talk), so about twenty to sixty steps.
GO_MAX = 60
# Tab presses at a combat objective: enemies respawn or walk in, and one
# that is out of Tab's reach is never selected.
TARGET_MAX = 400
# Resurrections one run may make before a death stops it.
REVIVE_MAX = 3
# Dungeon moves one run may make, each one decision of the run's model
# (run_model_calls bounds them too): about 1.5 s of walking each.
DG_MAX = 400
# Mouse units of one turn and one tilt (600 turned the camera about a
# quarter of a circle on 2026-11-03; not measured exactly).
DG_TURN, DG_PITCH = 300, 250
DG_RULES = ("A third-person 3D action game, inside a story dungeon with no auto-move. Steer the character to the quest "
            "objective named in the tracker at the top right. A tall orange light pillar on the screen marks the objective, "
            "and the minimap at the top right shows the character's arrow at its centre and the objective's diamond icon. "
            "Go forward when the pillar or the way to it is ahead and the path is open. Turn toward the pillar or the "
            "minimap's diamond when it is to one side, and turn away from a wall or rock right in front. Jump forward at a "
            "ledge or cliff edge when the objective lies below or beyond it: a fall into water is safe. In water (the key "
            "hints at the bottom right read <Swim>) follow the tracker's objective: to dive or go deeper, tilt the camera "
            "down and swim forward; tilt it up to surface. The purple arc beside a swimming character is its breath: when "
            "it runs low, head up. Read the tracker's newest objective line. Do not turn back and forth.")

# Screens. The world shows the HP/MP numbers; a cinematic dialogue hides
# them and shows its F continue icon.
ocr("Hud", "[0-9]+/[0-9]+", R_HUD)
template("Dlg.Icon", "dialogue_f.png", R_DLG_ICON)
screen("world", "Hud")
screen("dialogue", "Dlg.Icon")
add({"name": "Is.Unknown", "recognition": {"type": "AliceScreen", "screen": {"expect": ["unknown"]}}, "action": {"type": "DoNothing"}})

# The tracker. OCR reads "[Lv. 2]" and "[Lv.2]"; the distance is its own
# box at the end of the title line, "0m" also read "Om".
ocr("Track.Main", r"\[L[vy]\.? ?\d+\]", R_TRACK)
ocr("Track.Near", r"(^|[^0-9])[0-5Oo]m$", R_TRACK_DIST)
ocr("Track.Combat", r"(?i)(defeat|kill|slay|hunt|eliminate|subdue|destroy|repel|exterminate|purge)", R_TRACK)
# The gold diamond left of the quest title, in the world (y 395) and in a
# dungeon (y 431), where the title has no "[Lv. N]" and no distance.
color("Track.Icon", R_TRACK_ICON, [190, 165, 70], [235, 215, 120], 12)
absent("Track.NoLevel", "Track.Main")
# The tracker's icon colour missed on every frame from the lake to the boss
# (walkthrough ep1); the dungeon's name over the minimap stands in for it.
DUNGEON = r"Clione ?Lake ?Cave"
ocr("Dg.Named", DUNGEON, R_PLACE)
combo("Track.Tracked", "Or", ["Track.Icon", "Dg.Named"])
combo("Dg.Mode", "And", ["Hud", "Track.Tracked", "Track.NoLevel"])
# Clione's boss: its objective, and its name in the top bar, white where an
# enemy's is yellow, without an overhead bar (walkthrough ep1 24:51-25:10).
ocr("Stage.Boss", r"Subdue ?Lake ?Guardian", R_TRACK)
absent("Stage.NotBoss", "Stage.Boss")
ocr("Tgt.Boss", r"Lake ?Guard", R_TARGET)
# A tutorial window ("Stagger" before the Lake Guardian) closes with Esc.
ocr("Popup.Close", r"^Esc ?Close$", R_POPUP)
# How the character moves, from the key hints' title at the bottom right:
# "Hide <Ground> Co..." on foot, "Hide <Swim> Contr..." in water (Clione
# Lake Cave, 2026-11-03), where Space no longer jumps.
ocr("Mode.Ground", r"Ground", R_MODE)
ocr("Mode.Swim", r"Swim", R_MODE)
ocr("Mode.Flight", r"Flight", R_MODE)

# The Subspace of Ascension after Clione (walkthrough ep2 35:01-36:12): three
# rooms, a mirror to fly into in each; a fade between them hides the HUD.
# Its name stands over the minimap; the tracker's quest icon is red there.
ocr("Sub.Named", r"Subspace ?of ?Ascension", R_PLACE)
# The red diamond the game draws on the goal in the view (a mirror, and each
# Flight Circle on the way), 14-22 px tall at 1080p as it nears: one crop
# from ep2 35:35.9 at three sizes, the background green (masked). The view
# without the quest tracker, whose own red icon is the same diamond; the
# video's blur scored the true diamond 0.58-0.73, nothing else over 0.6.
add({"name": "Sub.Marker", "recognition": {"type": "TemplateMatch", "roi": [200, 160, 1860, 1060],
     "image": {"templates": ["marker_red_18.png", "marker_red_23.png", "marker_red_29.png"], "threshold": [0.6, 0.6, 0.6],
               "method": 5, "green_mask": True, "order_by": "Score"}},
     "action": {"type": "DoNothing"}})
absent("Hud.Gone", "Hud")

# Interaction: "F Talk" and "F Interact" read as one word or two.
ocr("Prompt", r"^F ?[A-Z][a-z]+$", R_PROMPT)
ocr("Cast", r"[a-z]ing\.*$", R_CAST)
ocr("AutoMove", r"(?i)auto ?move", R_AUTOMOVE)

# Death: "Default Resurrection" (at the nearest Kibelisk) is free and takes
# effect at once although its timer still ran (8 min 29 s left on
# 2026-11-03: a loading screen, then full HP 300 m from the objective).
# "Manual Resurrection" spends a Resurrection Spiritstone and is avoided.
# Live OCR read "Youhavedied." without spaces (the batch cache), stored
# frames read them: every space is optional.
ocr("Dead", r"You ?have ?died", R_DEATH)
ocr("Revive", r"^Default ?Resurrection$", R_REVIVE)

# HP: a fight is ours to answer while it is below its maximum (the owner's
# teaching: an enemy hitting the character comes first). It also stays
# below while it regenerates after a fight, about ten seconds.
HP = r"^(\d+)/(\d+)$"
ocr("Hp.Cur", r"^\d+$", R_HP, replace=[[HP, "$1"]])
ocr("Hp.Max", r"^\d+$", R_HP, replace=[[HP, "$2"]])
add({"name": "Hp.Hurt", "recognition": {"type": "AliceCompare", "compare": {
    "left": number("hp", "Hp.Cur"), "op": "lt", "right": number("max", "Hp.Max")}}, "action": {"type": "DoNothing"}})

# Targeting. Tab selects the nearest enemy and the top bar shows its name
# and distance; the selected enemy's overhead health bar is the one pink
# bar in the field (the top bar itself is outside R_FIELD_PARTS).
ocr("Tgt.Name", r"[A-Za-z]{3,}", R_TARGET)
absent("Tgt.None", "Tgt.Name")
# An enemy's name is yellow, an object's (the supply chest) teal: 860 and
# 854 yellow pixels on two enemies, 277 on the chest's bar.
color("Tgt.Enemy", R_TARGET, [200, 150, 0], [255, 230, 110], 500)
# Not anchored at the end: the crop also reads "7ms" (the icon after it).
ocr("Tgt.NearText", r"(^|[^0-9])[0-4Oo]m", R_TARGET_DIST)
ocr("Tgt.Far", r"(^|[^0-9])([5-9]|[1-9][0-9]+)m", R_TARGET_DIST)
ocr("Tgt.Far2", r"(^|[^0-9])([5-9]|[1-9][0-9]+)m", R_TARGET_DIST2)
combo("Tgt.FarSure", "And", ["Tgt.Far", "Tgt.Far2"])
# Chased up to 25 m: a Balaur Watchstone at 35 m was never reached while a
# Draconute beside the character killed it (2026-11-03).
ocr("Tgt.Chase", r"(^|[^0-9])([5-9]|1[0-9]|2[0-5])m", R_TARGET_DIST)
ocr("Tgt.TooFar", r"(^|[^0-9])(2[6-9]|[3-9][0-9]|[1-9][0-9]{2,})m", R_TARGET_DIST)
# In range when it reads 0-4 m, or when no distance of 5 m or more reads:
# the single digits are the ones OCR loses ("1m" read "me" on 2026-11-03
# while a Draconute beside the character killed it). An attack out of
# range swings at the air until Tgt.Far reads and stops it.
absent("Tgt.NotFar", "Tgt.Far")
combo("Tgt.Near", "Or", ["Tgt.NearText", "Tgt.NotFar"])
# A quest enemy carries the yellow diamond, over its head and left of its
# level in the top bar (the owner's teaching): 0.79-1.00 on five quest
# targets, 0.50 on the supply chest, 0.40 with no target.
template("Tgt.Quest", "target_quest.png", R_TARGET, threshold=0.7)
absent("Tgt.NotQuest", "Tgt.Quest")
combo("Tgt.Fight", "Or", ["Tgt.Quest", "Hp.Hurt"])
combo("Tgt.Drop", "Or", ["Tgt.NotQuest", "Tgt.TooFar"])
combo("Tgt.Lost", "Or", ["Tgt.None", "Tgt.Far"])
# The bar runs from #F0405A (full) to #F72D94 at its low end; the pink sky
# over the forward base (#C44B56, #CD6268, #D26F76) stays below its red.
# A nearer bar reads darker (#DC2F47 to #E9324C beside the player).
for i, r in enumerate(R_FIELD_PARTS, 1):
    color(f"Tgt.Marker{i}", r, [210, 35, 60], [255, 72, 165], 30, connected=True)
combo("Tgt.Marker", "Or", [f"Tgt.Marker{i}" for i in range(1, len(R_FIELD_PARTS) + 1)])
# Gone when the yellow name is: the name's OCR blinks under attack effects
# and cut fights short (2026-11-03, two rounds out of twelve).
absent("Tgt.Gone", "Tgt.Enemy")

LOOP = ["MQ.Revive", "MQ.Dead", "MQ.Popup", "MQ.Dialogue", "MQ.Cast", "MQ.Interact", "MQ.FlyUp", "MQ.Fly", "MQ.DgBoss", "MQ.Fight", "MQ.Attack", "MQ.Defend", "MQ.Approach", "MQ.Cycle", "MQ.Target",
        "MQ.DgTarget", "MQ.DgFollow", "MQ.DgNav", "MQ.Moving", "MQ.Go", "MQ.End", "MQ.Wait"]
L = refs(*LOOP)
STUCK = refs("MQ.Stuck")
# A step whose guard missed on its rescans, or a pass where nothing matched
# for the node timeout, goes round the loop once more before it is a blocker.
RETRY = refs("MQ.Retry")

entry("MainQuest", L, STUCK)
idle("MQ.Retry", {"type": "DirectHit"}, L, STUCK, post=500, max_hit=300)

# Resurrect at the Kibelisk up to REVIVE_MAX times a run (the owner's
# request); a death beyond that is a place the loop cannot pass, and stops.
gated("MQ.Revive", {"type": "And", "all_of": ["Dead", "Revive"]},
      {"readings": [text("dead", "Dead"), text("revive", "Revive")],
       "when": {"all": [{"roi": "dead", "not_empty": True}, {"roi": "revive", "contains": "Resurrection"}]}, "click": "revive"},
      L, RETRY, post=5000, max_hit=REVIVE_MAX)
add({"name": "MQ.Dead", "recognition": {"type": "And", "all_of": ["Dead"]},
     "action": {"type": "AliceResolve", "resolve": {"kind": "death", "reason": f"main quest: died again after {REVIVE_MAX} resurrections this run"}},
     "post_delay_ms": 0})

# Dialogue: rapid F taps fast-forward the text and advance the lines (the
# owner's teaching, 2026-11-03). They go on through the frames between lines,
# where the icon blinks out, and stop as soon as the world HUD is back.
combo("Dlg.Over", "Or", ["Hud"])
gated("MQ.Dialogue", {"type": "And", "all_of": ["Dlg.Icon"]},
      {"readings": [presence("icon", "Dlg.Icon")], "when": {"roi": "icon", "not_empty": True},
       "macro": [{"key": KEY_F}, {"wait_ms": 180}], "repeat": 50, "watch": [{"node": "Dlg.Over"}]},
      L, RETRY, post=300, max_hit=2000)

# A cast bar ("Searching..." on the supply chest): wait for it.
idle("MQ.Cast", {"type": "And", "all_of": ["Hud", "Cast"]}, L, RETRY, post=800, max_hit=2000)

# An F prompt at the tracked objective (a chest, an object; an NPC opens its
# dialogue on Alt+1's arrival). Never on the way: a prompt far from the
# objective is a bystander, a merchant or a portal.
gated("MQ.Interact", {"type": "And", "all_of": ["Hud", "Track.Near", "Prompt"]},
      {"readings": [text("prompt", "Prompt"), text("dist", "Track.Near")],
       "when": {"all": [{"roi": "prompt", "not_empty": True}, {"roi": "dist", "not_empty": True}]}, "key": KEY_F},
      L, RETRY, post=1500, max_hit=300)

# A fight (docs/combat.md): one AliceCombat action faces the selected enemy
# with small mouse moves, walks in while Tgt.Far reads, uses the ready
# skills in order with LMB and RMB between them, drinks below 40 % health,
# selects (Tab) only while hit, and ends 3 s after nothing is selected or
# hitting. It starts on a wanted enemy within the chase; the dispatch
# steps below stay for what it hands back (a target it dropped, a
# dialogue). The slots' ready brightness and the keys of the two skills
# after E are first guesses, to be read with aliceloop combat on the live
# game; the yaw gain is the one measured in Clione (aliceloop calibrate).
COMBAT_SPEC = {
    "client_size": [2560, 1440],
    "name": R_TARGET, "name_color": {"lo": [200, 150, 0], "hi": [255, 230, 110]}, "name_min": 500,
    # The whole field above the HUD, the minimap and the tracker: the Lake
    # Guardian's bar stands at y 258-275, above R_FIELD_PARTS (2026-11-07,
    # when the camera faced the character's own bar instead); that bar, at
    # the centre (y 561-568 there, about 700-725 in the world), is ignored.
    "marker": [[150, 120, 2040, 440], [150, 560, 2260, 640]],
    "marker_color": {"lo": [210, 35, 60], "hi": [255, 72, 165]}, "marker_min": 30,
    "ignore": [[1180, 520, 200, 230]],
    # 984-1226 red at 774/919 HP (2026-11-03): full is 288 px from 939
    "hp": [939, 1284, 288, 3], "hp_color": {"lo": [170, 0, 20], "hi": [255, 90, 160]},
    "skills": [
        # no ready_min: each slot's ready level is learned from its own
        # presses (an icon that darkens after one is cooling down)
        {"name": "potion", "key": "X", "slot": [932, 1312, 36, 36], "hp_below": 0.4, "no_target": True, "interval_ms": 3000},
        {"name": "skill_e", "key": "E", "slot": [1488, 1378, 42, 40]},
        {"name": "skill_2", "key": "R", "slot": [1550, 1378, 42, 40]},
        {"name": "skill_3", "key": "T", "slot": [1613, 1378, 42, 40]},
        {"name": "left", "key": "LMB", "interval_ms": 500},
        {"name": "right", "key": "RMB", "interval_ms": 500},
    ],
}
combo("Fight.Reach", "Or", ["Tgt.NearText", "Tgt.Chase", "Tgt.NotFar"])
fight("MQ.Fight", {"type": "And", "all_of": ["Hud", "Tgt.Enemy", "Tgt.Name", "Tgt.Fight", "Fight.Reach"]},
      {"spec": COMBAT_SPEC, "hfov_deg": 74.8, "yaw_px_per_degree": 7.2, "far": "Tgt.Far", "unwanted": "Tgt.Drop", "strafe_ms": 2500, "evade": "SHIFT",
       "exit": ["Dlg.Icon", "Dead"], "end_after_ms": 3000, "timeout_ms": 180000},
      L, RETRY, max_hit=500)

# A tutorial window over the world: Esc closes it.
gated("MQ.Popup", {"type": "And", "all_of": ["Popup.Close"]},
      {"readings": [text("close", "Popup.Close")], "when": {"roi": "close", "not_empty": True}, "key": ESC},
      L, RETRY, post=800, max_hit=20)
# Clione's boss: the same fight, the boss read by its name (Tgt.Boss) since
# it is not an enemy's colour, walked at on the camera's heading while far
# (both distance crops agree) since it has no overhead bar to face.
fight("MQ.DgBoss", {"type": "And", "all_of": ["Dg.Mode", "Stage.Boss", "Tgt.Boss"]},
      {"spec": COMBAT_SPEC, "hfov_deg": 74.8, "yaw_px_per_degree": 7.2, "target": "Tgt.Boss", "far": "Tgt.FarSure",
       "walk_blind": True, "strafe_ms": 2500, "evade": "SHIFT", "exit": ["Dlg.Icon", "Dead"], "end_after_ms": 5000, "timeout_ms": 600000},
      L, RETRY, max_hit=50)

# Combat. In range, LMB and RMB alternate (the owner's teaching; 0/3 -> 3/3
# on 2026-11-03 at 4 m) until the target is gone, out of range, or a
# dialogue opens: on a quest enemy, or on any enemy while the character is
# hurt.
gated("MQ.Attack", {"type": "And", "all_of": ["Hud", "Tgt.Enemy", "Tgt.Name", "Tgt.Near", "Tgt.Fight"]},
      {"readings": [text("target", "Tgt.Name"), presence("dist", "Tgt.Near")],
       "when": {"all": [{"roi": "target", "not_empty": True}, {"roi": "dist", "not_empty": True}]},
       "macro": [{"key": LMB}, {"wait_ms": 250}, {"key": RMB}, {"wait_ms": 250}], "repeat": 12,
       "watch": [{"node": "Tgt.Gone"}, {"node": "Tgt.Far", "every_ms": 300}, {"node": "Dlg.Icon"}]},
      L, RETRY, post=200, max_hit=3000)
# Hurt with no enemy in range: Tab selects the nearest one, which is the
# one hitting the character.
gated("MQ.Defend", {"type": "And", "all_of": ["Hud", "Hp.Hurt", "Tgt.Lost"]},
      {"readings": [number("hp", "Hp.Cur"), number("max", "Hp.Max")],
       "when": {"all": [{"roi": "hp", "min": 1}, {"roi": "max", "min": 1}]}, "key": TAB},
      L, RETRY, post=600, max_hit=1500)
# Out of range: attacks swing at the air (7 m, 2026-11-03). Turn the camera
# to the selected quest enemy's health bar and walk forward.
gated("MQ.Approach", {"type": "And", "all_of": ["Hud", "Track.Combat", "Tgt.Enemy", "Tgt.Quest", "Tgt.Name", "Tgt.Chase"]},
      {"readings": [text("target", "Tgt.Name"), text("dist", "Tgt.Chase")],
       "when": {"all": [{"roi": "target", "not_empty": True}, {"roi": "dist", "not_empty": True}]},
       "macro": [{"aim": "Tgt.Marker", "aim_ms": 1200}, {"key": KEY_W, "hold_ms": 700}],
       "watch": [{"node": "Tgt.NearText", "every_ms": 200}, {"node": "Tgt.Gone"}, {"node": "Dlg.Icon"}]},
      L, RETRY, post=200, max_hit=1000)
# A selected enemy that is no quest enemy, or beyond the chase: Tab on.
gated("MQ.Cycle", {"type": "And", "all_of": ["Hud", "Track.Combat", "Tgt.Enemy", "Tgt.Name", "Tgt.Drop"]},
      {"readings": [text("objective", "Track.Combat"), text("target", "Tgt.Name")],
       "when": {"all": [{"roi": "objective", "not_empty": True}, {"roi": "target", "not_empty": True}]}, "key": TAB},
      L, RETRY, post=500, max_hit=TARGET_MAX)
gated("MQ.Target", {"type": "And", "all_of": ["Hud", "Track.Main", "Track.Combat", "Track.Near", "Tgt.None"]},
      {"readings": [text("objective", "Track.Combat"), text("dist", "Track.Near")],
       "when": {"all": [{"roi": "objective", "not_empty": True}, {"roi": "dist", "not_empty": True}]}, "key": TAB},
      L, RETRY, post=500, max_hit=TARGET_MAX)

# Dungeons. Alt+1 answers "Cannot auto-move to quest targets while in a
# dungeon." (Clione Lake Cave, 2026-11-03), and every dungeon's map is its
# own, so the run's decision model steers one short move at a time from the
# screen: the objective's orange light pillar and the minimap. A fight there
# starts as in the world, with Tab at a combat objective.
gated("MQ.DgTarget", {"type": "And", "all_of": ["Dg.Mode", "Track.Combat", "Tgt.None"]},
      {"readings": [text("objective", "Track.Combat"), presence("dungeon", "Dg.Mode")],
       "when": {"all": [{"roi": "objective", "not_empty": True}, {"roi": "dungeon", "not_empty": True}]}, "key": TAB},
      L, RETRY, post=500, max_hit=TARGET_MAX)
# Clione Lake Cave from the walkthrough's 3D map (docs/follow.md, docs/routemap.md):
# one follow leg from the entry to the lake, the view the video's author had
# at each point; it resumes from wherever the character stands, walking back
# to the route first. Needs the map clione-v2 on the machine and model_python.
FOLLOW_HUD = [[0, 0, 0.1979, 0.0463], [0, 0.0648, 0.0312, 0.0574], [0.8125, 0, 0.1875, 0.3981], [0, 0.6852, 0.2188, 0.3148],
              [0.2708, 0.838, 0.4219, 0.162], [0.7708, 0.7963, 0.125, 0.0593], [0.8594, 0.8519, 0.1406, 0.1481],
              [0.5807, 0.5046, 0.099, 0.0556], [0.8958, 0.7593, 0.1042, 0.2407], [0.3646, 0.7222, 0.2396, 0.1019]]
add({"name": "Fl.Popup", "recognition": {"type": "And", "all_of": ["Popup.Close"]},
     "action": {"type": "ClickKey", "keys": [ESC]}, "post_delay_ms": 800})
add({"name": "MQ.DgFollow", "recognition": {"type": "And", "all_of": ["Dg.Mode", "Dg.Named", "Stage.NotBoss"]},
     "action": {"type": "AliceNavigate", "navigate": {
         "localizer": {"kind": "map3d", "map3d": {"map": "clione-v2", "hud": FOLLOW_HUD, "hfov_deg": 74.8}},
         "target": {"kind": "map_route", "from": 1883, "max_offset": 10},
         "steering": "follow", "follow": {"swim": [[1924, 1948]]},
         "controls": {"forward": "W", "sprint": "SHIFT", "sprint_s": 4, "sprint_rest_s": 6,
                      "yaw_px_per_degree": 7.2, "pitch_px_per_degree": 13.6},
         "reflexes": ["Fl.Popup"],
         "arrival_radius": 1, "max_steps": 3000, "timeout_ms": 300000, "progress_timeout_ms": 20000}},
     "next": L, "on_error": RETRY, "rate_limit_ms": 300, "post_delay_ms": 300, "max_hit": 10})
# The Subspace's flights: steer at the red diamond, the view's pitch too,
# until the room fades (the HUD goes). On the ground V takes off first;
# already flying, V would end the flight. A leg has no route, so one that
# ends early (the Flight Circle's demo hides the HUD as well) only starts
# again from where the character is. The diamond hides behind the
# character flying straight at it: the course holds 4 s without it.
SUB_FLY = {"kind": "hud_marker", "marker": {"node": "Sub.Marker", "arrive": ["Hud.Gone"], "hfov_deg": 74.8,
                                             "coast_ms": 4000, "lost_ms": 20000}}
for name, mode, take_off in (("MQ.FlyUp", "Mode.Ground", "V"), ("MQ.Fly", "Mode.Flight", "")):
    target = json.loads(json.dumps(SUB_FLY))
    if take_off:
        target["marker"]["take_off"] = take_off
    add({"name": name, "recognition": {"type": "And", "all_of": ["Hud", "Sub.Named", mode]},
         "action": {"type": "AliceNavigate", "navigate": {
             "target": target, "steering": "camera3d",
             "controls": {"forward": "W", "yaw_px_per_degree": 7.2, "pitch_px_per_degree": 13.6},
             "timeout_ms": 90000}},
         "next": L, "on_error": RETRY, "rate_limit_ms": 300, "post_delay_ms": 300, "max_hit": 20})
DG_READY = {"readings": [text("hud", "Hud"), presence("dungeon", "Dg.Mode")],
            "when": {"all": [{"roi": "hud", "not_empty": True}, {"roi": "dungeon", "not_empty": True}]}}
# Each move with the movement mode it is offered in (None: either).
DG_MOVES = [
    ("Dg.Forward", None, {"key": KEY_W, "hold_ms": 1500}, "walk or swim forward for 1.5 s"),
    ("Dg.Left", None, {"move": {"dx": -DG_TURN, "dy": 0}}, "turn left, then go forward"),
    ("Dg.Right", None, {"move": {"dx": DG_TURN, "dy": 0}}, "turn right, then go forward"),
    ("Dg.Jump", "Mode.Ground", {"macro": [{"chord": [KEY_W, SPACE], "hold_ms": 400}, {"key": KEY_W, "hold_ms": 1200}]},
     "jump forward and keep going: off a ledge or a cliff edge, over a gap or an obstacle"),
    ("Dg.Down", "Mode.Swim", {"move": {"dx": 0, "dy": DG_PITCH}}, "tilt the camera down and swim forward: dive deeper"),
    ("Dg.Up", "Mode.Swim", {"move": {"dx": 0, "dy": -DG_PITCH}}, "tilt the camera up and swim forward: rise toward the surface"),
]
# A turn or a tilt goes on into 1.2 s forward at once: offered alone, the
# model chose "tilt down" eight times in a row while the character hung in
# the water and its breath ran out (Clione Lake Cave, 2026-11-03).
for name, mode, inp, _ in DG_MOVES:
    then = L if name in ("Dg.Forward", "Dg.Jump") else refs("Dg.Then")
    gated(name, {"type": "And", "all_of": ["Dg.Mode"] + ([mode] if mode else [])}, dict(DG_READY, **inp), then, RETRY, post=200, max_hit=DG_MAX)
gated("Dg.Then", {"type": "And", "all_of": ["Dg.Mode"]}, dict(DG_READY, key=KEY_W, hold_ms=1200), L, RETRY, post=300, max_hit=DG_MAX)
add({"name": "MQ.DgNav", "recognition": {"type": "AliceDecide", "decide": {
    "rules": DG_RULES, "candidates": [{"node": n, "description": d} for n, _, _, d in DG_MOVES]}},
    "action": {"type": "DoNothing"}, "next": refs(*[n for n, _, _, _ in DG_MOVES]), "on_error": RETRY,
    "rate_limit_ms": 300, "post_delay_ms": 0, "max_hit": DG_MAX})

# Auto-move walks on its own.
idle("MQ.Moving", {"type": "And", "all_of": ["Hud", "AutoMove"]}, L, RETRY, post=1000, max_hit=5000)

# Alt+1, held together and released together (a chord, not ALT then 1).
gated("MQ.Go", {"type": "And", "all_of": ["Hud", "Track.Main"]},
      {"readings": [text("quest", "Track.Main"), text("hud", "Hud")],
       "when": {"all": [{"roi": "quest", "not_empty": True}, {"roi": "hud", "not_empty": True}]},
       "macro": [{"chord": [ALT, KEY_1], "hold_ms": 80}]},
      L, RETRY, post=1500, max_hit=GO_MAX)
# MQ.Go's budget spent: end on the world with the quest tracked.
done("MQ.End", {"type": "And", "all_of": ["Hud", "Track.Main"]})

# Loading screens and cut-ins without the HUD: wait without input.
idle("MQ.Wait", {"type": "And", "all_of": ["Is.Unknown"]}, L, RETRY, post=1000, max_hit=900)
# A cleared blocker goes back round the loop: ending there passed the
# entry with nothing done (2026-11-03, run 6).
blocked("MQ.Stuck", "unknown_screen", "main quest: no calibrated state matched (see the last frame)", L)

add({"name": "Rcv.Esc", "recognition": {"type": "DirectHit"}, "action": {"type": "ClickKey", "keys": [ESC]}, "post_delay_ms": 1500})
recoveries = [
    {"node": "Rcv.Esc", "description": "Press ESC once: closes a popup, a menu, a shop or a reward window over the world"},
]

game = {"id": "aion2", "title": "Aion 2 (Steam JP client, English UI, 2560x1440 client area)",
        "window_title": "AION2", "process_name": "AION2.exe", "language": "en", "platform": "windows",
        "start_screen": "world", "other_start_screens": ["dialogue"], "elevated": True}
entries = [
    {"name": "MainQuest", "description": f"Advance the main quest: up to {GO_MAX} auto-moves with their dialogues, interactions and fights", "timeout": "60m"},
]
avoid = ["Purchase", "Recharge", "Shop", "Auction", "Delete Character", "Buy", "Sell", "Spiritstone"]

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
SOURCES = {"dialogue_f.png": "crop [1238 1367 60 34] of the live 2560x1440 Nania dialogue frame (cook 20261103T062424Z-a99fea49 img-0015)",
           "target_quest.png": "crop [1116 46 24 22] of a live 2560x1440 frame with a Daminu Forest Kerubar selected (2026-11-03 16:12)",
           "marker_red_18.png": "the red goal diamond at ep2 (YouTube AmupLryK21M) 35:35.9 [944 716 16 20] of 1080p, scaled to 2560x1440 at 18 px, outside it green",
           "marker_red_23.png": "the same diamond at 23 px",
           "marker_red_29.png": "the same diamond at 29 px"}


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
          "avoid": avoid, "attachments": attachments(), "entries": entries, "recoveries": recoveries}
with open(sys.argv[1], "w", encoding="utf-8", newline="\n") as f:
    json.dump(recipe, f, ensure_ascii=False, indent=2)
