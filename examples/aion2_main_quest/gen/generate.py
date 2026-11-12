"""Writes examples/aion2_main_quest/recipe.json; then run
`aliceloop recipe generate examples/aion2_main_quest` for the pipeline.

    python examples/aion2_main_quest/gen/generate.py examples/aion2_main_quest/recipe.json

The main quest as one dispatch loop (docs/aion2_main_quest.md). Every pass
judges a fresh frame and takes the first state that holds:

    dialogue   tap F fast until the world HUD is back
    cast bar   wait ("Searching...")
    F prompt   press F, only near the tracked objective
    fight      a quest enemy selected within the chase: one AliceCombat
    defence    hurt: an AliceCombat that answers only a hit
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

from aion2 import (ALT, ESC, KEY_1, KEY_F, KEY_W, SPACE, R_AUTOMOVE, R_CAST, R_DEATH, R_REVIVE, R_DLG_ICON, R_HP, R_HUD, R_PROMPT,
                   R_MODE, R_PLACE, R_POPUP, R_TARGET, R_TARGET_DIST, R_TARGET_DIST2, R_TRACK, R_TRACK_DIST, R_TRACK_DIST_LOW, R_TRACK_ICON, TAB, absent, add, blocked, combo, color, done, entry,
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
# 0.69: over a bright scene the icon scores lower than over a dark one. On
# the walkthrough clip (rehearsal of 2026-11-11, 127 frames, 1080p scaled
# to the client) a dialogue over the dark forest scored 0.94-0.97, one over
# the bright Subspace of Ascension 0.74-0.83, and no frame without the icon
# above 0.63; at the default 0.85 the fifteen Subspace frames were missed
# and the loop waited through the dialogue.
template("Dlg.Icon", "dialogue_f.png", R_DLG_ICON, threshold=0.69)
screen("world", "Hud")
screen("dialogue", "Dlg.Icon")
add({"name": "Is.Unknown", "recognition": {"type": "AliceScreen", "screen": {"expect": ["unknown"]}}, "action": {"type": "DoNothing"}})

# The tracker. OCR reads "[Lv. 2]" and "[Lv.2]"; the distance is its own
# box at the end of the title line, "0m" also read "Om".
ocr("Track.Main", r"\[L[vy]\.? ?\d+\]", R_TRACK)
ocr("Track.NearHi", r"(^|[^0-9])[0-5Oo]m$", R_TRACK_DIST)
ocr("Track.NearLo", r"(^|[^0-9])[0-5Oo]m$", R_TRACK_DIST_LOW)
combo("Track.Near", "Or", ["Track.NearHi", "Track.NearLo"])
# Only the current objective counts: the tracker keeps the steps done so far
# under it, struck through in grey (median 108-121) where the current one is
# white (185 and up), and "Defeat the Ishtar Unit Drakan" struck through had
# the loop press Tab on "Pass through the destroyed corridor" (rehearsal of
# 2026-11-11, ep1). The OCR reads the white text alone.
color("Track.White", R_TRACK, [165, 165, 165], [255, 255, 255], 1)
ocr("Track.Combat", r"(?i)(defeat|kill|slay|hunt|eliminate|subdue|destroy|repel|exterminate|purge)", R_TRACK, color_filter="Track.White")
# The gold diamond left of the quest title, in the world (y 395) and in a
# dungeon (y 431), where the title has no "[Lv. N]" and no distance.
color("Track.Icon", R_TRACK_ICON, [190, 165, 70], [235, 215, 120], 12)
absent("Track.NoLevel", "Track.Main")
# The tracker's icon colour missed on every frame from the lake to the boss
# (walkthrough ep1); the dungeon's name over the minimap stands in for it.
DUNGEON = r"Clione ?Lake ?Cave"
ocr("Dg.Clione", DUNGEON, R_PLACE)
# The story dungeons of the walkthroughs, by the name over the minimap
# (ep1 for Clione; Zhain Gaming's part 1 for the rest, 2026-11-11): Chilly
# Hideout (4838-4916, one boss room), Coastal Cave (5508-5930), the
# Mysterious Mushroom Cave (7500-7560, a treasure room) and the Ugaros
# Thieves Campsite (7715-), whose trackers have no "[Lv. N]" either.
DUNGEONS = [DUNGEON, r"Chilly ?Hideout", r"Coastal ?Cave", r"Mysterious ?Mushroom ?Cave", r"Ugaros ?Thieves ?Camp"]
ocr("Dg.Named", "|".join(DUNGEONS), R_PLACE)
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
# The threshold sits just under the true diamond's lowest score: a stray
# box between 0.57 and 0.6 (nothing measured there) is one the seeker's
# tracking leaves alone, since it takes a new box only after it showed in
# one place on three frames, and never while the course on the diamond
# holds. Untried on the live game.
MARKER_MIN = 0.57
add({"name": "Sub.Marker", "recognition": {"type": "TemplateMatch", "roi": [200, 160, 1860, 1060],
     "image": {"templates": ["marker_red_18.png", "marker_red_23.png", "marker_red_29.png"], "threshold": [MARKER_MIN] * 3,
               "method": 5, "green_mask": True, "order_by": "Score"}},
     "action": {"type": "DoNothing"}})
absent("Hud.Gone", "Hud")
# On arrival the Subspace's objective is "Talk to Asahr in Ascension
# Subspace" (with its Alt+1 hint), a walk to the NPC; the flights' read
# "Enter the first mirror". A flight at a "Talk to" objective was the wrong
# step (rehearsal of 2026-11-11, 202 s): MQ.Go walks there instead.
ocr("Track.Talk", r"(?i)talk ?to", R_TRACK)
absent("Track.NotTalk", "Track.Talk")

# Interaction: "F Talk" and "F Interact" read as one word or two.
ocr("Prompt", r"^F ?[A-Z][a-z]+$", R_PROMPT)
# A cast bar's label: "Searching...", and on entering a dungeon or checking
# a quest object a longer one around its verb ("Entering the Chilly
# Hideout...", "Checking the purity of the Odylium...", "Examining...":
# walkthrough part 1, rehearsal of 2026-11-12, where Alt+1 or the route walk
# broke them off). The longer labels outrun R_CAST on both sides ("ntering
# the Mysterious Mushroom Ca"): the crop is wider, and any word ending in
# -ing counts.
ocr("Cast", r"[a-z]ing\b", [900, 1080, 760, 70])
ocr("AutoMove", r"(?i)auto ?move", R_AUTOMOVE)

# Death: "Default Resurrection" (at the nearest Kibelisk) is free and takes
# effect at once although its timer still ran (8 min 29 s left on
# 2026-11-03: a loading screen, then full HP 300 m from the objective).
# "Manual Resurrection" spends a Resurrection Spiritstone and is avoided.
# Live OCR read "Youhavedied." without spaces (the batch cache), stored
# frames read them: every space is optional.
ocr("Dead", r"You ?have ?died", R_DEATH)
ocr("Revive", r"^Default ?Resurrection$", R_REVIVE)

# Health falling: the character is under attack (the owner's teaching: an
# enemy hitting the character comes first). Health below its maximum is
# not enough: it stays below for about ten seconds of regeneration after
# every fight. Hp.Falling is below the highest the loop read in the last
# 5 s (AliceCompare's previous mode); regenerating health only rises, so it
# holds only while something hits. A pass reads it every 1.4-3.7 s.
HP = r"^(\d+)/(\d+)$"
ocr("Hp.Cur", r"^\d+$", R_HP, replace=[[HP, "$1"]])
add({"name": "Hp.Falling", "recognition": {"type": "AliceCompare", "compare": {
    "left": number("hp", "Hp.Cur"), "op": "lt", "previous": {"within_ms": 5000}}}, "action": {"type": "DoNothing"}})

# Targeting. Tab selects the nearest enemy and the top bar shows its name
# and distance; the selected enemy's overhead health bar is a pink bar in
# the field, which a fight faces (COMBAT_SPEC's marker boxes).
ocr("Tgt.Name", r"[A-Za-z]{3,}", R_TARGET)
absent("Tgt.None", "Tgt.Name")
# An enemy's name is yellow, an object's (the supply chest) teal: 860 and
# 854 yellow pixels on two enemies, 277 on the chest's bar, live, in
# [200, 150, 0]-[255, 230, 110]. A walkthrough's compression darkens the
# yellow (median R 185): there the selected quest enemies of 23 fights had
# 100-560 pixels in that range, so MQ.Fight never held and Alt+1 walked
# away mid-fight (rehearsal of 2026-11-11, ep1, 27 frames scored 1-2). The
# range reaches down to R 165 and the count to 300: those enemies read 382
# to 2078. Without a target, a sunlit scene or a light pillar can reach it
# as well; Tgt.Enemy is only used with the name's OCR and the target's
# other checks.
color("Tgt.Yellow", R_TARGET, [165, 135, 0], [255, 235, 115], 300)
# The bar itself: the white flag with a red star at its right end (x
# 1494-1514, y 67-97 on video 2, about 13 px further right on video 1's).
# With the camera looking down, the character's own yellow-green nameplate
# ("ZhainGaming") sat in R_TARGET with no target selected and MQ.Fight cast
# skills at the air while gliding and in a peaceful camp (rehearsal of
# 2026-11-12, video 1 5008 and 6238 s, scored 2-3). The flag scored above
# 0.8 or more on all 78 probe frames with a target bar of both videos and
# under 0.6 on those two.
template("Tgt.Bar", "target_flag.png", [1460, 45, 90, 75], threshold=0.7)
combo("Tgt.Enemy", "And", ["Tgt.Yellow", "Tgt.Bar"])
# Over a bright sky or a sunlit wall the yellow name has too little
# contrast for OCR ("Sky Island Fenix" 2 m away, ep1 2590-2598 s; Alt+1
# walked off mid-fight, scored 2): read once more on the name's own yellow.
ocr("Tgt.NameY", r"[A-Za-z]{3,}", R_TARGET, color_filter="Tgt.Yellow")
combo("Tgt.Named", "Or", ["Tgt.Name", "Tgt.NameY"])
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
# while a Draconute beside the character killed it).
absent("Tgt.NotFar", "Tgt.Far")
# A quest enemy carries the yellow diamond, over its head and left of its
# level in the top bar (the owner's teaching): 0.79-1.00 on five quest
# targets (0.788 once, run 4), 0.50 on the supply chest, 0.40 with no
# target. 0.7 sits between; no non-quest enemy has been scored yet, so a
# non-quest enemy's diamond-less bar is assumed to score like the chest's.
template("Tgt.Quest", "target_quest.png", R_TARGET, threshold=0.7)
absent("Tgt.NotQuest", "Tgt.Quest")
# An enemy read at 0-4 m is in the fight whether or not its diamond reads:
# on the walkthrough the diamond scores 0.42-0.67 and a frame without one
# up to 0.79, so the template cannot tell them there, and enemies with no
# diamond at all (the prologue's Ishtar Unit Drakan, the objective's own
# targets; a Drakan Watch Warrior hitting the character) stand beside the
# character in a fight. MQ.Cycle pressed Tab on them and MQ.Fight let them
# be (rehearsal of 2026-11-12, 16 frames scored 1-2): such a target is
# fought, and only one 5 m or more away without the diamond is dropped.
# The next round (2026-11-12, recipe ac7c907) still pressed Tab on the
# objective's own enemies 5-16 m away (a quest Drakan at 10, 11 and 14 m,
# the Mutated Bargott boss at 11 m, a Balaur Watchstone at 16 m, a Watch
# Warrior hitting the character at 5 and 8 m: 13 frames scored 3-4), and
# MQ.Go walked off from a selected Warmage at 7-8 m and a Porter at 15-18 m.
# Tab was right only beyond 20 m (24 m, 32 m) or at an objective already
# done. A player fights what they have selected nearby: an enemy read at
# 0-20 m is in the fight, and only one at 21-25 m without the diamond, or
# beyond the chase, is dropped.
ocr("Tgt.Close", r"(^|[^0-9])([0-9Oo]|1[0-9]|20)m", R_TARGET_DIST)
ocr("Tgt.Mid", r"(^|[^0-9])(2[1-5])m", R_TARGET_DIST)
# A trap is selected like an enemy, but the objective says to avoid it
# (Balaur Self-Destruction Trap, ep1 3280 s; the bar cuts its name at
# "Self-Destruction..."): never fought.
ocr("Tgt.Trap", r"(?i)self.?destruct|trap", R_TARGET)
combo("Tgt.Stray", "And", ["Tgt.NotQuest", "Tgt.Mid"])
# Not at a travel objective, though, even at 0-4 m: video 1 fought a
# level-45 Karnon of the West beside the character under "Go to the Sky Island / Use the Updraft"
# (rehearsal of 2026-11-12, 5182 s, scored 1). A "Go to" line beside a
# combat one ("Go to Lacrima Cliff / Defeat the group of Drakan") still
# fights.
ocr("Track.Go", r"(?i)(go ?to|updraft|enter ?the)", R_TRACK)
absent("Track.NotGo", "Track.Go")
# The combat line is read here without Track.White's filter as well: under
# "Go to Lacrima Cliff" the walkthrough's "Defeat the group of Drakan
# (3/11)" did not pass it (ep1 3896 s). A struck-through combat line only
# lets a bystander be fought, as before.
ocr("Track.CombatAny", r"(?i)(defeat|kill|slay|hunt|eliminate|subdue|destroy|repel|exterminate|purge)", R_TRACK)
combo("Track.Fightable", "Or", ["Track.Combat", "Track.CombatAny", "Track.NotGo"])
# No distance read counts as in reach, as for Fight.Reach: OCR lost "4m"
# and "9m" beside two Watch Warriors being fought (ep1 3712, 3746 s).
combo("Tgt.InReach", "Or", ["Tgt.NearText", "Tgt.Close", "Tgt.NotFar"])
combo("Tgt.CloseFight", "And", ["Tgt.InReach", "Track.Fightable"])
# An enemy at 0-10 m is fought at a travel objective too: Alt+1 walked off
# from a Forest Dratona at 7 m and a Storage Draconute at 3 m that were
# hitting the character (rehearsal of 2026-11-12, ep1 1774 and 3288 s,
# scored 5 and 2). The Karnon left alone above is 20 m away, but video 1's
# small bar reads "0m" in every crop tried, so the distance alone cannot
# tell: those two were already hurt, the empty end of their bar a neutral
# grey (RGB 43-53), where the Karnon's was full (yellow-green). A player
# finishes a fight that is going on and leaves a fresh bystander alone; one
# that starts hitting the character is MQ.Defend's.
ocr("Tgt.Melee", r"(^|[^0-9])([0-9Oo]|10)m", R_TARGET_DIST)
color("Tgt.Hurt", [1440, 77, 40, 9], [35, 33, 28], [62, 60, 58], 200)
combo("Tgt.Brawl", "And", ["Tgt.Melee", "Tgt.Hurt"])
combo("Tgt.Engaged", "Or", ["Tgt.Quest", "Tgt.CloseFight", "Tgt.Brawl"])
# A quest object is selected like an enemy: its teal name has no level
# beside it, but on video 1's sandy ground the yellow of Tgt.Enemy still
# reached 300, so with the 20 m rule the loop fought the Odyle Collectors
# and Rohin's Supply Chest it was searching (rehearsal of 2026-11-12,
# 4944-7862 s, scored 1-2). Teal also covers the forests, so the object is
# read by its name.
ocr("Tgt.Object", r"(?i)(chest|coll?ect|odyl|suppl(y|ies)|corpse|crate|remnant|tablet|device)", R_TARGET)
combo("Tgt.Drop", "Or", ["Tgt.Stray", "Tgt.TooFar", "Tgt.Trap", "Tgt.Object"])
# A fight on a target it would not attack only stood 3 s and ended: the
# fight starts on a target it keeps.
absent("Tgt.Keep", "Tgt.Drop")

# MQ.DgBoss comes before MQ.Cast: the boss talks during its fight, and a
# word of its speech bubble ending in "ing" ("Aspiring Daeva, ...") read as
# a cast bar, so the loop stood still in the fight (rehearsal of 2026-11-11).
LOOP = ["MQ.Revive", "MQ.Dead", "MQ.Popup", "MQ.Complete", "MQ.Rewards", "MQ.Dialogue", "MQ.Menu", "MQ.DgBoss", "MQ.Cast", "MQ.Interact", "MQ.DgInteract", "MQ.FlyUp", "MQ.Fly", "MQ.Fight", "MQ.DgFight", "MQ.Defend", "MQ.Cycle", "MQ.Target",
        "MQ.DgTarget", "MQ.DgFollow", "MQ.DgCoastal", "MQ.DgCoastalDeep"] + [f"MQ.DgUgaros{k}" for k in range(6)] + ["MQ.DgNav", "MQ.Moving", "MQ.Go", "MQ.End", "MQ.Wait"]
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
# A companion's subtitle sits where the cast bar's label does, and its
# -ing words ("Calling all legionnaires!") read as a cast: the loop stood
# still with a Drakan Tracker selected at 2 m among four hitting the
# character (ep1 3896 s, scored 1). A cast shows its cyan bar under the
# label (42-2693 pixels on 52 cast frames of both walkthroughs, 0 on the
# subtitles), or, when a subtitle hides the bar, the label on its own line
# (y 1098-1132), the speaker's name's ("Nania  Examining...", "Inspecting
# ...", "Taking the Chest..."), above the subtitle's sentence (from y
# 1135). OCR splits a sentence into words, so its wording cannot tell. Holding off for any enemy at 0-4 m instead
# broke the quest's own cast ("Giving medicine" with the patient selected,
# ep1 2616 s).
# The bar counts as one connected run of 40 pixels or more: a subtitle's
# cyan speaker name ("Dawn Legionnaire", ep1 3308 s) reaches the crop in
# letters, the bar as a block, and every cast frame of the probes keeps it.
# With that, the bar alone is a cast: "Searching.." over bright sand was not
# read and Alt+1 broke the search off (ep1 1110 s, scored 1).
color("Cast.Bar", [1125, 1130, 315, 13], [0, 190, 190], [110, 255, 255], 40, connected=True)
ocr("Cast.Label", r"[a-z]ing\b", [900, 1098, 760, 34])
combo("Cast.Sure", "Or", ["Cast.Bar", "Cast.Label"])
combo("Cast.Seen", "Or", ["Cast", "Cast.Bar"])
idle("MQ.Cast", {"type": "And", "all_of": ["Hud", "Cast.Seen", "Cast.Sure"]}, L, RETRY, post=800, max_hit=2000)

# An F prompt at the tracked objective (a chest, an object; an NPC opens its
# dialogue on Alt+1's arrival). Never on the way: a prompt far from the
# objective is a bystander, a merchant or a portal.
gated("MQ.Interact", {"type": "And", "all_of": ["Hud", "Track.Near", "Prompt"]},
      {"readings": [text("prompt", "Prompt"), presence("dist", "Track.Near")],
       "when": {"all": [{"roi": "prompt", "not_empty": True}, {"roi": "dist", "not_empty": True}]}, "key": KEY_F},
      L, RETRY, post=1500, max_hit=300)
# In a story dungeon the tracker has no distance, and what shows an F prompt
# there is the quest's (a corpse to check, the Odylium, a tablet, Rohin's
# supply crates in the Ugaros Thieves Campsite): F at once.
gated("MQ.DgInteract", {"type": "And", "all_of": ["Dg.Mode", "Prompt"]},
      {"readings": [text("prompt", "Prompt"), presence("dungeon", "Dg.Mode")],
       "when": {"all": [{"roi": "prompt", "not_empty": True}, {"roi": "dungeon", "not_empty": True}]}, "key": KEY_F},
      L, RETRY, post=1500, max_hit=300)

# A fight (docs/combat.md): one AliceCombat action faces the selected enemy
# with small mouse moves, walks in while Tgt.Far reads, uses the ready
# skills in order with LMB and RMB between them, drinks below 40 % health,
# and ends 3 s after nothing it wants is selected and nothing hits. It
# starts on a quest enemy within the chase or any enemy within 20 m; a
# target it does not want (Tgt.Drop: no quest enemy at 21-25 m, beyond the
# chase, or a trap) is neither attacked nor walked at unless it hits the
# character, so a bystander is not pulled.
# The keys of the two skills after E are first guesses: a slot whose icon
# no press darkens is tried only every 5 s and named in the fight's
# evidence ("unconfirmed"), to be read with aliceloop combat on the live
# game; the yaw gain is the one measured in Clione (aliceloop calibrate).
COMBAT_SPEC = {
    "client_size": [2560, 1440],
    "name": R_TARGET, "name_color": {"lo": [165, 135, 0], "hi": [255, 235, 115]}, "name_min": 300,  # as Tgt.Enemy
    # The whole field above the HUD, the minimap and the tracker: the Lake
    # Guardian's bar stands at y 258-275 (2026-11-07, when the camera faced
    # the character's own bar instead). That bar, the same red at the
    # screen's centre (x 1220-1340, y 708-717 in the world, 561-568 at the
    # boss), is ignored; the selected enemy's bar was seen from y 634 at
    # 17 m to y 1154 beside the character (2026-11-03). The bar runs from
    # #F0405A (full) to #F72D94 at its low end, darker when near (#DC2F47
    # to #E9324C); the pink sky over the forward base (#C44B56 to #D26F76)
    # stays below its red.
    "marker": [[150, 120, 2040, 440], [150, 560, 2260, 640]],
    "marker_color": {"lo": [210, 35, 60], "hi": [255, 72, 165]}, "marker_min": 30,
    "ignore": [[1180, 520, 200, 230]],
    # 984-1226 red at 774/919 HP (2026-11-03): full is 288 px from 939
    "hp": [939, 1284, 288, 3], "hp_color": {"lo": [170, 0, 20], "hi": [255, 90, 160]},
    "skills": [
        # no ready_min: each slot's ready level is learned from the icon
        # (the brightest it looked; one that darkens after a press is
        # cooling down)
        {"name": "potion", "key": "X", "slot": [932, 1312, 36, 36], "hp_below": 0.4, "no_target": True, "interval_ms": 3000},
        {"name": "skill_e", "key": "E", "slot": [1488, 1378, 42, 40]},
        {"name": "skill_2", "key": "R", "slot": [1550, 1378, 42, 40]},
        {"name": "skill_3", "key": "T", "slot": [1613, 1378, 42, 40]},
        {"name": "left", "key": "LMB", "interval_ms": 500},
        {"name": "right", "key": "RMB", "interval_ms": 500},
    ],
}
FIGHT = {"spec": COMBAT_SPEC, "hfov_deg": 74.8, "yaw_px_per_degree": 7.2, "far": "Tgt.Far", "unwanted": "Tgt.Drop",
         "strafe_ms": 2500, "evade": "SHIFT", "exit": ["Dlg.Icon", "Dead"], "end_after_ms": 3000}
combo("Fight.Reach", "Or", ["Tgt.NearText", "Tgt.Chase", "Tgt.NotFar"])
# An "F Talk" prompt means the selected one is a person to talk to, though
# the tent behind Eaetos gave his bar Tgt.Enemy's yellow (ep1 856 s, scored
# 1): no fight starts then.
ocr("Prompt.Talk", r"^F ?Talk$", R_PROMPT)
absent("Prompt.NoTalk", "Prompt.Talk")
fight("MQ.Fight", {"type": "And", "all_of": ["Hud", "Tgt.Enemy", "Tgt.Named", "Tgt.Engaged", "Tgt.Keep", "Fight.Reach", "Prompt.NoTalk"]},
      dict(FIGHT, timeout_ms=180000), L, RETRY, max_hit=500)
# In a story dungeon every enemy stands in the way and most carry no quest
# diamond (the Chilly Hideout's Toblini and his Sura, the High Priestess's
# illusion, the Ugaros raiders): a selected target there is fought when its
# name is an enemy's colour or the current objective is a fight, and is
# walked at up to the chase limit only. Before, those fights went to the
# route walk or to nothing (walkthrough part 1, 2026-11-12, about 30 frames
# scored 1-2).
combo("Dg.Foe", "Or", ["Tgt.Enemy", "Track.Combat"])
fight("MQ.DgFight", {"type": "And", "all_of": ["Dg.Mode", "Tgt.Named", "Dg.Foe", "Fight.Reach"]},
      dict(FIGHT, unwanted="Tgt.TooFar", timeout_ms=180000), L, RETRY, max_hit=500)
# Falling health: something is hitting the character (Hp.Falling, not
# merely below the maximum, which also holds for the ten seconds of
# regeneration after every fight and would hold the loop there instead of
# moving on with Alt+1). The defence presses nothing until the health
# falls again (1.5 s at most), then selects whoever hits (Tab, the nearest
# enemy) and fights it; with no hit it ends at once. Before, Tab went on
# through the whole regeneration and a bystander it selected was then
# fought (the run 3 death class).
# Hp.Falling is read on every pass that gets here, full health included, so a
# first hit is seen on the next pass.
fight("MQ.Defend", {"type": "And", "all_of": ["Hud", "Hp.Falling"]},
      dict(FIGHT, wait_for_hit_ms=1500, timeout_ms=120000), L, RETRY, max_hit=300)

# A tutorial window over the world: Esc closes it.
gated("MQ.Popup", {"type": "And", "all_of": ["Popup.Close"]},
      {"readings": [text("close", "Popup.Close")], "when": {"roi": "close", "not_empty": True}, "key": ESC},
      L, RETRY, post=800, max_hit=20)
# A game menu over the world: the skill window, the Cube (inventory), the
# main menu. Each has the large X at the top right (x 2495-2523, y 40-68)
# and Esc closes it. The loop never opens one, but the game may (a skill's
# new level, a reward), and MQ.Wait would then wait on it for good; the
# walkthrough's player opened all three (rehearsal of 2026-11-11, 16 frames
# at 0.998-1.000; with the mouse cursor over the X 0.70 and 0.77; every
# frame without the X at most 0.47, so 0.65 sits between). A cinematic
# dialogue shows the same X, and Esc there would leave the conversation, so
# the X counts only with the world HUD (the Cube, the main menu) or a
# window title at the top left ("Skill"), both absent from a dialogue.
template("Menu.Close", "menu_close.png", [2440, 0, 120, 110], threshold=0.65)
# The world map's title names the region after a colon ("Map: Poeta"),
# which OCR may read as a semicolon or without the space.
ocr("Menu.Title", r"^[A-Z][a-z]+([:;]? ?[A-Z][a-z]+)*$", [70, 20, 330, 75])
combo("Menu.Window", "Or", ["Hud", "Menu.Title"])
combo("Menu.Framed", "And", ["Menu.Close", "Menu.Window"])
# The settings window closes with another icon at the top right; its title
# alone tells it (the walkthrough opened it twice, 2026-11-11).
ocr("Menu.Settings", r"^Settings$", [70, 20, 330, 75])
combo("Menu.Open", "Or", ["Menu.Framed", "Menu.Settings"])
gated("MQ.Menu", {"type": "And", "all_of": ["Menu.Open"]},
      {"readings": [presence("menu", "Menu.Open")], "when": {"roi": "menu", "not_empty": True}, "key": ESC},
      L, RETRY, post=800, max_hit=20)
# A quest's completion window after its last dialogue line: the quest's
# story and rewards at the right and a gold "F Complete" button (x 2085-2360,
# y 1179-1232). F hands the quest in; waiting leaves it open for good
# (rehearsal of 2026-11-11, 238 s, "The Power in the Lake").
# The button's text ends at x 2460 on the walkthrough part 1 (1080p scaled):
# the crop reaches to 2520.
ocr("Quest.Complete", r"Complete$", [2040, 1150, 480, 110])
gated("MQ.Complete", {"type": "And", "all_of": ["Quest.Complete"]},
      {"readings": [text("button", "Quest.Complete")], "when": {"roi": "button", "not_empty": True}, "key": KEY_F},
      L, RETRY, post=1500, max_hit=20)
# A dungeon's completion window: "Completion Rewards" in the middle and a
# gold "F Confirm" under the rewards (the Chilly Hideout and the Mushroom
# Cave, walkthrough part 1, 1080p scaled: the title at y 672, the button
# 1067-1490 x 1006-1060). F takes the rewards; waiting left it open. Both
# must read: a Confirm button alone may confirm anything.
ocr("Rewards.Title", r"Completion ?Rewards", [900, 620, 760, 100])
ocr("Rewards.Confirm", r"Confirm$", [1000, 980, 560, 110])
gated("MQ.Rewards", {"type": "And", "all_of": ["Rewards.Title", "Rewards.Confirm"]},
      {"readings": [text("button", "Rewards.Confirm")], "when": {"roi": "button", "not_empty": True}, "key": KEY_F},
      L, RETRY, post=1500, max_hit=20)
# Clione's boss: the same fight, the boss read by its name (Tgt.Boss) since
# it is not an enemy's colour, walked at on the camera's heading while far
# (both distance crops agree) since it has no overhead bar to face.
fight("MQ.DgBoss", {"type": "And", "all_of": ["Dg.Mode", "Stage.Boss", "Tgt.Boss"]},
      {"spec": COMBAT_SPEC, "hfov_deg": 74.8, "yaw_px_per_degree": 7.2, "target": "Tgt.Boss", "far": "Tgt.FarSure",
       "walk_blind": True, "strafe_ms": 2500, "evade": "SHIFT", "exit": ["Dlg.Icon", "Dead"], "end_after_ms": 5000, "timeout_ms": 600000},
      L, RETRY, max_hit=50)

# A selected enemy that is no quest enemy, or beyond the chase: Tab on.
gated("MQ.Cycle", {"type": "And", "all_of": ["Hud", "Track.Combat", "Tgt.Enemy", "Tgt.Name", "Tgt.Drop"]},
      {"readings": [text("objective", "Track.Combat"), text("target", "Tgt.Name")],
       "when": {"all": [{"roi": "objective", "not_empty": True}, {"roi": "target", "not_empty": True}]}, "key": TAB},
      L, RETRY, post=500, max_hit=TARGET_MAX)
gated("MQ.Target", {"type": "And", "all_of": ["Hud", "Track.Main", "Track.Combat", "Track.Near", "Tgt.None"]},
      {"readings": [text("objective", "Track.Combat"), presence("dist", "Track.Near")],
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
add({"name": "MQ.DgFollow", "recognition": {"type": "And", "all_of": ["Dg.Mode", "Dg.Clione", "Stage.NotBoss"]},
     "action": {"type": "AliceNavigate", "navigate": {
         "localizer": {"kind": "map3d", "map3d": {"map": "clione-v2", "hud": FOLLOW_HUD, "hfov_deg": 74.8}},
         "target": {"kind": "map_route", "from": 1883, "max_offset": 10},
         "steering": "follow", "follow": {"swim": [[1924, 1948]]},
         "controls": {"forward": "W", "sprint": "SHIFT", "sprint_s": 4, "sprint_rest_s": 6,
                      "yaw_px_per_degree": 7.2, "pitch_px_per_degree": 13.6},
         "reflexes": ["Fl.Popup"],
         "arrival_radius": 1, "max_steps": 3000, "timeout_ms": 300000, "progress_timeout_ms": 20000}},
     "next": L, "on_error": RETRY, "rate_limit_ms": 300, "post_delay_ms": 300, "max_hit": 10})

# The dungeons after the Subspace, from Zhain Gaming's walkthrough (YouTube
# M4zOiTQry_A), each mapped by tools/routemap/examples/<map>.toml on
# 2026-11-11; the legs' blind stretches and builds are the pipeline's
# follow.json. None of the three maps passed the pipeline's new check (the
# Clione map, walked live, fails its window-link rule as well): Ugaros 95% of
# frames localize, Coastal Cave 81% (a dark cave), its deep stretch 77%. That
# walkthrough's HUD sits elsewhere than the live game's (the chat at the
# bottom left, a watermark, the ping), so the live frame leaves out both.
FOLLOW_HUD_ZG = [[0, 0, 0.1406, 0.0278], [0, 0.0278, 0.026, 0.088], [0.8229, 0, 0.1771, 0.0556], [0.8333, 0.0556, 0.1667, 0.3426],
                 [0, 0.7315, 0.2031, 0.2315], [0.3385, 0.7963, 0.3542, 0.2037], [0.7813, 0.8056, 0.099, 0.037],
                 [0.9479, 0.963, 0.0521, 0.037], [0.3854, 0, 0.3333, 0.1481]]
add({"name": "Fl.Prompt", "recognition": {"type": "And", "all_of": ["Prompt"]},
     "action": {"type": "ClickKey", "keys": [KEY_F]}, "post_delay_ms": 1500})


def dungeon_leg(name, when, map_name, build, start, end, blind, reflexes):
    """One follow leg on a dungeon's map: from wherever the character stands
    on [start, end] (end 0: the route's end), the popups and F prompts on
    the way taken as reflexes."""
    target = {"kind": "map_route", "from": start, "max_offset": 10}
    if end:
        target["to"] = end
    add({"name": name, "recognition": {"type": "And", "all_of": ["Dg.Mode"] + when},
         "action": {"type": "AliceNavigate", "navigate": {
             "localizer": {"kind": "map3d", "map3d": {"map": map_name, "map_build": build, "hud": FOLLOW_HUD + FOLLOW_HUD_ZG, "hfov_deg": 74.8}},
             "target": target, "steering": "follow", "follow": {"swim": [], "blind": blind},
             "controls": {"forward": "W", "sprint": "SHIFT", "sprint_s": 4, "sprint_rest_s": 6,
                          "yaw_px_per_degree": 7.2, "pitch_px_per_degree": 13.6},
             "reflexes": reflexes,
             "arrival_radius": 1, "max_steps": 3000, "timeout_ms": 300000, "progress_timeout_ms": 20000}},
         "next": L, "on_error": RETRY, "rate_limit_ms": 300, "post_delay_ms": 300, "max_hit": 10})


# Coastal Cave: its objectives swing between "Enter the cave with Luteros"
# and a step (five times), so one leg spans each map and resumes where the
# character stands. The deep stretch is told by its objective, "Go deeper
# into the cave while avoiding falling rocks", still in the tracker struck
# through until the portal.
ocr("Dg.Coastal", r"Coastal ?Cave", R_PLACE)
ocr("Track.Rocks", r"(?i)falling ?rocks", R_TRACK)
absent("Track.NoRocks", "Track.Rocks")
dungeon_leg("MQ.DgCoastal", ["Dg.Coastal", "Track.NoRocks"], "coastal-cave-v1", "cf1f177c658f", 5508, 0,
            [[5518.4, 5520.0], [5533.4, 5534.2], [5537.8, 5539.0], [5592.6, 5595.4], [5596.4, 5597.2], [5607.8, 5609.0],
             [5616.4, 5618.4], [5651.0, 5652.6]], ["Fl.Popup", "Fl.Prompt"])
dungeon_leg("MQ.DgCoastalDeep", ["Dg.Coastal", "Track.Rocks"], "coastal-cave-deep-v1", "7e2361f164a9", 5755, 0,
            [[5754.8, 5757.0], [5759.2, 5760.0], [5760.2, 5762.4]], ["Fl.Popup"])
# Ugaros Thieves Campsite: "Find Rohin's supplies (k/5)" names the leg, the
# one from the k-th crate to the next; each ends at a crate, where the loop
# opens it (MQ.DgInteract) and the count moves on to the next leg. After the
# fifth, "Approach the treasure chest" walks to the arena of Ugaros.
ocr("Dg.Ugaros", r"Ugaros ?Thieves", R_PLACE)
UGAROS = "ugaros-campsite-v1", "d6ddddcae6cd"
UGAROS_LEGS = [(7715, 7755, [[7721.4, 7722.2]]), (7755, 7774, []), (7774, 7795, [[7781.0, 7782.4]]),
               (7795, 7861, [[7836.6, 7837.4], [7838.6, 7840.8]]), (7861, 7887, [[7868.2, 7869.6]])]
for k, (start, end, blind) in enumerate(UGAROS_LEGS):
    ocr(f"Track.Supplies{k}", rf"supplies ?\({k}/5\)", R_TRACK)
    dungeon_leg(f"MQ.DgUgaros{k}", ["Dg.Ugaros", f"Track.Supplies{k}"], *UGAROS, start, end, blind, ["Fl.Popup"])
ocr("Track.Chest", r"(?i)approach ?the ?treasure", R_TRACK)
dungeon_leg("MQ.DgUgaros5", ["Dg.Ugaros", "Track.Chest"], *UGAROS, 7887, 0, [[7891.6, 7892.6]], ["Fl.Popup"])

# The Subspace's flights: steer at the red diamond, the view's pitch too,
# until the room fades (the HUD gone on two frames in a row). On the ground
# V takes off first; already flying, V would end the flight. A leg has no
# route, so one that ends early (the Flight Circle's demo hides the HUD as
# well) only starts again from where the character is. The diamond hides
# behind the character flying straight at it: the course holds 4 s without
# it. The camera hangs behind and above the character, which covers the
# screen's centre: the diamond is held at 38 % of the height (aim_y), a
# little above the character's head, where it stays in view and the
# character still flies at it (the video's flights keep it about there).
# A leg whose diamond neither grows nor moves for 20 s of flight is stuck
# against something and fails (progress_timeout_ms).
SUB_FLY = {"kind": "hud_marker", "marker": {"node": "Sub.Marker", "arrive": ["Hud.Gone"], "hfov_deg": 74.8,
                                             "aim_y": 0.38, "coast_ms": 4000, "lost_ms": 20000}}
for name, mode, take_off in (("MQ.FlyUp", "Mode.Ground", "V"), ("MQ.Fly", "Mode.Flight", "")):
    target = json.loads(json.dumps(SUB_FLY))
    if take_off:
        target["marker"]["take_off"] = take_off
    add({"name": name, "recognition": {"type": "And", "all_of": ["Hud", "Sub.Named", "Track.NotTalk", mode]},
         "action": {"type": "AliceNavigate", "navigate": {
             "target": target, "steering": "camera3d",
             "controls": {"forward": "W", "yaw_px_per_degree": 7.2, "pitch_px_per_degree": 13.6},
             "progress_timeout_ms": 20000, "timeout_ms": 90000}},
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


# The camera's calibration at the start of a run (pkg/selfcal): one whole
# circle on a calm view of the world, the HUD up, nothing selected, no menu
# open. The masks leave out what does not turn with the scene: the
# currencies, the minimap with the tracker, the chat, the skill bar, the key
# hints and the character (drawn on walkthrough frames, 2026-11-11). The
# gains are the ones measured on the map at Clione on 2026-11-07 (follow.md
# §5); a machine's profile replaces them.
absent("Menu.None", "Menu.Close")
combo("Calib.Calm", "And", ["Hud", "Tgt.None", "Menu.None"])
self_calibrate = {"when": "Calib.Calm",
                  "mask": [[0, 0, 520, 70], [2140, 0, 420, 620], [0, 1060, 640, 380], [700, 1200, 1100, 240],
                           [2290, 1100, 270, 340], [1140, 440, 280, 660]],
                  "yaw_px_per_degree": 7.2, "pitch_px_per_degree": 13.6, "hfov_deg": 74.8}

import facts  # noqa: E402  (its nodes use the readings defined above)

facts.nodes()
recipe = {"version": "aliceloop.recipe/1", "name": "aion2_main_quest", "game": game,
          "client_size": [2560, 1440], "entry": "MainQuest", "nodes": nodes, "screens": screens,
          "avoid": avoid, "attachments": attachments(), "entries": entries, "recoveries": recoveries,
          "self_calibrate": self_calibrate, "state": facts.STATE}
with open(sys.argv[1], "w", encoding="utf-8", newline="\n") as f:
    json.dump(recipe, f, ensure_ascii=False, indent=2)
