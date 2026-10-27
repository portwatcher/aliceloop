"""Stage craft, part 2 (2026-10-27): the walk from the Mondstadt waypoint
to the crafting bench, and the 浓缩树脂 craft, by dead reckoning. On the
map opened at the waypoint the bench icon stands 39 px from the player
marker at bearing 18° (about 20 m north-north-east). The camera is turned
to that bearing with relative mouse moves, the minimap arrow reporting the
facing after each W nudge; then W in 1.5 s strides until the F 合成 prompt.
The crafting panel (legacy frame of 2026-10-26, 1600x900): 浓缩树脂 is the
first item; 合成次数 with − / + and a slider; 需要 mora; 合成材料 pairs
owned / required; the 合成 button (F) bottom right."""

from genshin import ESC, F_KEY, KEY_M, KEY_W, add, blocked, combo, entry, gated, number, ocr, point, refs, scr, text, wait

WORLD = {"roi": "party", "not_empty": True}
R_PROMPT = [960, 415, 330, 55]
BEARING = (8, 28)   # the band around 18°
TURN, NUDGE_MS = 60, 150


def band(prefix, lo, hi):
    """Heading bands as recognitions (AliceCompare on the minimap arrow): the
    target band, and the turn directions the shorter way round."""
    centre = (lo + hi) // 2
    opposite = (centre + 180) % 360
    for name, op, value in ((f"{prefix}.Ge{lo}", "gte", str(lo)), (f"{prefix}.Le{hi}", "lte", str(hi)),
                            (f"{prefix}.Lt{lo}", "lte", str(lo - 1)), (f"{prefix}.GeOpp", "gte", str(opposite)),
                            (f"{prefix}.Gt{hi}", "gte", str(hi + 1)), (f"{prefix}.LeOpp", "lte", str(opposite - 1))):
        add({"name": name, "recognition": {"type": "AliceCompare", "compare": {"left": number("heading", "Read.Heading"), "op": op, "value": value}},
             "action": {"type": "DoNothing"}})
    combo(f"{prefix}.Facing", "And", [f"{prefix}.Ge{lo}", f"{prefix}.Le{hi}"])
    if opposite > hi:
        combo(f"{prefix}.Right", "Or", [f"{prefix}.Lt{lo}", f"{prefix}.GeOpp"])
        combo(f"{prefix}.Left", "And", [f"{prefix}.Gt{hi}", f"{prefix}.LeOpp"])
    else:
        combo(f"{prefix}.Right", "And", [f"{prefix}.GeOpp", f"{prefix}.Lt{lo}"])
        combo(f"{prefix}.Left", "Or", [f"{prefix}.Gt{hi}", f"{prefix}.LeOpp"])
    facing = {"all": [{"roi": "heading", "min": lo}, {"roi": "heading", "max": hi}]}
    if opposite > hi:
        right = {"any": [{"roi": "heading", "max": lo - 1}, {"roi": "heading", "min": opposite}]}
        left = {"all": [{"roi": "heading", "min": hi + 1}, {"roi": "heading", "max": opposite - 1}]}
    else:
        right = {"all": [{"roi": "heading", "min": opposite}, {"roi": "heading", "max": lo - 1}]}
        left = {"any": [{"roi": "heading", "min": hi + 1}, {"roi": "heading", "max": opposite - 1}]}
    return facing, right, left


def build():
    walk()
    craft()


