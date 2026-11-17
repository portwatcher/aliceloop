"""The main quest's state block (docs/state-design.md §4): the readings the
run's state is estimated from, its fields, what each input should achieve
and what counts as progress. Facts and their sources: docs/aion2_facts.md;
the reading nodes: readings.py; the effects: decide.py."""

from decide import EFFECTS, PROGRESS

HUD = {"field": "ui.hud", "is": True}


def reading(name, node, kind="presence", every=0, hud=False):
    r = {"name": name, "node": node, "kind": kind}
    if every:
        r["every_ms"] = every
    if hud:
        r["valid_when"] = HUD
    return r


def is_(reading_, value=True):
    return {"reading": reading_, "is": value}


def case(value, when):
    return {"value": value, "when": when}


# The tracker's verbs (docs/state-design.md §6), from the objectives of both
# walkthroughs; the earliest in the text wins, the current objective's
# before a later line's description ("Enter Clione Lake Cave / Investigate
# the cave").
VERBS = [
    {"value": "talk", "match": r"(?i)talk ?to|speak ?(to|with)|report ?to"},
    {"value": "defeat", "match": r"(?i)defeat|kill|slay|hunt|eliminate|subdue|destroy|repel|exterminate|purge"},
    # "Remember the Dawn Legion Forward Base / Bind with the Kibelisk": a
    # new character's third step (live, 2026-11-14), an F at the Kibelisk
    {"value": "interact", "match": r"(?i)investigate|examine|check|collect|gather|find|search|obtain|open|approach ?the ?treasure|bind|remember|register|attune|activate"},
    {"value": "go", "match": r"(?i)go ?to|enter|dive|move|approach|head|follow|return|reach|updraft|fly|cross|climb"},
]
DUNGEONS = r"(?i)clione|chilly ?hideout|coastal ?cave|mushroom ?cave|ugaros"
# a target's name without its level before it and its distance after it
NAME = r"([A-Za-z]{2}[A-Za-z' .-]*?)(?:\s*[0-9Oo]+\s*m)?\s*$"

