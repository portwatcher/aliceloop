"""Stage expeditions (探索派遣). The handbook has no expedition tab; the map's
left notification column lists 探索派遣奖励 (2026-10-27). `Expedition`: M,
tap that entry, and stop on the screen it opens (observation)."""

from genshin import KEY_M, add, blocked, entry, gated, ocr, refs, scr, text, wait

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
    # reward first and stops without one (2026-10-27 20:44).
    tm = refs("GD.ToCity", "TM.Tap", "TM.OpenMap", "TM.Wait")
    entry("ToMondstadt", tm, err)
    # Its own M step: EX.OpenMap's list ends on the detail (21:24).
    gated("TM.OpenMap", scr("world"), {"readings": [text("party", "Read.Party")], "when": WORLD, "key": KEY_M},
          tm, err, post=2500, max_hit=1)
    gated("TM.Tap", {"type": "And", "all_of": ["Sig.Map", "Read.ExpeditionEntry"]},
          {"readings": [text("resin", "Lbl.MapResin"), text("entry", "Read.ExpeditionEntry")],
           "when": {"all": [{"roi": "resin", "contains": "/"}, {"roi": "entry", "equals": "探索派遣奖励"}]}, "click": "entry"},
          tm, err, post=2500, max_hit=1)
    wait("TM.Wait", tm, err, 20)
