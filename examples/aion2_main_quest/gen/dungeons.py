"""The story dungeons and the Subspace of Ascension: follow legs on the
walkthroughs' 3D maps, the flights at the red diamond, Clione's boss, and
the run model's single moves where no map exists (docs/aion2_plan.md,
docs/follow.md, docs/routemap.md). Which leg runs is decided on the state:
the place over the minimap and the tracker's objective."""

import json

from aion2 import ESC, KEY_F, KEY_W, R_PROMPT, SPACE, absent, add, fight, gated, ocr, presence

# Dungeon moves one run may make, each one decision of the run's model, and
# the mouse units of one turn and one tilt (600 turned about a quarter of a
# circle on 2026-11-03, not measured exactly).
DG_MAX = 400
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

# The parts of the frame the 3D localizer leaves out, as fractions of the
# frame: the live game's HUD, then video 1's (its chat, watermark, ping).
FOLLOW_HUD = [[0, 0, 0.1979, 0.0463], [0, 0.0648, 0.0312, 0.0574], [0.8125, 0, 0.1875, 0.3981], [0, 0.6852, 0.2188, 0.3148],
              [0.2708, 0.838, 0.4219, 0.162], [0.7708, 0.7963, 0.125, 0.0593], [0.8594, 0.8519, 0.1406, 0.1481],
              [0.5807, 0.5046, 0.099, 0.0556], [0.8958, 0.7593, 0.1042, 0.2407], [0.3646, 0.7222, 0.2396, 0.1019]]
FOLLOW_HUD_ZG = [[0, 0, 0.1406, 0.0278], [0, 0.0278, 0.026, 0.088], [0.8229, 0, 0.1771, 0.0556], [0.8333, 0.0556, 0.1667, 0.3426],
                 [0, 0.7315, 0.2031, 0.2315], [0.3385, 0.7963, 0.3542, 0.2037], [0.7813, 0.8056, 0.099, 0.037],
                 [0.9479, 0.963, 0.0521, 0.037], [0.3854, 0, 0.3333, 0.1481]]
CONTROLS = {"forward": "W", "sprint": "SHIFT", "sprint_s": 4, "sprint_rest_s": 6, "yaw_px_per_degree": 7.2, "pitch_px_per_degree": 13.6}

# Ugaros Thieves Campsite: "Find Rohin's supplies (k/5)" names the leg from
# the k-th crate to the next; the fifth leads to "Approach the treasure
# chest" (video 1, 7715-7887 s).
UGAROS = "ugaros-campsite-v1", "d6ddddcae6cd"
UGAROS_LEGS = [(7715, 7755, [[7721.4, 7722.2]]), (7755, 7774, []), (7774, 7795, [[7781.0, 7782.4]]),
               (7795, 7861, [[7836.6, 7837.4], [7838.6, 7840.8]]), (7861, 7887, [[7868.2, 7869.6]])]

DG_MOVES = [
    ("Dg.Forward", None, {"key": KEY_W, "hold_ms": 1500}, "walk or swim forward for 1.5 s"),
    ("Dg.Left", None, {"move": {"dx": -DG_TURN, "dy": 0}}, "turn left, then go forward"),
    ("Dg.Right", None, {"move": {"dx": DG_TURN, "dy": 0}}, "turn right, then go forward"),
    ("Dg.Jump", "ground", {"macro": [{"chord": [KEY_W, SPACE], "hold_ms": 400}, {"key": KEY_W, "hold_ms": 1200}]},
     "jump forward and keep going: off a ledge or a cliff edge, over a gap or an obstacle"),
    ("Dg.Down", "swim", {"move": {"dx": 0, "dy": DG_PITCH}}, "tilt the camera down and swim forward: dive deeper"),
    ("Dg.Up", "swim", {"move": {"dx": 0, "dy": -DG_PITCH}}, "tilt the camera up and swim forward: rise toward the surface"),
]