STATE = {
    "readings": [
        reading("hud", "Hud"),
        # The OCR readings cost some 60 ms each; read every frame, a fight's
        # frame took 0.65 s and its facts went stale between frames, the
        # macro let go (live, 2026-11-17): the slow ones have their period.
        reading("hp", "St.Hp", "text", every=500, hud=True),
        reading("dialogue", "Dlg.Icon"),
        reading("choice", "Dlg.Choice", every=300),
        reading("menux", "Menu.Close"),
        reading("wtitle", "St.WinTitle", "text", every=300),
        reading("popup", "Popup.Close", every=300),
        reading("complete", "Quest.Complete", every=300),
        reading("rewards", "Rewards.Title", every=300),
        reading("dead", "Dead", every=600),
        reading("prompt", "St.Prompt", "text", every=300, hud=True),
        reading("castbar", "Cast.Bar", hud=True),
        reading("castlabel", "Cast.Label", every=300, hud=True),
        reading("automove", "AutoMove", every=300, hud=True),
        reading("tbar", "Tgt.Bar", hud=True),
        reading("tyellow", "Tgt.Yellow", hud=True),
        reading("twarm", "Tgt.Warm", hud=True),
        reading("tquest", "Tgt.Quest", hud=True),
        reading("thurt", "Tgt.Hurt", hud=True),
        # a fight's numbers on every frame: only with a target, so that no
        # bar is no health of 0
        {"name": "thp", "node": "Tgt.Hp", "kind": "presence", "valid_when": {"field": "target.present", "is": True}},
        reading("ttot", "Tgt.ToT", hud=True),
        reading("tname", "St.TgtText", "text", every=300, hud=True),
        # the game walks the character in now (2026-11-17): the distance
        # only says whether a target is within the chase
        reading("tdist", "St.TgtDist", "text", every=500, hud=True),
        reading("track", "St.Track", "text", every=500, hud=True),
        reading("trackdist", "St.TrackDist", "text", every=500, hud=True),
        reading("place", "St.Place", "text", every=1000, hud=True),
        reading("mode", "St.Mode", "text", every=500, hud=True),
    ],
    "fields": [
        {"name": "ui.hud", "type": "bool", "from": "hud"},
        # a menu's X counts with the HUD (the Cube, the main menu) or a
        # window title (the skill window, the map); a dialogue shows the
        # same X with neither, and Esc there would leave the conversation
        {"name": "ui.screen", "type": "enum", "default": "other", "cases": [
            case("dead", is_("dead")), case("popup", is_("popup")), case("complete", is_("complete")), case("rewards", is_("rewards")),
            case("menu", {"reading": "wtitle", "matches": r"^Settings$"}),
            case("dialogue", is_("dialogue")),
            case("choice", is_("choice")),
            case("menu", {"all": [is_("menux"), {"any": [is_("hud"), {"reading": "wtitle", "matches": r"^[A-Z][a-z]+([:;]? ?[A-Z][a-z]+)*$"}]}]}),
            case("world", is_("hud"))]},
        # what ends a fight at once, from the three readings that show it:
        # ui.screen needs every window's OCR, half a fight's frame
        {"name": "ui.halt", "type": "enum", "default": "none", "cases": [
            case("dead", is_("dead")), case("dialogue", is_("dialogue")), case("choice", is_("choice"))]},
        {"name": "ui.prompt", "type": "text", "from": "prompt", "estimate": {"hold_ms": 1000}},
        # no prompt read is "none" (empty), a prompt read that no entry
        # matches is "none" too (default)
        {"name": "ui.prompt_kind", "type": "enum", "from": "prompt", "default": "none", "empty": "none", "map": [
            {"value": "talk", "match": r"(^|\s)F ?Talk"}, {"value": "interact", "match": r"(^|\s)F ?[A-Z][a-z]+"}], "estimate": {"hold_ms": 1000}},
        {"name": "self.hp", "type": "gauge", "from": "hp", "estimate": {"hold_ms": 3000}},
        # the shield in parentheses after the HP: a hit takes it first
        {"name": "self.shield", "type": "number", "from": "hp", "pattern": r"\(\+?([0-9,]+)\)", "estimate": {"hold_ms": 3000}},
        {"name": "self.mode", "type": "enum", "from": "mode", "map": [
            {"value": "swim", "match": "Swim"}, {"value": "flight", "match": "Flight"}, {"value": "ground", "match": "Ground"}],
         "estimate": {"hold_ms": 3000}},
        # a cast: its bar, or its label when a subtitle hides the bar
        {"name": "self.cast", "type": "enum", "default": "none", "cases": [
            case("casting", is_("castbar")), case("casting", is_("castlabel"))], "estimate": {"hold_ms": 1000}},
        {"name": "self.automove", "type": "bool", "from": "automove", "estimate": {"hold_ms": 1000}},
        {"name": "place.name", "type": "text", "from": "place", "estimate": {"hold_ms": 5000}},
        # a place name read and not a dungeon's is the world; one read empty
        # gives nothing, so a frame without the name in a dungeon does not
        # make it the world (Alt+1 there, video 2 63.0 s at 5 fps)
        {"name": "place.kind", "type": "enum", "from": "place", "default": "world", "map": [
            {"value": "dungeon", "match": DUNGEONS}, {"value": "subspace", "match": r"(?i)subspace"}], "estimate": {"hold_ms": 5000}},
        {"name": "target.present", "type": "bool", "from": "tbar"},
        # a name read twice the same: OCR varies a letter ("LakeGuardlan")
        {"name": "target.name", "type": "text", "from": "tname", "pattern": NAME, "estimate": {"hold_ms": 1500, "confirm": 2}},
        # an enemy's bar shows its level before the name ("5 Lake Guardian
        # 13m"; the boss's name is white), an object's none ("Clione Lake
        # Cave Entrance 0m"); an enemy's name is yellow too
        {"name": "target.kind", "type": "enum", "default": "object", "cases": [
            case("none", is_("tbar", False)),
            case("enemy", {"reading": "tname", "matches": r"^\W{0,3}[0-9]{1,2} ?[A-Za-z]"}),
            case("enemy", is_("tyellow")),
            case("enemy", is_("twarm"))]},
        # never fought (docs/aion2_facts.md §3): a trap, a quest object
        # a name not read this time gives nothing: no default, the last
        # class holds (the boss's name lost for a frame became a creature,
        # video 2 158 s at 5 fps)
        {"name": "target.class", "type": "enum", "from": "tname", "map": [
            {"value": "trap", "match": r"(?i)self.?destruct|trap"},
            # a Balaur Watchstone shows a level like an enemy, has no health
            # bar on its plate and is no quest enemy: Tab took one 22 m off
            # and the fight chased it (live, 2026-11-17)
            {"value": "object", "match": r"(?i)chest|coll?ect|odyl|suppl(y|ies)|corpse|crate|remnant|tablet|device|entrance|watch ?stone"},
            {"value": "creature", "match": r"[A-Za-z]{3}"}], "estimate": {"hold_ms": 1500}},
        # Clione's boss by its distinctive word (OCR read "5xeakelGuardian",
        # "Lake.Guardian"): taken at its first reading, kept until two read
        # otherwise, so one misread ("Guafdian") does not end the boss fight
        # and the fight starts as the boss's. Apart from the class, which
        # must forbid a chest at its first reading.
        {"name": "target.boss", "type": "enum", "from": "tname", "map": [
            {"value": "yes", "match": r"(?i)guard[il1]an"}, {"value": "no", "match": r"[A-Za-z]{3}"}],
         "estimate": {"hold_ms": 1500, "keep": 2}},
        {"name": "target.quest", "type": "bool", "from": "tquest", "estimate": {"hold_ms": 1500}},
        {"name": "target.hurt", "type": "bool", "from": "thurt", "estimate": {"hold_ms": 1500}},
        # the target's health from its bar's red (5300 pixels full), a
        # percentage; forgotten when the target goes
        {"name": "target.hp", "type": "gauge", "from": "thp", "full": 5300, "estimate": {"hold_ms": 1500},
         "invalidate_on": ["target.present"]},
        # the target attacks the character: the target of the target is shown
        {"name": "target.aggro", "type": "bool", "from": "ttot", "estimate": {"hold_ms": 1500}},
        # OCR loses single digits and misreads ("1m" read "me", "10m" "0m"):
        # no faster than 15 m/s, forgotten when the target goes or changes
        # kind (its name's OCR varies too much). No median: the median of
        # three lagged a running approach by a second and it overshot
        # (live, 2026-11-14); the rate limit rejects the misreads it caught
        {"name": "target.distance", "type": "number", "from": "tdist", "pattern": r"([0-9Oo]+)\s*[mM]", "ocr_digits": True,
         "estimate": {"max_rate_per_s": 15, "hold_ms": 1500}, "invalidate_on": ["target.present", "target.kind"]},
        {"name": "task.objective", "type": "text", "from": "track", "estimate": {"hold_ms": 3000}},
        # the step's count, "Defeat the group of Drakan (3/11)" (taskbook:
        # a count that rises is progress); read twice the same, so one
        # misread digit is no kill
        {"name": "task.count", "type": "gauge", "from": "track", "ocr_digits": True,
         "pattern": r"[(（\[]\s*([0-9OolI|]{1,3})\s*/\s*([0-9OolI|]{1,3})\s*[)）\]]", "estimate": {"hold_ms": 3000, "confirm": 2}},
        # an objective read without a known verb is "none"; the tracker
        # read empty keeps the last verb for its hold
        # the step is the tracker's last line, under the quest's title
        # ("Search Daminu Forest with Robin / Defeat the Kerubar attacking
        # the members (0/3)", live 2026-11-14): its verb is the last one
        {"name": "task.verb", "type": "enum", "from": "track", "default": "none", "latest": True, "map": VERBS, "estimate": {"hold_ms": 3000}},
        # "0m" is read "Om" (2026-11-03): ocr_digits
        {"name": "task.distance", "type": "number", "from": "trackdist", "pattern": r"([0-9Oo]+)\s*[mM]\b", "ocr_digits": True,
         "estimate": {"hold_ms": 3000}},
    ],
    "effects": EFFECTS,
    "progress": PROGRESS,
    # no progress for the engine's default 3 minutes is a stall
    # (docs/state-design.md §8), except while dead: the resurrection and the
    # walk back are no stall of the quest
    "stall": {"unless": {"field": "ui.screen", "eq": "dead"}},
}
