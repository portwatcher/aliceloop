"""The main quest's state block (docs/state-design.md §4): the readings the
run's state is estimated from and its fields. Facts and their sources are
docs/aion2_facts.md. The reading nodes read raw text (OCR without
`expected`): the fields interpret it, so a misread is recorded as what it
was instead of a miss."""

from aion2 import (R_HUD, R_HP, R_MODE, R_PLACE, R_TARGET, R_TARGET_DIST, R_TRACK, R_TRACK_DIST, add)


def raw_ocr(name, roi, **kw):
    o = dict(kw)
    add({"name": name, "recognition": {"type": "OCR", "roi": roi, "ocr": o}, "action": {"type": "DoNothing"}})


def nodes():
    """The reading nodes the state needs beside the recipe's own."""
    # the HP and MP numbers ("767/767 (+425)"), anchored: a mail window's
    # "Time Sent 07/30/2026" in the same box is no HUD (2026-11-12)
    raw_ocr("St.Hud", R_HUD, expected=[r"^[0-9,]+/[0-9,]+"])
    raw_ocr("St.Hp", R_HP)
    raw_ocr("St.TgtText", R_TARGET)
    raw_ocr("St.TgtDist", R_TARGET_DIST)
    # the current objective only: white, where the steps done are struck
    # through in grey (Track.White, the generator's colour filter)
    raw_ocr("St.Track", R_TRACK, color_filter="Track.White")
    raw_ocr("St.TrackDist", R_TRACK_DIST)
    raw_ocr("St.Place", R_PLACE)
    raw_ocr("St.Mode", R_MODE)


HUD = {"field": "ui.hud", "is": True}


def reading(name, node, kind="presence", every=0, hud=False):
    r = {"name": name, "node": node, "kind": kind}
    if every:
        r["every_ms"] = every
    if hud:
        r["valid_when"] = HUD
    return r


def case(value, reading_, is_=True):
    return {"value": value, "when": {"reading": reading_, "is": is_}}


# The verbs of the tracker's current objective (docs/state-design.md §6),
# from the objectives of both walkthroughs (docs/aion2_facts.md §4).
VERBS = [
    {"value": "talk", "match": r"(?i)talk ?to|speak ?(to|with)|report ?to"},
    {"value": "defeat", "match": r"(?i)defeat|kill|slay|hunt|eliminate|subdue|destroy|repel|exterminate|purge"},
    {"value": "interact", "match": r"(?i)investigate|examine|check|collect|gather|find|search|obtain|use|open|approach the treasure"},
    {"value": "go", "match": r"(?i)go ?to|enter|dive|move|approach|head|follow|return|reach|updraft|fly|cross|climb"},
]

STATE = {
    "readings": [
        reading("hud", "St.Hud"),
        reading("hp", "St.Hp", "text", hud=True),
        reading("dialogue", "Dlg.Icon"),
        reading("menu", "Menu.Open"),
        reading("popup", "Popup.Close", every=300),
        reading("complete", "Quest.Complete", every=300),
        reading("rewards", "Rewards.Title", every=300),
        reading("dead", "Dead", every=600),
        reading("tbar", "Tgt.Bar", hud=True),
        reading("tyellow", "Tgt.Yellow", hud=True),
        reading("tname", "St.TgtText", "text", hud=True),
        reading("tdist", "St.TgtDist", "text", hud=True),
        reading("track", "St.Track", "text", every=500, hud=True),
        reading("trackdist", "St.TrackDist", "text", every=500, hud=True),
        reading("place", "St.Place", "text", every=1000, hud=True),
        reading("mode", "St.Mode", "text", every=500, hud=True),
        reading("castbar", "Cast.Bar", hud=True),
    ],
    "fields": [
        {"name": "ui.hud", "type": "bool", "from": "hud"},
        {"name": "ui.screen", "type": "enum", "default": "other", "cases": [
            case("dead", "dead"), case("popup", "popup"), case("complete", "complete"), case("rewards", "rewards"),
            case("dialogue", "dialogue"), case("menu", "menu"), case("world", "hud")]},
        {"name": "self.hp", "type": "gauge", "from": "hp", "estimate": {"hold_ms": 3000}},
        # the shield in parentheses after the HP ("767/767 (+425)"): a hit
        # takes it before the HP
        {"name": "self.shield", "type": "number", "from": "hp", "pattern": r"\(\+?([0-9,]+)\)", "estimate": {"hold_ms": 3000}},
        {"name": "self.mode", "type": "enum", "from": "mode", "map": [
            {"value": "swim", "match": "Swim"}, {"value": "flight", "match": "Flight"}, {"value": "ground", "match": "Ground"}],
         "estimate": {"hold_ms": 3000}},
        {"name": "place", "type": "text", "from": "place", "estimate": {"hold_ms": 5000}},
        {"name": "target.present", "type": "bool", "from": "tbar"},
        {"name": "target.name", "type": "text", "from": "tname"},
        # an enemy's bar shows its level before the name ("5 Lake Guardian
        # 13m", the boss's name white); an object's has none ("Clione Lake
        # Cave Entrance 0m"). An enemy's name is yellow too.
        {"name": "target.kind", "type": "enum", "default": "object", "cases": [
            case("none", "tbar", False),
            {"value": "enemy", "when": {"reading": "tname", "matches": r"^\W{0,3}[0-9]{1,2} ?[A-Za-z]"}},
            case("enemy", "tyellow")]},
        {"name": "target.distance", "type": "number", "from": "tdist", "pattern": r"(\d+)\s*[mM]",
         "estimate": {"max_rate_per_s": 15, "hold_ms": 1500}, "invalidate_on": ["target.present"]},
        {"name": "task.objective", "type": "text", "from": "track", "estimate": {"hold_ms": 3000}},
        {"name": "task.verb", "type": "enum", "from": "track", "default": "none", "earliest": True, "map": VERBS, "estimate": {"hold_ms": 3000}},
        {"name": "task.distance", "type": "number", "from": "trackdist", "pattern": r"(\d+)\s*[mM]", "estimate": {"hold_ms": 3000}},
        {"name": "self.casting", "type": "bool", "from": "castbar"},
    ],
}