def dungeon_candidates():
    """The dispatch candidates this module defines, in their order."""
    return (["MQ.FlyUp", "MQ.Fly", "MQ.DgFollow", "MQ.DgCoastal", "MQ.DgCoastalDeep"] +
            [f"MQ.DgUgaros{k}" for k in range(6)] + ["MQ.DgNav"])


def define(combat, L, retry, cond, f, all_, any_, not_):
    world = f("ui.screen", eq="world")
    place = lambda pattern: f("place.name", matches=pattern)  # noqa: E731
    objective = lambda pattern: f("task.objective", matches=pattern)  # noqa: E731
    dungeon = all_(world, f("place.kind", eq="dungeon"))

    # Reflexes on a follow leg: a tutorial window, and the quest's F prompts.
    ocr("Prompt", r"^F ?[A-Z][a-z]+$", R_PROMPT)
    add({"name": "Fl.Popup", "recognition": {"type": "And", "all_of": ["Popup.Close"]},
         "action": {"type": "ClickKey", "keys": [ESC]}, "post_delay_ms": 800})
    add({"name": "Fl.Prompt", "recognition": {"type": "And", "all_of": ["Prompt"]},
         "action": {"type": "ClickKey", "keys": [KEY_F]}, "post_delay_ms": 1500})

    # Clione's boss: its name is white, not an enemy's yellow, and it has no
    # overhead bar. The objective is read by its verb only: the tracker's
    # white text read "SubdueLakeGliardlan" on video 1.
    # overhead bar, so the fight walks at it on the camera's heading while far.
    add({"name": "Fs.Boss", "recognition": cond(f("target.class", eq="boss")), "action": {"type": "DoNothing"}})
    add({"name": "Fs.BossFar", "recognition": cond(f("target.distance", min=5)), "action": {"type": "DoNothing"}})
    fight("MQ.DgBoss", cond(all_(world, place(r"(?i)clione"), f("task.verb", eq="defeat"), f("target.class", eq="boss"))),
          dict(combat, target="Fs.Boss", far="Fs.BossFar", walk_blind=True, end_after_ms=5000, timeout_ms=600000), L, retry, max_hit=50)

    def leg(name, when, localizer, target, follow, reflexes):
        add({"name": name, "recognition": cond(all_(dungeon, *when)),
             "action": {"type": "AliceNavigate", "navigate": {
                 "localizer": {"kind": "map3d", "map3d": localizer}, "target": target, "steering": "follow", "follow": follow,
                 "controls": CONTROLS, "reflexes": reflexes,
                 "arrival_radius": 1, "max_steps": 3000, "timeout_ms": 300000, "progress_timeout_ms": 20000}},
             "next": L, "on_error": retry, "rate_limit_ms": 300, "post_delay_ms": 300, "max_hit": 10})

    # Clione Lake Cave, the entry to the lake (live, 2026-11-07).
    leg("MQ.DgFollow", [place(r"(?i)clione"), not_(objective(r"(?i)subdue"))],
        {"map": "clione-v2", "hud": FOLLOW_HUD, "hfov_deg": 74.8}, {"kind": "map_route", "from": 1883, "max_offset": 10},
        {"swim": [[1924, 1948]]}, ["Fl.Popup"])

    def zg_leg(name, when, map_name, build, start, end, blind, reflexes):
        target = {"kind": "map_route", "from": start, "max_offset": 10}
        if end:
            target["to"] = end
        leg(name, when, {"map": map_name, "map_build": build, "hud": FOLLOW_HUD + FOLLOW_HUD_ZG, "hfov_deg": 74.8},
            target, {"swim": [], "blind": blind}, reflexes)

    # Coastal Cave, one leg on each map; the deep stretch by its objective.
    zg_leg("MQ.DgCoastal", [place(r"(?i)coastal ?cave"), not_(objective(r"(?i)falling ?rocks"))], "coastal-cave-v1", "cf1f177c658f", 5508, 0,
           [[5518.4, 5520.0], [5533.4, 5534.2], [5537.8, 5539.0], [5592.6, 5595.4], [5596.4, 5597.2], [5607.8, 5609.0],
            [5616.4, 5618.4], [5651.0, 5652.6]], ["Fl.Popup", "Fl.Prompt"])
    zg_leg("MQ.DgCoastalDeep", [place(r"(?i)coastal ?cave"), objective(r"(?i)falling ?rocks")], "coastal-cave-deep-v1", "7e2361f164a9", 5755, 0,
           [[5754.8, 5757.0], [5759.2, 5760.0], [5760.2, 5762.4]], ["Fl.Popup"])
    for k, (start, end, blind) in enumerate(UGAROS_LEGS):
        zg_leg(f"MQ.DgUgaros{k}", [place(r"(?i)ugaros"), objective(rf"(?i)supplies ?\({k}/5\)")], *UGAROS, start, end, blind, ["Fl.Popup"])
    zg_leg("MQ.DgUgaros5", [place(r"(?i)ugaros"), objective(r"(?i)approach ?the ?treasure")], *UGAROS, 7887, 0, [[7891.6, 7892.6]], ["Fl.Popup"])

    # The Subspace's flights at the red diamond the game draws on each
    # mirror (template cut from video 2, 0.58-0.73 there, threshold 0.57,
    # untried live), until the room fades; V takes off on the ground.
    MARKER_MIN = 0.57
    add({"name": "Sub.Marker", "recognition": {"type": "TemplateMatch", "roi": [200, 160, 1860, 1060],
         "image": {"templates": ["marker_red_18.png", "marker_red_23.png", "marker_red_29.png"], "threshold": [MARKER_MIN] * 3,
                   "method": 5, "green_mask": True, "order_by": "Score"}}, "action": {"type": "DoNothing"}})
    absent("Hud.Gone", "Hud")
    fly = {"kind": "hud_marker", "marker": {"node": "Sub.Marker", "arrive": ["Hud.Gone"], "hfov_deg": 74.8,
                                             "aim_y": 0.38, "coast_ms": 4000, "lost_ms": 20000}}
    for name, mode, take_off in (("MQ.FlyUp", "ground", "V"), ("MQ.Fly", "flight", "")):
        target = json.loads(json.dumps(fly))
        if take_off:
            target["marker"]["take_off"] = take_off
        add({"name": name, "recognition": cond(all_(world, f("place.kind", eq="subspace"), not_(f("task.verb", eq="talk")), f("self.mode", eq=mode))),
             "action": {"type": "AliceNavigate", "navigate": {
                 "target": target, "steering": "camera3d",
                 "controls": {"forward": "W", "yaw_px_per_degree": 7.2, "pitch_px_per_degree": 13.6},
                 "progress_timeout_ms": 20000, "timeout_ms": 90000}},
             "next": L, "on_error": retry, "rate_limit_ms": 300, "post_delay_ms": 300, "max_hit": 20})

    # Elsewhere in a dungeon, the run's model chooses one short move from the
    # screen; a turn or a tilt goes on into 1.2 s forward at once (offered
    # alone, the model tilted down eight times in a row while the breath ran
    # out, Clione 2026-11-03).
    ready = {"readings": [presence("hud", "Hud")], "when": {"roi": "hud", "not_empty": True}}
    for name, mode, inp, _ in DG_MOVES:
        when = [dungeon] + ([f("self.mode", eq=mode)] if mode else [])
        then = L if name in ("Dg.Forward", "Dg.Jump") else [{"node": "Dg.Then"}]
        gated(name, cond(all_(*when)), dict(ready, **inp), then, retry, post=200, max_hit=DG_MAX)
    gated("Dg.Then", cond(dungeon), dict(ready, key=KEY_W, hold_ms=1200), L, retry, post=300, max_hit=DG_MAX)
    add({"name": "MQ.DgNav", "recognition": {"type": "AliceDecide", "decide": {
        "rules": DG_RULES, "candidates": [{"node": n, "description": d} for n, _, _, d in DG_MOVES]}},
        "action": {"type": "DoNothing"}, "next": [{"node": n} for n, _, _, _ in DG_MOVES], "on_error": retry,
        "rate_limit_ms": 300, "post_delay_ms": 0, "max_hit": DG_MAX})
