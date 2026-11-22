"""Stage craft (浓缩树脂): the map's top bar shows the condensed resin count
left of the original resin ("5" and "92/200" on 2026-10-26). `Craft` opens
the map, records both counts and ends there with the map open, whatever
they are. The manifest's bench chain (ToMondstadt → BenchWalk → CraftOpen →
CraftMake → CraftClose) carries skip_when `Cr.NoCraft`: on that open map, five
or more condensed (the owner's target) or less than the 60 original resin
one craft takes skip the whole chain, the map staying open for `CloseMap`.
Below five with the resin for a craft, the chain teleports and crafts."""

from genshin import ESC, KEY_M, add, blocked, combo, done, entry, gated, number, ocr, point, refs, scr, text, wait

WORLD = {"roi": "party", "not_empty": True}


def build():
    # The bar is right-aligned: the count moves with the resin ratio's width
    # (x 957 at "92/200", 941 at "200/200"). Both crops span the count and
    # the ratio; only a whole-digit line ("5") passes the pattern.
    # The second crop is recognition-only over the count's own cell: a lone
    # "0" (12 px, 2026-10-29 02:37, box [953,33,12,12]) is not detected as
    # text inside the wide crop, which read "" and never agreed.
    # The wide crop missed a lone "1" altogether (03:55) as it had a lone
    # "0" (02:37): both crops are medium crops around the count that
    # exclude the ratio, differently offset, with the icon that joins the
    # digit ("?2" at 03:27, "01" at 03:55) stripped and leading zeros dropped.
    digits = [[r"[^0-9]", ""], [r"^0+(\d)", "$1"]]
    # Crop 1 is recognition-only over the count's cell right of the icon
    # (the count sits at x 959-975 below 100 resin and 953-965 below 200;
    # at 200/200 it moves to 941 and is cut, which only sends the day to the
    # bench where the panel reads the count itself); a wide or medium crop
    # with detection read "OU" for a lone 1 (03:58).
    ocr("Read.MapCondensed", r"^\d+$", [952, 24, 36, 32], only_rec=True, replace=digits)
    # Recognition-only over [934,24,40,30] read the icon's edge as a digit
    # ("52" for 2 at x 959, 2026-10-29 03:09); the count's x moves with the
    # ratio's width (941 at 200/200, 959 at 48/200), so the second crop is a
    # medium detection crop that excludes the ratio.
    ocr("Read.MapCondensed2", r"^\d+$", [925, 20, 85, 40], replace=digits)
    # With a two-digit resin the number sits further right and the resin icon
    # enters the crop as a character ("城13/200+", 2026-10-30 03:46): leading
    # non-digits are dropped before the slash split.
    ocr("Read.MapResin", r"^\d+$", [1030, 18, 140, 44], replace=[[r"^\D*(\d+)/\d+.*$", "$1"]])
    add({"name": "Cr.Agree", "recognition": {"type": "AliceCompare", "compare": {
        "left": number("condensed", "Read.MapCondensed"), "op": "eq", "right": number("condensed2", "Read.MapCondensed2")}},
        "action": {"type": "DoNothing"}})
    add({"name": "Cr.Full", "recognition": {"type": "AliceCompare", "compare": {
        "left": number("condensed", "Read.MapCondensed"), "op": "gte", "value": "5"}}, "action": {"type": "DoNothing"}})
    # The map's count is advisory (the ≥5 skip); spending is verified on the
    # panel, so Craft records the resin and ends on the map even when the
    # count's crops disagree (2026-10-29: four runs stopped here on a lone
    # 0, 1 or 2).
    readings = [number("resin", "Read.MapResin")]
    # The manifest's craft condition (skip_when of the bench chain): the map
    # open with both condensed crops agreeing on five or more, or the
    # original resin below one craft's 40.
    # One condensed resin costs 60 original resin and one 晶核 (the panel's
    # 合成材料 read 168/60 and 119/1 on 2026-10-29 03:00), not 40.
    add({"name": "Cr.ResinLow", "recognition": {"type": "AliceCompare", "compare": {
        "left": number("resin", "Read.MapResin"), "op": "lt", "value": "60"}}, "action": {"type": "DoNothing"}})
    combo("Cr.Enough", "And", ["Sig.Map", "Cr.Agree", "Cr.Full"])
    # At 200/200 the count sits at x 941 and crop 1 cuts it: five condensed
    # read as nothing, the day went to the bench and the panel's count did
    # not read either (2026-11-23 05:40, two optional failures and three
    # minutes for a craft the cap of 5 forbids). A third recognition-only
    # crop on that position, agreeing with the detection crop, skips too.
    ocr("Read.MapCondensedAt200", r"^\d+$", [940, 24, 32, 32], only_rec=True, replace=digits)
    add({"name": "Cr.AgreeAt200", "recognition": {"type": "AliceCompare", "compare": {
        "left": number("condensed", "Read.MapCondensedAt200"), "op": "eq", "right": number("condensed2", "Read.MapCondensed2")}},
        "action": {"type": "DoNothing"}})
    add({"name": "Cr.FullAt200", "recognition": {"type": "AliceCompare", "compare": {
        "left": number("condensed", "Read.MapCondensedAt200"), "op": "gte", "value": "5"}}, "action": {"type": "DoNothing"}})
    combo("Cr.EnoughAt200", "And", ["Sig.Map", "Cr.AgreeAt200", "Cr.FullAt200"])
    combo("Cr.CannotCraft", "And", ["Sig.Map", "Read.MapResin", "Cr.ResinLow"])
    combo("Cr.NoCraft", "Or", ["Cr.Enough", "Cr.EnoughAt200", "Cr.CannotCraft"])
    lst, err = refs("CR.Read", "CR.OpenMap", "CR.Wait"), refs("CR.Blocked")
    entry("Craft", lst, err)
    gated("CR.OpenMap", scr("world"), {"readings": [text("party", "Read.Party")], "when": WORLD, "key": KEY_M},
          lst, err, post=2500, max_hit=1)
    # Both counts recorded on the map, which stays open: the manifest's
    # skip_when reads it before each bench entry, and CloseMap closes it.
    add({"name": "CR.Read", "recognition": {"type": "And", "all_of": ["Sig.Map", "Read.MapResin"]},
         "action": {"type": "AliceSnapshot", "snapshot": {"id": "craft", "readings": readings}},
         "on_error": err, "timeout_ms": 10000, "post_delay_ms": 0, "max_hit": 1})
    wait("CR.Wait", lst, err, 20)
    # MapProbe: M, then record both counts on the map and end there.
    m_list, m_err = refs("MP.Seen", "MP.Open", "MP.Wait"), refs("MP.Blocked")
    entry("MapProbe", m_list, m_err)
    gated("MP.Open", scr("world"), {"readings": [text("party", "Read.Party")], "when": WORLD, "key": KEY_M},
          m_list, m_err, post=2500, max_hit=1)
    add({"name": "MP.Seen", "recognition": {"type": "And", "all_of": ["Sig.Map"]},
         "action": {"type": "AliceSnapshot", "snapshot": {"id": "map", "readings": readings}}, "post_delay_ms": 0})
    wait("MP.Wait", m_list, m_err, 20)
    blocked("MP.Blocked", "unknown_screen", "map probe: the map was not reached", [])
    # MapZoomIn: the map's + button (left edge, 2026-10-27 frame) four
    # times, then a snapshot: the default zoom draws the city 100 px wide,
    # too coarse to steer between houses.
    point("Pt.MapZoomIn", 40, 370)
    z_list = refs("MZ.Seen", "MZ.Plus", "MZ.Open", "MZ.Wait")
    entry("MapZoomIn", z_list, refs("MP.Blocked"))
    gated("MZ.Open", scr("world"), {"readings": [text("party", "Read.Party")], "when": WORLD, "key": KEY_M},
          z_list, refs("MP.Blocked"), post=2500, max_hit=1)
    gated("MZ.Plus", scr("map"), {"readings": [text("resin", "Lbl.MapResin"), text("plus", "Pt.MapZoomIn")],
          "when": {"roi": "resin", "contains": "/"}, "click": "plus"}, refs("MZ.Plus", "MZ.Seen"), refs("MZ.Seen"), post=700, max_hit=4)
    add({"name": "MZ.Seen", "recognition": scr("map"), "action": {"type": "AliceSnapshot", "snapshot": {"id": "map_zoomed", "readings": readings}},
         "post_delay_ms": 0})
    wait("MZ.Wait", z_list, refs("MP.Blocked"), 20)
    # CloseMap: ESC on an open map (a probe or a stopped run left it open),
    # first on a 冒险家协会 detail or the 地图 region list that covers the
    # map's resin bar (2026-11-07 03:05 and 03:12, left by a failed
    # ToMondstadt).
    mx = refs("MX.Closed", "MX.EscGuild", "MX.EscRegion", "MX.Esc", "MX.Wait")
    entry("CloseMap", mx, refs("MP.Blocked"))
    gated("MX.EscRegion", {"type": "And", "all_of": ["Lbl.RegionPanel"]},
          {"readings": [text("panel", "Lbl.RegionPanel")], "when": {"roi": "panel", "equals": "地图"}, "key": ESC},
          mx, refs("MP.Blocked"), post=1500, max_hit=2)
    gated("MX.EscGuild", {"type": "And", "all_of": ["Sig.AnyGuild"]},
          {"readings": [text("guild", "Lbl.Guild")], "when": {"roi": "guild", "equals": "冒险家协会"}, "key": ESC},
          mx, refs("MP.Blocked"), post=1500, max_hit=2)
    # A pin's chooser leaves the resin bar visible, so the first ESC can
    # close only the chooser (03:21): ESC again while the map stays.
    gated("MX.Esc", scr("map"), {"readings": [text("resin", "Lbl.MapResin")], "when": {"roi": "resin", "contains": "/"}, "key": ESC},
          mx, refs("MP.Blocked"), post=1500, max_hit=3)
    done("MX.Closed", scr("world"))
    wait("MX.Wait", mx, refs("MP.Blocked"), 20)
    blocked("CR.Blocked", "unknown_screen", "craft: the map with both condensed readings agreeing was not reached", [])