def walk():
    """BenchNav, the map way (the legacy engine and BetterGI both steer by
    the map): on the map the player marker (AliceHeading: its box and its
    facing) and the bench icon (TemplateMatch of map_bench.png) give the
    turn from the facing to the bench (AliceBearing); the map is closed and
    the camera turned by a step sized to that turn, a short W puts the
    character on the camera, and once the turn is small a 1.5 s stride;
    then the map again, until the F 合成 prompt shows. Dead reckoning at a
    fixed bearing (20:49) walked into a house and up its wall."""
    ocr("Read.BenchPrompt", "合成", R_PROMPT)
    combo("Bw.Seen", "And", ["Sig.World", "Read.BenchPrompt"])
    map_roi = [0, 0, 1190, 900]
    add({"name": "Map.Player", "recognition": {"type": "AliceHeading", "heading": {
        "roi": map_roi, "lower": [0, 185, 225], "upper": [110, 255, 255], "min_pixels": 150, "max_pixels": 800}},
        "action": {"type": "DoNothing"}})
    add({"name": "Map.Bench", "recognition": {"type": "TemplateMatch", "roi": map_roi,
         "image": {"templates": ["map_bench.png"], "threshold": [0.8], "method": 5}}, "action": {"type": "DoNothing"}})
    add({"name": "Map.Turn", "recognition": {"type": "AliceBearing", "bearing": {
        "from": "Map.Player", "to": "Map.Bench", "facing": "Map.Player", "output": "turn"}}, "action": {"type": "DoNothing"}})
    add({"name": "Map.Dist", "recognition": {"type": "AliceBearing", "bearing": {
        "from": "Map.Player", "to": "Map.Bench", "output": "distance"}}, "action": {"type": "DoNothing"}})
    bands = [("Go", -8, 8, 0), ("R1", 9, 25, 150), ("R2", 26, 60, 400), ("R3", 61, 180, 900),
             ("L1", -25, -9, -150), ("L2", -60, -26, -400), ("L3", -180, -61, -900)]
    for name, lo, hi, _ in bands:
        for suffix, op, value in (("Lo", "gte", str(lo)), ("Hi", "lte", str(hi))):
            add({"name": f"Bd.{name}{suffix}", "recognition": {"type": "AliceCompare", "compare": {
                "left": number("turn", "Map.Turn"), "op": op, "value": value}}, "action": {"type": "DoNothing"}})
        combo(f"Bd.{name}", "And", [f"Bd.{name}Lo", f"Bd.{name}Hi"])
    world_guard = {"readings": [text("party", "Read.Party")], "when": WORLD}
    lst = refs("BN.Seen", *[f"BN.Map.{n}" for n, *_ in bands], "BN.Map.Blind", "BN.Open", "BN.Wait")
    err = refs("BN.Blocked")
    entry("BenchNav", lst, err)
    add({"name": "BN.Seen", "recognition": {"type": "And", "all_of": ["Bw.Seen"]},
         "action": {"type": "AliceSnapshot", "snapshot": {"id": "bench_prompt", "readings": [number("hp", "Read.HpCur")]}}, "post_delay_ms": 0})
    gated("BN.Open", scr("world"), dict(world_guard, key=KEY_M), lst, err, post=2500, max_hit=12, pre=0, rate=0)
    for name, lo, hi, dx in bands:
        guard = {"readings": [text("resin", "Lbl.MapResin"), number("turn", "Map.Turn")],
                 "when": {"all": [{"roi": "resin", "contains": "/"}, {"roi": "turn", "min": lo}, {"roi": "turn", "max": hi}]}, "key": ESC}
        after = "BN.Walk" if dx == 0 else f"BN.Move.{name}"
        gated(f"BN.Map.{name}", {"type": "And", "all_of": ["Sig.Map", f"Bd.{name}"]}, guard, refs(after, "BN.M.Wait"), err,
              post=1500, max_hit=12, pre=0, rate=0)
        if dx:
            gated(f"BN.Move.{name}", scr("world"), dict(world_guard, move={"dx": dx, "dy": 0}), refs("BN.Nudge"), lst,
                  post=150, max_hit=12, pre=0, rate=0)
    # The marker hides the icon when they overlap: with the player seen
    # and no bench, walk one stride and look again.
    gated("BN.Map.Blind", {"type": "And", "all_of": ["Sig.Map", "Map.Player"]},
          {"readings": [text("resin", "Lbl.MapResin")], "when": {"roi": "resin", "contains": "/"}, "key": ESC},
          refs("BN.Walk", "BN.M.Wait"), err, post=1500, max_hit=4, pre=0, rate=0)
    gated("BN.Nudge", scr("world"), dict(world_guard, key=KEY_W, hold_ms=NUDGE_MS), lst, lst, post=150, max_hit=24, pre=0, rate=0)
    gated("BN.Walk", scr("world"), dict(world_guard, key=KEY_W, hold_ms=1500), lst, lst, post=150, max_hit=12, pre=0, rate=0)
    wait("BN.M.Wait", refs("BN.Walk", *[f"BN.Move.{n}" for n, _, _, d in bands if d], "BN.M.Wait"), err, 10)
    wait("BN.Wait", lst, err, 20)
    blocked("BN.Blocked", "unknown_screen", "bench: neither the 合成 prompt nor the map with the player marker and the bench icon", [])


