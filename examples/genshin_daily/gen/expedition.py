"""Stage expeditions (探索派遣). The handbook has no expedition tab; the map's
left notification column lists 探索派遣奖励 (2026-10-27). `Expedition`: M,
tap that entry, and stop on the screen it opens (observation)."""

from genshin import KEY_M, add, blocked, entry, gated, ocr, point, refs, scr, text, wait

WORLD = {"roi": "party", "not_empty": True}


def build():
    ocr("Read.ExpeditionEntry", "^探索派遣奖励$", [55, 120, 260, 260])
    lst, err = refs("EX.Tap", "EX.OpenMap", "EX.Wait"), refs("EX.Blocked")
    entry("Expedition", lst, err)
    gated("EX.OpenMap", scr("world"), {"readings": [text("party", "Read.Party")], "when": WORLD, "key": KEY_M},
          lst, err, post=2500, max_hit=1)
    gated("EX.Tap", {"type": "And", "all_of": ["Sig.Map", "Read.ExpeditionEntry"]},
          {"readings": [text("resin", "Lbl.MapResin"), text("entry", "Read.ExpeditionEntry")],
           "when": {"all": [{"roi": "resin", "contains": "/"}, {"roi": "entry", "equals": "探索派遣奖励"}]}, "click": "entry"},
          refs("EX.Seen", "EX.S.Wait"), err, post=2500, max_hit=1)
    add({"name": "EX.Seen", "recognition": scr("unknown", "map", "map_statue", "map_domain", "guild_map"),
         "action": {"type": "DoNothing"}, "post_delay_ms": 0})
    wait("EX.S.Wait", refs("EX.Seen"), err, 10)
    wait("EX.Wait", lst, err, 20)
    # The entry opens the 冒险家协会 detail, whose list repeats 探索派遣奖励
    # (2026-10-27). ExpeditionRow: tap that row once and stop on what opens.
    ocr("Read.GuildExpedition", "探索派遣奖励", [1205, 285, 380, 50])
    entry("ExpeditionRow", refs("EX.Row"), err)
    gated("EX.Row", scr("guild_map"),
          {"readings": [text("guild", "Lbl.Guild"), text("row", "Read.GuildExpedition")],
           "when": {"all": [{"roi": "guild", "equals": "冒险家协会"}, {"roi": "row", "contains": "探索派遣奖励"}]}, "click": "row"},
          refs("EX.Seen", "EX.S.Wait"), err, post=2500, max_hit=1)
    blocked("EX.Blocked", "unknown_screen", "expedition: the map's 探索派遣奖励 entry was not reached", [])
    # ToMondstadt: the plain teleport to the city through the same detail
    # (M → 探索派遣奖励 → 传送至蒙德城); Guild needs a claimable commission
    # reward first and stops without one (2026-10-27 20:44). Since 7.2 the
    # entry opens the guild of the player's region (至冬堡, 传送至至冬堡 on
    # 2026-11-07 03:04), so ToMondstadt takes the region route below only.
    tm = refs("GD.ToCity", "TM.Teleport", "TM.Choose", "TM.Mond", "TM.Region", "TM.OpenMap", "TM.Wait")  # TM.Pin only after TM.Mond
    entry("ToMondstadt", tm, err)
    # Its own M step: EX.OpenMap's list ends on the detail (21:24).
    gated("TM.OpenMap", scr("world"), {"readings": [text("party", "Read.Party")], "when": WORLD, "key": KEY_M},
          tm, err, post=2500, max_hit=1)
    gated("TM.Tap", {"type": "And", "all_of": ["Sig.Map", "Read.ExpeditionEntry"]},
          {"readings": [text("resin", "Lbl.MapResin"), text("entry", "Read.ExpeditionEntry")],
           "when": {"all": [{"roi": "resin", "contains": "/"}, {"roi": "entry", "equals": "探索派遣奖励"}]}, "click": "entry"},
          tm, err, post=2500, max_hit=1)
    wait("TM.Wait", tm, err, 20)
    # Without the 探索派遣奖励 entry (2026-10-28 03:12: no expedition
    # finished, the map's column listed other notices): the map's region
    # button → 蒙德 centres the city (03:16 frame: 蒙德城 at (766,354), the
    # pin by the main gate at (800,448), the plaza's at (716,457)); the
    # gate's pin is the guild's 传送至蒙德城 landing that BenchWalk starts
    # from (the waypoint obelisk on the left, 2026-10-27 21:26 frame).
    point("Pt.MondGatePin", 800, 448, 16)
    ocr("Read.WaypointTitle", "传送锚点", [1230, 5, 260, 50])
    gated("TM.Region", scr("map"), {"readings": [text("resin", "Lbl.MapResin"), text("region", "Pt.MapRegion")],
          "when": {"roi": "resin", "contains": "/"}, "click": "region"}, tm, err, post=2500, max_hit=1)
    gated("TM.Mond", {"type": "And", "all_of": ["Lbl.RegionPanel", "Read.RegionMond"]},
          {"readings": [text("panel", "Lbl.RegionPanel"), text("mond", "Read.RegionMond")],
           "when": {"all": [{"roi": "panel", "equals": "地图"}, {"roi": "mond", "equals": "蒙德"}]}, "click": "mond"},
          refs("TM.Pin", "TM.Wait"), err, post=3000, max_hit=1)
    gated("TM.Pin", scr("map"), {"readings": [text("resin", "Lbl.MapResin"), text("pin", "Pt.MondGatePin")],
          "when": {"roi": "resin", "contains": "/"}, "click": "pin"}, refs("TM.Teleport", "TM.Choose", "TM.Wait"), err, post=2000, max_hit=1)
    # The gate's pin overlaps the 冒险家协会 icon, so a click opens a
    # chooser (03:18 frame: 传送锚点 at (1150,611), 冒险家协会 below it). In
    # 7.2 the chooser lists seven entries and 传送锚点 heads it at y≈389
    # (2026-11-07 03:18), so the crop spans both positions.
    ocr("Read.PinWaypoint", "^传送锚点$", [1095, 360, 220, 300])
    gated("TM.Choose", {"type": "And", "all_of": ["Sig.Map", "Read.PinWaypoint"]},
          {"readings": [text("resin", "Lbl.MapResin"), text("choice", "Read.PinWaypoint")],
           "when": {"all": [{"roi": "resin", "contains": "/"}, {"roi": "choice", "equals": "传送锚点"}]}, "click": "choice"},
          refs("TM.Teleport", "TM.Wait"), err, post=2000, max_hit=1)
    gated("TM.Teleport", {"type": "And", "all_of": ["Lbl.Teleport", "Read.WaypointTitle"]},
          {"readings": [text("title", "Read.WaypointTitle"), text("go", "Lbl.Teleport")],
           "when": {"all": [{"roi": "title", "contains": "传送锚点"}, {"roi": "go", "equals": "传送"}]}, "click": "go"},
          refs("GD.Arrived", "GD.A.Wait"), err, post=8000, max_hit=2)  # a first 传送 click goes unanswered at times; click once more
    # MapRegionProbe (2026-10-28 03:15: the map's 探索派遣奖励 entry was
    # gone, so ToMondstadt had no way to the city): M, then the region
    # button at the map's bottom-right corner, and stop on what opens.
    point("Pt.MapRegion", 1535, 848, 24)
    rp = refs("RP.Mond", "RP.Click", "RP.Open", "RP.Wait")
    entry("MapRegionProbe", rp, err)
    gated("RP.Open", scr("world"), {"readings": [text("party", "Read.Party")], "when": WORLD, "key": KEY_M}, rp, err, post=2500, max_hit=1)
    gated("RP.Click", scr("map"), {"readings": [text("resin", "Lbl.MapResin"), text("region", "Pt.MapRegion")],
          "when": {"roi": "resin", "contains": "/"}, "click": "region"}, refs("RP.Mond", "RP.Seen"), err, post=2500, max_hit=1)
    # The region list (地图 panel at the right): 蒙德 first. Since 7.2 two
    # lines (每日委托, 游逸旅闻) sit above the grid and push 蒙德 down to y≈181
    # (2026-11-07 03:12 frame); once the day's commissions are done the
    # 每日委托 line goes and 蒙德 sits at y≈150 (2026-11-15 05:53, after
    # Commission), so the crop spans both.
    ocr("Lbl.RegionPanel", "^地图$", [1080, 10, 120, 44])
    ocr("Read.RegionMond", "^蒙德$", [1090, 105, 240, 115])
    gated("RP.Mond", {"type": "And", "all_of": ["Lbl.RegionPanel", "Read.RegionMond"]},
          {"readings": [text("panel", "Lbl.RegionPanel"), text("mond", "Read.RegionMond")],
           "when": {"all": [{"roi": "panel", "equals": "地图"}, {"roi": "mond", "equals": "蒙德"}]}, "click": "mond"},
          refs("RP.Seen"), err, post=3000, max_hit=1)
    add({"name": "RP.Seen", "recognition": scr("unknown", "map", "map_statue", "map_domain", "guild_map"),
         "action": {"type": "DoNothing"}, "post_delay_ms": 0})
    wait("RP.Wait", rp, err, 20)
