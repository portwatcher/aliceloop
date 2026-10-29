"""Stage heal: skip when the party is at full health (any short bar heals,
since 2026-10-28); otherwise M, the statue
icon on the map (TemplateMatch per map tile; a tile with several statues
is refused, the next tile is tried), 七天神像 detail → 传送, then wait on
the landing point and judge the party; the landing point is outside the
statue's healing area, so S (toward the statue behind the camera) one
second at a time, judging after each, three times at most."""

from genshin import KEY_M, KEY_S, KEY_W, add, blocked, combo, done, entry, gated, number, ocr, point, presence, refs, scr, text, wait

# Map tiles right of the notification column, in reading order.
# Overlapping columns (an icon on a tile border matched neither tile:
# 风起地 at x 1100 on 2026-10-29 03:29) and the southern row first: from the
# city and from 星落湖 that picks 风起地, where one second of S from the
# landing point heals (2026-10-28), rather than 星落湖, whose statue stands
# across the water from its landing point (03:02, 03:29, 04:28).
TILES = [[300 + 200 * c, 90 + 385 * r, 400, 385] for r in (1, 0) for c in range(5)]


def build():
    for i, t in enumerate(TILES):
        add({"name": f"Statue.Tile{i}", "recognition": {"type": "TemplateMatch", "roi": t,
             "image": {"templates": ["map_statue.png"], "threshold": [0.85], "method": 5}}, "action": {"type": "DoNothing"}})
    # Near a statue already (its icon on the minimap, 2026-10-29 03:35: the
    # map opened centred on the player standing beside 星落湖's statue, whose
    # icon then sits under the player marker and matches no tile), walk to it
    # by the minimap before any teleport; a map without a statue tile is
    # closed again.
    # The teleport first (its landing point and one S step healed on
    # 2026-10-28), the minimap walk after it.
    # The statue panel names its place (蒙德 苍风高地, 蒙德 风起地). 风起地's
    # landing point heals; 苍风高地's did not (2026-10-30 03:35: five seconds
    # and three S steps on it, 8099/16902 unchanged), nor 星落湖's. So the
    # panel of any other statue is closed (a few times) and the next tile is
    # tried; only when those closes are used up does any statue do.
    # Two rounds over the tiles: the first closes every statue but 风起地;
    # once its picks are used up, the second round's picks lead to a list
    # without HL.Elsewhere, so the first statue they open is taken (from the
    # domain on 2026-10-30 03:56 the map showed no 风起地 and the first round
    # closed every panel; yesterday 04:39 that statue healed on landing).
    picks = [f"HL.Pick{i}" for i in range(len(TILES))]
    again = [f"HL.Again{i}" for i in range(len(TILES))]
    walk = ["HL.Near", "HL.Walk", "HL.TurnRightBig", "HL.TurnLeftBig", "HL.TurnRight", "HL.TurnLeft", "HL.Wake", "HL.Wait"]
    lst = refs("HL.Done", "HL.TeleportWindrise", "HL.Elsewhere", "HL.Teleport", *picks, *again, "HL.MapClose", "HL.OpenMap", *walk)
    lst2 = refs("HL.Done", "HL.Teleport", *again, "HL.MapClose", "HL.OpenMap", *walk)
    # After the teleport: wait on the landing point, then step out and back.
    after = refs("HL.Done", "HL.Settle", "HL.StepIn", "HL.Near", "HL.Walk", "HL.TurnRightBig", "HL.TurnLeftBig", "HL.TurnRight", "HL.TurnLeft", "HL.StepBack", "HL.StepLeft", "HL.StepRight", "HL.OpenMap", "HL.Wake", "HL.B.Wait")  # a walk that never healed teleports after all (04:22: four strides beside 星落湖, still hurt)
    err = refs("HL.Blocked")
    entry("Heal", lst, err)
    # Done: the party is at full health (Party.Healthy). The owner's rule of
    # 2026-10-27 sent the party to a statue only for a fallen character
    # (bars at 70-96 % had detoured into a lake); on 2026-10-28 HP proved to
    # carry over between challenges, and the IV fight was won every time it
    # began at full health (02:37, 03:06) and lost every time it began hurt
    # (02:56 with 桑多涅 red, 03:42 with her at 70 %: 奥黛塔 went red within
    # 20 s and the red-health exit left), so any short bar heals now (confirmed
    # by the owner on 2026-10-28).
    add({"name": "HL.Done", "recognition": {"type": "And", "all_of": ["Sig.World", "Party.Healthy"]},
         "action": {"type": "AliceSnapshot", "snapshot": {"id": "healthy", "readings": [
             {"name": "hp", "node": "Read.HpCur", "kind": "number"}, {"name": "max", "node": "Read.HpMax", "kind": "number"}]}},
         "post_delay_ms": 0})
    world = {"roi": "party", "not_empty": True}
    gated("HL.OpenMap", scr("world"), {"readings": [text("party", "Read.Party")], "when": world, "key": KEY_M},
          lst, err, post=2500, max_hit=1)
    gated("HL.MapClose", scr("map"), {"readings": [text("resin", "Lbl.MapResin")], "when": {"roi": "resin", "contains": "/"}, "key": 27},
          lst, err, post=1500, max_hit=2)
    for i in range(len(TILES)):
        for name, nxt in ((f"HL.Pick{i}", lst), (f"HL.Again{i}", lst2)):
            gated(name, {"type": "And", "all_of": ["Sig.Map", f"Statue.Tile{i}"]},
                  {"readings": [text("resin", "Lbl.MapResin"), presence("statue", f"Statue.Tile{i}")],
                   "when": {"all": [{"roi": "resin", "contains": "/"}, {"roi": "statue", "not_empty": True}]}, "click": "statue"},
                  nxt, err, post=2000, max_hit=1)
    ocr("Lbl.StatuePlace", "风起地", [1225, 80, 300, 40])
    point("Pt.StatueClose", 1562, 30)
    gated("HL.TeleportWindrise", {"type": "And", "all_of": ["Sig.MapStatue", "Lbl.StatuePlace"]},
          {"readings": [text("title", "Lbl.StatueTitle"), text("place", "Lbl.StatuePlace"), text("go", "Lbl.Teleport")],
           "when": {"all": [{"roi": "title", "contains": "七天神像"}, {"roi": "place", "contains": "风起地"}, {"roi": "go", "equals": "传送"}]}, "click": "go"},
          after, err, post=8000, max_hit=2)
    gated("HL.Elsewhere", scr("map_statue"),
          {"readings": [text("title", "Lbl.StatueTitle"), presence("x", "Pt.StatueClose")],
           "when": {"all": [{"roi": "title", "contains": "七天神像"}, {"roi": "x", "not_empty": True}]}, "click": "x"},
          lst, err, post=1500, max_hit=6)
    gated("HL.Teleport", scr("map_statue"),
          {"readings": [text("title", "Lbl.StatueTitle"), text("go", "Lbl.Teleport")],
           "when": {"all": [{"roi": "title", "contains": "七天神像"}, {"roi": "go", "equals": "传送"}]}, "click": "go"},
          after, err, post=8000, max_hit=2)  # a first 传送 click went unanswered on 2026-10-27; the panel stays, so click once more
    # On the landing point: let the statue act for five seconds (once).
    add({"name": "HL.Settle", "recognition": scr("world"), "action": {"type": "DoNothing"},
         "next": after, "on_error": err, "timeout_ms": 30000, "pre_delay_ms": 0, "post_delay_ms": 5000, "max_hit": 1})
    # The landing point is a few metres in front of the statue, outside its
    # healing area (2026-10-27 at 风起地: five seconds there, and W/S out and
    # back, did not heal); one second of S toward the statue behind the
    # camera revived slots 1 and 4 and filled every bar.
    gated("HL.StepIn", scr("world"), {"readings": [text("party", "Read.Party")], "when": world, "key": KEY_S, "hold_ms": 1000},
          refs("HL.Settle2"), err, post=500, max_hit=3)
    # Walk to the statue by the minimap (2026-10-29 03:35): its icon on the
    # minimap (image/minimap_statue.png: the statue's pin icon, 18x24, cropped
    # at 苍风高地 on 2026-10-30 03:38; the earlier crop from 星落湖's landing
    # frame was the tracked quest's diamond marker on the minimap's rim, so
    # the distance never changed) and the player arrow at the minimap's
    # centre give the bearing;
    # AliceBearing's signed turn against the arrow's heading drives the
    # camera (as BenchWalk does), a W nudge puts the arrow on the camera,
    # and facing within 15° the party walks W one second at a time, judged
    # after each. Without the icon in view, the fixed steps below remain.
    add({"name": "Mini.Statue", "recognition": {"type": "TemplateMatch", "roi": [40, 20, 200, 170],
         "image": {"templates": ["minimap_statue.png"], "threshold": [0.75], "method": 5}}, "action": {"type": "DoNothing"}})
    add({"name": "Mini.Player", "recognition": {"type": "DirectHit", "roi": [134, 98, 12, 12]}, "action": {"type": "DoNothing"}})
    add({"name": "Mini.Turn", "recognition": {"type": "AliceBearing", "bearing": {
        "from": "Mini.Player", "to": "Mini.Statue", "facing": "Read.HeadingCity", "output": "turn"}}, "action": {"type": "DoNothing"}})
    # Beside the statue the bearing swings with every step (04:07: turns of
    # -77 and +100 in turn), so within 12 minimap pixels the walk stops and
    # the party waits for the statue to act, three seconds at a time.
    add({"name": "Mini.Dist", "recognition": {"type": "AliceBearing", "bearing": {
        "from": "Mini.Player", "to": "Mini.Statue", "output": "distance"}}, "action": {"type": "DoNothing"}})
    add({"name": "Mini.Near", "recognition": {"type": "AliceCompare", "compare": {"left": number("dist", "Mini.Dist"), "op": "lt", "value": "12"}},
         "action": {"type": "DoNothing"}})
    add({"name": "HL.Near", "recognition": {"type": "And", "all_of": ["Sig.World", "Mini.Near"]}, "action": {"type": "DoNothing"},
         "next": after, "on_error": err, "timeout_ms": 30000, "pre_delay_ms": 0, "post_delay_ms": 3000, "max_hit": 6})
    for name, op, value in (("St.Right", "gt", "15"), ("St.Left", "lt", "-15"), ("St.NotLeft", "gte", "-15"), ("St.NotRight", "lte", "15"),
                            ("St.RightBig", "gt", "45"), ("St.LeftBig", "lt", "-45")):
        add({"name": name, "recognition": {"type": "AliceCompare", "compare": {"left": number("turn", "Mini.Turn"), "op": op, "value": value}},
             "action": {"type": "DoNothing"}})
    combo("St.Facing", "And", ["St.NotLeft", "St.NotRight"])
    head = {"readings": [text("party", "Read.Party"), number("turn", "Mini.Turn")]}
    # A 60 px move turns about 5° (04:11: 86, 81, 76, 71), too slow for a
    # statue behind the party before the HUD fades: beyond 45° the move is
    # 200 px, within it 60 px.
    # The big node is recognized by its own band (04:16: recognized on
    # St.Right at 24°, its guard false, forty refusals before the small turn).
    for name, op, lo, hi, dx in (("HL.TurnRightBig", "St.RightBig", 46, 180, 200), ("HL.TurnRight", "St.Right", 16, 45, 60),
                                 ("HL.TurnLeftBig", "St.LeftBig", -180, -46, -200), ("HL.TurnLeft", "St.Left", -45, -16, -60)):
        gated(name, {"type": "And", "all_of": ["Sig.World", op]},
              dict(head, when={"all": [world, {"roi": "turn", "min": lo, "max": hi}]}, move={"dx": dx, "dy": 0}),
              refs("HL.Nudge"), after, post=150, max_hit=40, timeout=20000, pre=0, rate=0)
    gated("HL.Nudge", scr("world"), {"readings": [text("party", "Read.Party")], "when": world, "key": KEY_W, "hold_ms": 150},
          after, after, post=150, max_hit=80, timeout=20000, pre=0, rate=0)
    gated("HL.Walk", {"type": "And", "all_of": ["Sig.World", "St.Facing"]},
          dict(head, when={"all": [world, {"roi": "turn", "min": -15, "max": 15}]}, key=KEY_W, hold_ms=1000),
          refs("HL.Settle2"), after, post=300, max_hit=10)
    # The statue is not always behind the camera: at 星落湖 (2026-10-29 03:02,
    # picked from Mondstadt's map) three S steps swam into the lake and
    # nothing healed. After S, a bounded search of the other directions,
    # each step judged: W (back out of the water and past the landing point),
    # then A, then D, one second at a time.
    for name, key, hits in (("HL.StepBack", KEY_W, 4), ("HL.StepLeft", 65, 3), ("HL.StepRight", 68, 6)):
        gated(name, scr("world"), {"readings": [text("party", "Read.Party")], "when": world, "key": key, "hold_ms": 1000},
              refs("HL.Settle2"), err, post=500, max_hit=hits)
    add({"name": "HL.Settle2", "recognition": scr("world"), "action": {"type": "DoNothing"},
         "next": after, "on_error": err, "timeout_ms": 30000, "pre_delay_ms": 0, "post_delay_ms": 3000, "max_hit": 20})
    # The party column and the skill icons fade while the party only walks
    # (2026-10-29: boxes 255 → 232 → 192 → 143 between 03:29 and 04:18, the
    # chat key cap unchanged), until the slot boxes no longer read lit and
    # the world is unknown. A faded world (names and the chat hint without
    # lit boxes) gets one normal attack, which brings the HUD back.
    combo("Sig.WorldFaded", "And", ["Read.Party", "Lbl.Enter"])
    gated("HL.Wake", {"type": "And", "all_of": ["Sig.WorldFaded"]},
          {"readings": [text("party", "Read.Party")], "when": world, "key": 1},
          lst, err, post=2500, max_hit=10)
    wait("HL.Wait", lst, err, 40)
    wait("HL.B.Wait", after, err, 40)
    # Step probes: one guarded finite hold on the world, three seconds of
    # settling, a snapshot (frame) and the end: observation of one step.
    for key_name, code in (("S", KEY_S), ("W", KEY_W), ("A", 65), ("D", 68)):
        gated(f"Step{key_name}", scr("world"), {"readings": [text("party", "Read.Party")], "when": world, "key": code, "hold_ms": 1000},
              refs(f"Step{key_name}.Seen"), refs("HL.Blocked"), post=3000, max_hit=1)
        add({"name": f"Step{key_name}.Seen", "recognition": scr("world"), "action": {"type": "AliceSnapshot", "snapshot": {
            "id": "step", "readings": [{"name": "hp", "node": "Read.HpCur", "kind": "number"}]}},
            "next": refs("PartyProbe.Healthy", "PartyProbe.Hurt"), "timeout_ms": 20000, "post_delay_ms": 0})
    # DropWall: X lets go of a wall the character is climbing (2026-10-27
    # 20:52, a house wall in Mondstadt); ungated, since the climbing HUD
    # hides the party names, then a snapshot of the frame.
    add({"name": "DropWall", "recognition": {"type": "DirectHit"}, "action": {"type": "ClickKey", "keys": [88]},
         "next": refs("DropWall.Seen"), "on_error": refs("HL.Blocked"), "pre_delay_ms": 0, "post_delay_ms": 2500, "timeout_ms": 10000, "max_hit": 1})
    add({"name": "DropWall.Seen", "recognition": {"type": "DirectHit"}, "action": {"type": "AliceSnapshot", "snapshot": {
        "id": "drop", "readings": [{"name": "hp", "node": "Read.HpCur", "kind": "number"}]}}, "on_error": refs("DropWall.Any"), "timeout_ms": 10000, "post_delay_ms": 0})
    add({"name": "DropWall.Any", "recognition": {"type": "DirectHit"}, "action": {"type": "DoNothing"}, "post_delay_ms": 0})
    # PartyProbe: no input; snapshot the active HP on the world and end on
    # Healthy or Hurt (which one is in the task detail).
    add({"name": "PartyProbe", "recognition": scr("world"), "action": {"type": "AliceSnapshot", "snapshot": {"id": "probe", "readings": [
        {"name": "hp", "node": "Read.HpCur", "kind": "number"}, {"name": "max", "node": "Read.HpMax", "kind": "number"}]}},
        "next": refs("PartyProbe.Healthy", "PartyProbe.Hurt"), "timeout_ms": 20000, "post_delay_ms": 0})
    done("PartyProbe.Healthy", {"type": "And", "all_of": ["Sig.World", "Party.Alive"]})
    done("PartyProbe.Hurt", {"type": "DirectHit"})
    blocked("HL.Blocked", "unknown_screen", "heal: no step matched (party still hurt after the statue, or an unfamiliar screen)", lst)
