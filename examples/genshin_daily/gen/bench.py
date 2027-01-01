"""Stage craft, part 2 (2026-10-27): the walk from the Mondstadt waypoint
to the crafting bench, and the 浓缩树脂 craft, by dead reckoning. On the
map opened at the waypoint the bench icon stands 39 px from the player
marker at bearing 18° (about 20 m north-north-east). The camera is turned
to that bearing with relative mouse moves, the minimap arrow reporting the
facing after each W nudge; then W in 1.5 s strides until the F 合成 prompt.
The crafting panel (native frame of 2026-10-26, 1600x900): 浓缩树脂 is the
first item; 合成次数 with − / + and a slider; 需要 mora; 合成材料 pairs
owned / required; the 合成 button (F) bottom right."""

import math

from genshin import F_KEY, KEY_W, MMB, SPACE, add, blocked, combo, done, entry, gated, number, ocr, point, refs, scr, text, wait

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
        add({"name": name, "recognition": {"type": "AliceCompare", "compare": {"left": number("heading", "Read.HeadingCity"), "op": op, "value": value}},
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


# BetterGI's route to the Mondstadt bench (bettergi-scripts-list,
# repo/js/传送至指定合成台/assets/蒙德合成台.json by naralan, bgi 0.42.3; an
# external reference, read here, never vendored): teleport (-872.75,
# 2275.5) → (-886, 2267) → (-889.8, 2267.5) in BetterGI's game units (x
# grows west, y north, metres). From the landing point: 15.7 m at 123°,
# then 3.8 m at 83°.
ROUTE = [(-872.75, 2275.5), (-886.0, 2267.0), (-889.8, 2267.5)]
STRIDE_MS, METRES_PER_SECOND = 1500, 4.5


def legs(route=ROUTE):
    """A BetterGI route as (bearing, metres) legs: x grows west, y north."""
    out = []
    for (x0, y0), (x1, y1) in zip(route, route[1:]):
        east, north = -(x1 - x0), y1 - y0
        bearing = round(math.degrees(math.atan2(east, north))) % 360
        metres = math.hypot(east, north)
        out.append((bearing, metres))
    return out


def reckon(p, bd, route, ends, err, after=(), extra=3):
    """Dead reckoning along a route's legs, one leg after another: legs
    named {p}1…, heading bands {bd}1…; every leg's list tries the walk's end
    nodes first (the prompt seen, the name-tag approach). The last leg walks
    `extra` strides past its length, then goes on to `after`. Returns the
    first leg's start node."""
    guard = {"readings": [text("party", "Read.Party")], "when": WORLD}
    head = [text("party", "Read.Party"), number("heading", "Read.HeadingCity")]
    route = legs(route)
    first = None
    for i, (bearing, metres) in enumerate(route):
        leg = f"{p}{i + 1}"
        last = i == len(route) - 1
        facing, right, left = band(f"{bd}{i + 1}", bearing - 10, bearing + 10)
        strides = max(1, round(metres / (METRES_PER_SECOND * STRIDE_MS / 1000)))
        nxt = [f"{p}{i + 2}.Start"] if not last else list(after)
        # A stride can leave the arrow outside the band (2026-10-28 03:28:
        # 109 after the first of leg 1's two strides): the leg turns back
        # and finishes its strides; the next leg starts only once they are
        # spent (Maa skips a node past its max_hit) and the arrow faces.
        # The arrow's shape is ambiguous at some facings (03:32: 192 pixels,
        # a 20x17 box, no heading for 30 s): with no heading, a small turn
        # and a nudge change the facing. The jiggle comes before the next
        # leg and only without a heading: one unreadable frame after the
        # first stride otherwise fell through to the next leg's start, and
        # on to the last leg (2026-11-15 05:54, two legs of the guild walk
        # skipped and the walk ended at the 猎鹿人's counter).
        lst = refs(*ends, f"{leg}.Walk", f"{leg}.TurnRight", f"{leg}.TurnLeft", f"{leg}.Jiggle", *nxt, f"{leg}.Wait")
        add({"name": f"{leg}.Start", "recognition": {"type": "DirectHit"}, "action": {"type": "DoNothing"},
             "next": lst, "on_error": err, "timeout_ms": 30000, "post_delay_ms": 0})
        if first is None:
            first = f"{leg}.Start"
        gated(f"{leg}.TurnRight", {"type": "And", "all_of": ["Sig.World", f"{bd}{i + 1}.Right"]},
              {"readings": head, "when": {"all": [WORLD, right]}, "move": {"dx": TURN, "dy": 0}},
              refs(f"{leg}.Nudge"), lst, post=150, max_hit=40, timeout=20000, pre=0, rate=0)
        gated(f"{leg}.TurnLeft", {"type": "And", "all_of": ["Sig.World", f"{bd}{i + 1}.Left"]},
              {"readings": head, "when": {"all": [WORLD, left]}, "move": {"dx": -TURN, "dy": 0}},
              refs(f"{leg}.Nudge"), lst, post=150, max_hit=40, timeout=20000, pre=0, rate=0)
        gated(f"{leg}.Nudge", scr("world"), dict(guard, key=KEY_W, hold_ms=NUDGE_MS), lst, lst, post=150, max_hit=80, timeout=20000, pre=0, rate=0)
        gated(f"{leg}.Jiggle", {"type": "And", "all_of": ["Sig.World", "Head.None"]}, dict(guard, move={"dx": 25, "dy": 0}),
              refs(f"{leg}.Nudge"), lst, post=150, max_hit=20, timeout=20000, pre=0, rate=0)
        # Facing the leg: its strides; the last leg strides until the prompt.
        gated(f"{leg}.Walk", {"type": "And", "all_of": ["Sig.World", f"{bd}{i + 1}.Facing"]},
              {"readings": head, "when": {"all": [WORLD, facing]}, "key": KEY_W, "hold_ms": STRIDE_MS},
              lst, lst, post=150, max_hit=strides if not last else strides + extra, pre=0, rate=0)
        wait(f"{leg}.Wait", lst, err, 20)
    return first


def walk():
    """BenchWalk: dead reckoning along BetterGI's route from the city
    waypoint. For each leg the camera is turned until the minimap arrow
    sits within 10° of the leg's bearing (a W nudge after each relative
    mouse move puts the arrow on the camera), then W strides of 1.5 s for
    the leg's length at about 4.5 m/s; the last leg strides until the F
    合成 prompt shows, which ends the walk. A fixed 18° guess (20:49) was
    the wrong direction altogether and climbed a house."""
    # Two options at the bench (21:27 frame): 蒂玛乌斯 highlighted on the
    # first row and 合成 on the second, so the crop spans both rows and the
    # 合成 row is clicked rather than F pressed on the highlighted one.
    ocr("Read.BenchPrompt", "^合成$", [960, 400, 330, 110])
    # The highlighted row (F acts on it) and the row below it: clicking the
    # lower 合成 only moves it up (21:29), F then activates it.
    ocr("Read.BenchTop", "合成", R_PROMPT)
    ocr("Read.BenchLower", "合成", [960, 455, 330, 55])
    combo("Bw.Seen", "And", ["Sig.World", "Read.BenchPrompt"])
    guard = {"readings": [text("party", "Read.Party")], "when": WORLD}
    err = refs("BW.Blocked")
    add({"name": "BW.Seen", "recognition": {"type": "And", "all_of": ["Bw.Seen"]},
         "action": {"type": "AliceSnapshot", "snapshot": {"id": "bench_prompt", "readings": [number("hp", "Read.HpCur")]}}, "post_delay_ms": 0})
    # Timaeus's name tag (蒂玛乌斯, 炼金学者) stands beside the bench: once it
    # is in view, the camera is aimed at it and W strides close in until the
    # 合成 prompt, as FindReward does with the reward tree. Dead reckoning
    # alone ended in the general store's corner three times on 2026-10-28
    # (03:21-03:36), a few metres from the bench, the arrow's heading
    # unreadable at some facings.
    ocr("Read.Timaeus", "蒂玛乌斯", [0, 120, 1340, 420])
    approach = {"aim": "Read.Timaeus", "aim_ms": 3000, "gain": 0.25, "aim_tolerance": 60, "aim_sweep": 1}
    gated("BW.Approach", {"type": "And", "all_of": ["Sig.World", "Read.Timaeus"]},
          dict(guard, macro=[approach, {"key": KEY_W, "hold_ms": 700}], watch=[{"node": "Read.BenchPrompt"}], repeat=12),
          refs("BW.Seen", "BW.Approach", "BW.A.Wait"), refs("BW.Seen", "BW.Approach", "BW.A.Wait"), post=150, max_hit=6, timeout=60000, pre=0, rate=0)
    wait("BW.A.Wait", refs("BW.Seen", "BW.Approach", "BW.A.Wait"), err, 10, expect="world")
    first = reckon("BW", "Bd", ROUTE, ("BW.Seen", "BW.Approach"), err)
    entry("BenchWalk", refs("BW.Seen", "BW.Reset"), err)
    gated("BW.Reset", scr("world"), dict(guard, key=MMB), refs(first), err, post=1200, max_hit=1)
    blocked("BW.Blocked", "unknown_screen", "bench: no 合成 prompt at the end of BetterGI's route from the city waypoint", [])


def by_room(bound):
    """A guard on the count against the room under five condensed, one branch
    per held count below five (a guard cannot add two readings); bound(room)
    is the count's predicate."""
    return {"any": [{"all": [{"roi": "condensed", "min": held, "max": held}, {"roi": "count", **bound(5 - held)}]}
                    for held in range(5)]}


def craft():
    """CraftOpen: F on the 合成 prompt, end on the panel. CraftMake: on the
    panel with 浓缩树脂 selected, snapshot the counts, − or + until the count
    fills the room under five condensed or stops rising (the slider caps at
    what the resin allows), 合成, then the
    获得 receipt is closed by the shared Close entry and ESC leaves the
    panel. CraftCheck: the map's counts against the snapshot (condensed up
    by the count; the resin spent is recorded)."""
    ocr("Lbl.CraftPanel", "^合成$", [100, 22, 80, 36])
    ocr("Lbl.CraftItem", "浓缩树脂", [1030, 92, 180, 40])
    combo("Sig.CraftPanel", "And", ["Lbl.CraftPanel", "Lbl.CraftItem"])
    ocr("Read.CraftCount", r"^\d+$", [1050, 508, 160, 38], replace=[[r"^合成次数\s*(\d+)$", "$1"]])
    # The icon joins the digit: "?0" (2026-10-28 03:39). With detection over
    # [1060,24,60,34] a lone 0 read "o" (2026-11-29 05:50: CraftOpen failed
    # and nothing was crafted). No single crop reads every saved panel:
    # recognition only over [1062,24,44,34] misses 2026-11-28's 0, over
    # [1060,24,60,34] 2026-11-29's. The count is their Or, which reads as
    # the first crop that hit (contract R5).
    digits = [[r"[^0-9]", ""]]
    ocr("Read.CraftCondensedA", r"^\d+$", [1062, 24, 44, 34], only_rec=True, replace=digits)
    ocr("Read.CraftCondensedB", r"^\d+$", [1060, 24, 60, 34], only_rec=True, replace=digits)
    # The top bar is right-aligned: with 7 digits of Mora it sits up to 24 px
    # further right (2027-01-01 22:29, 3118793 Mora), past both crops. The
    # same crop moved with the bar reads that frame, and cut at the same
    # distance from the digit it reads all 12 saved panels (0, 1, 4, 5).
    ocr("Read.CraftCondensedC", r"^\d+$", [1081, 24, 44, 34], only_rec=True, replace=digits)
    combo("Read.CraftCondensed", "Or", ["Read.CraftCondensedA", "Read.CraftCondensedB", "Read.CraftCondensedC"])
    ocr("Read.CraftResin", r"^\d+$", [1150, 24, 130, 34], replace=[[r"^(\d+)\s*/\s*\d+$", "$1"]])
    ocr("Read.ResinPer", r"^\d+$", [975, 758, 90, 30], replace=[[r"^\d+\s*/\s*(\d+)$", "$1"]])
    ocr("Lbl.CraftGo", "^合成$", [1390, 828, 140, 40])
    point("Pt.CraftPlus", 1343, 559)
    point("Pt.CraftMinus", 896, 559)
    err = refs("CF.Blocked")
    # The two-row crop reads 合成 on a fresh frame where the single-row
    # crop stayed empty four times (21:31). Click the 合成 row first (a
    # lower row moves up; the highlighted row may open the panel), then F
    # on the highlighted row.
    # F opens the bench's own line first (21:33: 合成台 "地水火风，领我敕命…"
    # as a dialogue); SPACE advances it to the panel.
    ocr("Lbl.BenchIntro", "^合成台$", [640, 700, 320, 50])
    # The panel can open on another item (口袋锚点 on 2026-10-29 03:18, once
    # the resin fell below one craft and 浓缩树脂 left the craftable list):
    # select 浓缩树脂 from the grid when it is there, else the panel without
    # it ends the stage (CraftMake then finds no item and CraftClose leaves).
    ocr("Read.CraftGrid", "^浓缩树脂$", [40, 150, 590, 650])
    # "Another item" is list order, not a negative match (RE2 has no
    # lookahead): CF.Panel with 浓缩树脂 selected is tried first everywhere.
    combo("Sig.OtherPanel", "And", ["Lbl.CraftPanel"])
    o_list = refs("CF.Panel", "CF.Select", "CF.NoItem", "CF.Intro", "CF.Pick", "CF.O.Wait")
    entry("CraftOpen", o_list, err)
    gated("CF.Select", {"type": "And", "all_of": ["Sig.OtherPanel", "Read.CraftGrid"]},
          {"readings": [text("title", "Lbl.CraftPanel"), text("item", "Read.CraftGrid")],
           "when": {"all": [{"roi": "title", "equals": "合成"}, {"roi": "item", "equals": "浓缩树脂"}]}, "click": "item"},
          o_list, o_list, post=1500, max_hit=3)
    done("CF.NoItem", {"type": "And", "all_of": ["Sig.OtherPanel"]})
    gated("CF.Intro", {"type": "And", "all_of": ["Lbl.BenchIntro"]},
          {"readings": [text("title", "Lbl.BenchIntro")], "when": {"roi": "title", "equals": "合成台"}, "key": SPACE},
          refs("CF.Panel", "CF.Intro", "CF.O.Wait"), o_list, post=2000, max_hit=4)
    gated("CF.Pick", {"type": "And", "all_of": ["Bw.Seen"]},
          {"readings": [text("party", "Read.Party"), text("prompt", "Read.BenchPrompt")],
           "when": {"all": [WORLD, {"roi": "prompt", "contains": "合成"}]}, "click": "prompt"},
          refs("CF.Panel", "CF.F", "CF.O.Wait"), o_list, post=1500, max_hit=3)
    gated("CF.F", {"type": "And", "all_of": ["Bw.Seen"]},
          {"readings": [text("party", "Read.Party"), text("prompt", "Read.BenchPrompt")],
           "when": {"all": [WORLD, {"roi": "prompt", "contains": "合成"}]}, "key": F_KEY},
          refs("CF.Panel", "CF.Intro", "CF.O.Wait"), o_list, post=2500, max_hit=3)
    add({"name": "CF.Panel", "recognition": {"type": "And", "all_of": ["Sig.CraftPanel"]}, "action": {"type": "AliceSnapshot", "snapshot": {
        "id": "craft_panel", "readings": [number("condensed", "Read.CraftCondensed"), number("resin", "Read.CraftResin")]}}, "post_delay_ms": 0})
    wait("CF.O.Wait", refs("CF.Panel", "CF.O.Wait"), err, 20)
    # Materials short (a positive reading of the 合成材料 cells, "119 / 1"
    # and "168 / 60" on 2026-10-29): CraftMake ends without crafting.
    for i, r in ((1, [845, 760, 110, 30]), (2, [960, 760, 110, 30])):
        ocr(f"Read.Mat{i}Have", r"^\d+$", r, replace=[[r"^(\d+)\s*/\s*(\d+)$", "$1"]])
        ocr(f"Read.Mat{i}Need", r"^\d+$", r, replace=[[r"^(\d+)\s*/\s*(\d+)$", "$2"]])
        add({"name": f"Mat{i}.Short", "recognition": {"type": "AliceCompare", "compare": {
            "left": number("have", f"Read.Mat{i}Have"), "op": "lt", "right": number("need", f"Read.Mat{i}Need")}},
            "action": {"type": "DoNothing"}})
        combo(f"CF.Short{i}", "And", ["Sig.CraftPanel", f"Mat{i}.Short"])
    done("CF.Short", {"type": "Or", "any_of": ["CF.Short1", "CF.Short2"]})
    # Already five (the map's crops disagreed, or are cut at 200/200): nothing
    # to craft, and CraftClose leaves the panel.
    add({"name": "Cf.Five", "recognition": {"type": "AliceCompare", "compare": {
        "left": number("condensed", "Read.CraftCondensed"), "op": "gte", "value": "5"}}, "action": {"type": "DoNothing"}})
    done("CF.Full", {"type": "And", "all_of": ["Sig.CraftPanel", "Cf.Five"]})
    entry("CraftMake", refs("CF.Short", "CF.Full", "CF.Snap", "CF.NoItem"), err)
    readings = [number("condensed", "Read.CraftCondensed"), number("resin", "Read.CraftResin"), number("count", "Read.CraftCount")]
    add({"name": "CF.Snap", "recognition": {"type": "And", "all_of": ["Sig.CraftPanel", "Read.CraftCount"]},
         "action": {"type": "AliceSnapshot", "snapshot": {"id": "craft_before", "readings": readings}},
         "next": refs("CF.Minus"), "on_error": err, "timeout_ms": 10000, "post_delay_ms": 0, "max_hit": 1})
    # Held plus crafted stops at five, the owner's target. The panel opens on
    # that count itself (3 at 0 held and 192 resin, 2 at 0 held and 168, 2 at
    # 3 held and 192), but + rises past it to what the resin allows, and with
    # 3 held and 3 chosen 合成 did nothing: no receipt, the counts unchanged
    # for 35 s (2026-11-01 03:37). − above the room, + below it; then a fresh
    # snapshot of the final count before 合成.
    count_reads = [text("item", "Lbl.CraftItem"), number("condensed", "Read.CraftCondensed"), number("count", "Read.CraftCount")]
    gated("CF.Minus", {"type": "And", "all_of": ["Sig.CraftPanel", "Read.CraftCount"]},
          {"readings": [*count_reads, text("minus", "Pt.CraftMinus")],
           "when": {"all": [{"roi": "item", "contains": "浓缩树脂"}, by_room(lambda room: {"min": room + 1})]}, "click": "minus"},
          refs("CF.Minus", "CF.Final"), refs("CF.Plus"), post=800, max_hit=5)
    gated("CF.Plus", {"type": "And", "all_of": ["Sig.CraftPanel", "Read.CraftCount"]},
          {"readings": [*count_reads, text("plus", "Pt.CraftPlus")],
           "when": {"all": [{"roi": "item", "contains": "浓缩树脂"}, by_room(lambda room: {"max": room - 1})]}, "click": "plus"},
          refs("CF.Plus", "CF.Final"), refs("CF.Final"), post=800, max_hit=5)
    add({"name": "CF.Final", "recognition": {"type": "And", "all_of": ["Sig.CraftPanel", "Read.CraftCount"]},
         "action": {"type": "AliceSnapshot", "snapshot": {"id": "craft_before", "readings": readings}},
         "next": refs("CF.Go"), "on_error": err, "timeout_ms": 10000, "post_delay_ms": 0, "max_hit": 1})
    gated("CF.Go", {"type": "And", "all_of": ["Sig.CraftPanel", "Lbl.CraftGo"]},
          {"readings": [*count_reads, text("go", "Lbl.CraftGo"), number("resin", "Read.CraftResin")],
           "when": {"all": [{"roi": "item", "contains": "浓缩树脂"}, {"roi": "go", "equals": "合成"}, {"roi": "count", "min": 1}, {"roi": "resin", "min": 40},
                            by_room(lambda room: {"max": room})]},
           "click": "go"},
          refs("CF.Got", "CF.Done", "CF.G.Wait"), err, post=4000, max_hit=1)
    # After 合成: the 获得 receipt over the panel (CF.Got: the panel title
    # still reads through its overlay, so the screen stays craft_panel;
    # 2026-10-30 03:34, closed by CraftClose), the panel again, or the world.
    add({"name": "CF.Got", "recognition": {"type": "And", "all_of": ["Lbl.Obtained2", "Lbl.CraftConfirm"]}, "action": {"type": "DoNothing"}, "post_delay_ms": 0})
    add({"name": "CF.Done", "recognition": scr("receipt", "unknown", "world"), "action": {"type": "DoNothing"}, "post_delay_ms": 0})
    wait("CF.G.Wait", refs("CF.Got", "CF.Done", "CF.G.Wait"), err, 20)
    blocked("CF.Blocked", "unknown_screen", "craft: the 合成 panel with 浓缩树脂 and its count was not reached", [])
    # CraftClose: the 获得 receipt's 确认 (21:36: 浓缩树脂 ×2, resin 167 → 47),
    # then ESC on the panel, ending on the world.
    ocr("Lbl.CraftConfirm", "^确认$", [700, 728, 200, 52])
    ocr("Lbl.Obtained2", "^获得$", [720, 300, 160, 60])
    c_list = refs("CF.Out", "CF.Confirm", "CF.Esc", "CF.C.Wait")
    entry("CraftClose", c_list, err)
    gated("CF.Confirm", {"type": "And", "all_of": ["Lbl.Obtained2", "Lbl.CraftConfirm"]},
          {"readings": [text("got", "Lbl.Obtained2"), text("ok", "Lbl.CraftConfirm")],
           "when": {"all": [{"roi": "got", "equals": "获得"}, {"roi": "ok", "equals": "确认"}]}, "click": "ok"},
          c_list, err, post=2000, max_hit=2)
    gated("CF.Esc", {"type": "And", "all_of": ["Lbl.CraftPanel"]},  # any item selected (2026-10-29: 口袋锚点)
          {"readings": [text("title", "Lbl.CraftPanel")], "when": {"roi": "title", "equals": "合成"}, "key": 27},
          c_list, err, post=2000, max_hit=3)
    done("CF.Out", scr("world"))
    wait("CF.C.Wait", c_list, err, 20)
