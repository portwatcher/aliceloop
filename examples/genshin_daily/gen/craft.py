"""Stage craft (浓缩树脂): the map's top bar shows the condensed resin count
left of the original resin ("5" and "92/200" on 2026-10-26). With five
(the owner's target) the stage is skipped on that evidence and the map is
closed. Below five the crafting bench in Mondstadt is needed, and the walk
from a waypoint to the bench is not built on the pipeline path (the former YAML
map navigation reached it in three repair rounds; AliceNavigate's
map_marker/map_poi are not implemented): the run stops at the map with the
counts recorded, before any spend."""

from genshin import ESC, KEY_M, add, blocked, done, entry, gated, number, ocr, point, refs, scr, text, wait

WORLD = {"roi": "party", "not_empty": True}


def build():
    # The bar is right-aligned: the count moves with the resin ratio's width
    # (x 957 at "92/200", 941 at "200/200"). Both crops span the count and
    # the ratio; only a whole-digit line ("5") passes the pattern.
    for name, r in (("Read.MapCondensed", [900, 15, 250, 50]), ("Read.MapCondensed2", [895, 12, 260, 56])):
        ocr(name, r"^\d+$", r)
    ocr("Read.MapResin", r"^\d+$", [1030, 18, 140, 44], replace=[[r"^(\d+)/\d+.*$", "$1"]])
    add({"name": "Cr.Agree", "recognition": {"type": "AliceCompare", "compare": {
        "left": number("condensed", "Read.MapCondensed"), "op": "eq", "right": number("condensed2", "Read.MapCondensed2")}},
        "action": {"type": "DoNothing"}})
    add({"name": "Cr.Full", "recognition": {"type": "AliceCompare", "compare": {
        "left": number("condensed", "Read.MapCondensed"), "op": "gte", "value": "5"}}, "action": {"type": "DoNothing"}})
    readings = [number("condensed", "Read.MapCondensed"), number("resin", "Read.MapResin")]
    lst, err = refs("CR.Skip", "CR.Below", "CR.OpenMap", "CR.Wait"), refs("CR.Blocked")
    entry("Craft", lst, err)
    gated("CR.OpenMap", scr("world"), {"readings": [text("party", "Read.Party")], "when": WORLD, "key": KEY_M},
          lst, err, post=2500, max_hit=1)
    add({"name": "CR.Skip", "recognition": {"type": "And", "all_of": ["Sig.Map", "Cr.Agree", "Cr.Full"]},
         "action": {"type": "AliceSnapshot", "snapshot": {"id": "craft_skip", "readings": readings}},
         "next": refs("CR.CloseMap"), "on_error": err, "timeout_ms": 10000, "post_delay_ms": 0, "max_hit": 1})
    gated("CR.CloseMap", scr("map"), {"readings": [text("resin", "Lbl.MapResin")], "when": {"roi": "resin", "contains": "/"}, "key": ESC},
          refs("CR.Closed", "CR.C.Wait"), err, post=1500, max_hit=1)
    done("CR.Closed", scr("world"))
    wait("CR.C.Wait", refs("CR.Closed", "CR.C.Wait"), err, 20)
    # Below five: record the counts, then stop (bench walk not built).
    add({"name": "CR.Below", "recognition": {"type": "And", "all_of": ["Sig.Map", "Cr.Agree"]},
         "action": {"type": "AliceSnapshot", "snapshot": {"id": "craft_below", "readings": readings}},
         "next": refs("CR.NoBench"), "on_error": err, "timeout_ms": 10000, "post_delay_ms": 0, "max_hit": 1})
    blocked("CR.NoBench", "engine_gap", "craft: condensed resin below five; the walk to the crafting bench is not built", [])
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
    # CloseMap: ESC on an open map (a probe or a stopped run left it open).
    entry("CloseMap", refs("MX.Closed", "MX.Esc", "MX.Wait"), refs("MP.Blocked"))
    gated("MX.Esc", scr("map"), {"readings": [text("resin", "Lbl.MapResin")], "when": {"roi": "resin", "contains": "/"}, "key": ESC},
          refs("MX.Closed", "MX.Wait"), refs("MP.Blocked"), post=1500, max_hit=2)
    done("MX.Closed", scr("world"))
    wait("MX.Wait", refs("MX.Closed", "MX.Wait"), refs("MP.Blocked"), 20)
    blocked("CR.Blocked", "unknown_screen", "craft: the map with both condensed readings agreeing was not reached", [])