def craft():
    """CraftOpen: F on the 合成 prompt, end on the panel. CraftMake: on the
    panel with 浓缩树脂 selected, snapshot the counts, + until the count no
    longer rises (the slider caps at what the resin allows), 合成, then the
    获得 receipt is closed by the shared Close entry and ESC leaves the
    panel. CraftCheck: the map's counts against the snapshot (condensed up
    by the count; the resin spent is recorded)."""
    ocr("Lbl.CraftPanel", "^合成$", [100, 22, 80, 36])
    ocr("Lbl.CraftItem", "浓缩树脂", [1030, 92, 180, 40])
    combo("Sig.CraftPanel", "And", ["Lbl.CraftPanel", "Lbl.CraftItem"])
    ocr("Read.CraftCount", r"^\d+$", [1050, 508, 160, 38], replace=[[r"^合成次数\s*(\d+)$", "$1"]])
    ocr("Read.CraftCondensed", r"^\d+$", [1060, 24, 60, 34])
    ocr("Read.CraftResin", r"^\d+$", [1150, 24, 130, 34], replace=[[r"^(\d+)\s*/\s*\d+$", "$1"]])
    ocr("Read.ResinPer", r"^\d+$", [975, 758, 90, 30], replace=[[r"^\d+\s*/\s*(\d+)$", "$1"]])
    ocr("Lbl.CraftGo", "^合成$", [1390, 828, 140, 40])
    point("Pt.CraftPlus", 1343, 559)
    err = refs("CF.Blocked")
    entry("CraftOpen", refs("CF.Panel", "CF.F", "CF.O.Wait"), err)
    gated("CF.F", {"type": "And", "all_of": ["Bw.Seen"]},
          {"readings": [text("party", "Read.Party"), text("prompt", "Read.BenchPrompt")],
           "when": {"all": [WORLD, {"roi": "prompt", "contains": "合成"}]}, "key": F_KEY},
          refs("CF.Panel", "CF.O.Wait"), err, post=2500, max_hit=1)
    add({"name": "CF.Panel", "recognition": {"type": "And", "all_of": ["Sig.CraftPanel"]}, "action": {"type": "AliceSnapshot", "snapshot": {
        "id": "craft_panel", "readings": [number("condensed", "Read.CraftCondensed"), number("resin", "Read.CraftResin")]}}, "post_delay_ms": 0})
    wait("CF.O.Wait", refs("CF.Panel", "CF.O.Wait"), err, 20)
    entry("CraftMake", refs("CF.Snap"), err)
    readings = [number("condensed", "Read.CraftCondensed"), number("resin", "Read.CraftResin"), number("count", "Read.CraftCount")]
    add({"name": "CF.Snap", "recognition": {"type": "And", "all_of": ["Sig.CraftPanel", "Read.CraftCount"]},
         "action": {"type": "AliceSnapshot", "snapshot": {"id": "craft_before", "readings": readings}},
         "next": refs("CF.Plus"), "on_error": err, "timeout_ms": 10000, "post_delay_ms": 0, "max_hit": 1})
    # + while the count rises (five at most, the condensed cap); then a
    # fresh snapshot of the final count before 合成.
    gated("CF.Plus", {"type": "And", "all_of": ["Sig.CraftPanel", "Read.CraftCount"]},
          {"readings": [text("item", "Lbl.CraftItem"), number("count", "Read.CraftCount"), text("plus", "Pt.CraftPlus")],
           "when": {"all": [{"roi": "item", "contains": "浓缩树脂"}, {"roi": "count", "max": 4}]}, "click": "plus"},
          refs("CF.Plus", "CF.Final"), refs("CF.Final"), post=800, max_hit=5)
    add({"name": "CF.Final", "recognition": {"type": "And", "all_of": ["Sig.CraftPanel", "Read.CraftCount"]},
         "action": {"type": "AliceSnapshot", "snapshot": {"id": "craft_before", "readings": readings}},
         "next": refs("CF.Go"), "on_error": err, "timeout_ms": 10000, "post_delay_ms": 0, "max_hit": 1})
    gated("CF.Go", {"type": "And", "all_of": ["Sig.CraftPanel", "Lbl.CraftGo"]},
          {"readings": [text("item", "Lbl.CraftItem"), text("go", "Lbl.CraftGo"), number("count", "Read.CraftCount"), number("resin", "Read.CraftResin")],
           "when": {"all": [{"roi": "item", "contains": "浓缩树脂"}, {"roi": "go", "equals": "合成"}, {"roi": "count", "min": 1}, {"roi": "resin", "min": 40}]},
           "click": "go"},
          refs("CF.Done", "CF.G.Wait"), err, post=4000, max_hit=1)
    # After 合成: a 获得 receipt (closed by Close), the panel again, or the world.
    add({"name": "CF.Done", "recognition": scr("receipt", "unknown", "world"), "action": {"type": "DoNothing"}, "post_delay_ms": 0})
    wait("CF.G.Wait", refs("CF.Done", "CF.G.Wait"), err, 20)
    blocked("CF.Blocked", "unknown_screen", "craft: the 合成 panel with 浓缩树脂 and its count was not reached", [])
