"""Stages 4–5 prerequisites (the handbook's 委托 page, F1):

- `Commission`: read 每日委托奖励 x/4 and 原粹树脂消耗 a/b (each read by two
  crops that must agree); skip on an observed 4/4. Otherwise, while the
  right end of the 历练点阶段奖励 row shows its red gift, tap the gift once
  (spends 长效历练点; it claimed 0/4 → 4/4 in one tap on 2026-10-26), close
  the 获得 receipt by its 点击空白区域继续 text, and finish on an observed
  4/4 or on the page without a red gift. Every 30 resin spent opens one
  reward, so a day that could spend only part of its allowance still
  claims what is open (60/120 with two rewards open on 2026-11-22, the
  domain claim refused by a full artifact bag and the condensed resin at
  its cap of 5: until then the tap waited for a = b and those two rewards
  stayed unclaimed).
- `Guild`: 领取奖励 on that page opens the 冒险家协会 detail on the map, whose
  pending list names both 每日委托奖励 and 探索派遣奖励 (expeditions are
  claimed at Katheryne in this client: the handbook has no 探索派遣 tab);
  传送至蒙德城, then stop in the city. The walk from the landing point to
  Katheryne is not built: no frame of that walk exists yet.
"""

from genshin import (ESC, F1, add, blocked, color, combo, done, entry, gated, number, ocr, point, presence, refs, scr, screen, text,
                     wait)

WORLD = {"roi": "party", "not_empty": True}


def screens():
    for name, label in (("Seen", "^见闻$"), ("Domains", "^秘境$"), ("Bosses", "^讨伐$")):
        ocr(f"Lbl.Book{name}", label, [195, 170, 110, 470])
    ocr("Lbl.DailyReward", "^每日委托奖励$", [320, 280, 180, 40])
    ocr("Lbl.ResinSpent", "^原粹树脂消耗$", [320, 325, 180, 40])
    combo("Sig.Commission", "And", ["Lbl.BookSeen", "Lbl.BookDomains", "Lbl.DailyReward", "Lbl.ResinSpent"])
    screen("handbook_commission", "Sig.Commission")
    # 229 (commission), 268 (welkin moon); its sparkle read as "、 获得" (two
    # marks) on the guild receipt of 2026-11-20 and the guard refused it.
    ocr("Lbl.Obtained", r"^\W*获得$", [650, 180, 300, 160])
    ocr("Lbl.ClickBlank", "点击空白区域继续", [550, 560, 500, 260])  # 608 or 769
    combo("Sig.Receipt", "And", ["Lbl.Obtained", "Lbl.ClickBlank"]); screen("receipt", "Sig.Receipt")
    ocr("Lbl.Guild", "^冒险家协会$", [1195, 5, 220, 46])
    ocr("Lbl.ToCity", "^传送至蒙德城$", [1300, 812, 220, 50])
    # Any city's guild detail (传送至至冬堡 on 2026-11-07): CloseMap closes it.
    ocr("Lbl.ToAnyCity", "^传送至.+$", [1300, 812, 220, 50])
    combo("Sig.AnyGuild", "And", ["Lbl.Guild", "Lbl.ToAnyCity"])
    combo("Sig.GuildMap", "And", ["Lbl.Guild", "Lbl.ToCity"]); screen("guild_map", "Sig.GuildMap")
    # Any other handbook tab: the left column without the commission page.
    ocr("Lbl.BookCommissionTab", "^委托$", [200, 255, 110, 40])


def build():
    ratio = r"^(\d+)\s*/\s*(\d+)$"
    for name, r in (("Read.Daily", [545, 282, 75, 36]), ("Read.Daily2", [535, 278, 95, 44])):
        ocr(name, r"^\d+$", r, replace=[[ratio, "$1"]])
    for name, r in (("Read.Spent", [525, 326, 110, 36]), ("Read.Spent2", [515, 322, 130, 44])):
        ocr(name, r"^\d+$", r, replace=[[ratio, "$1"]])
    ocr("Read.SpentMax", r"^\d+$", [525, 326, 110, 36], replace=[[ratio, "$2"]])
    ocr("Read.Points", r"[\d.]+", [700, 676, 140, 40], replace=[[r"^\D*([\d.]+)$", "$1"]])
    color("Gift.Claimable", [1268, 605, 44, 44], [150, 60, 40], [200, 110, 90], 600)
    point("Pt.Gift", 1290, 627)
    for name, left, right in (("Cm.DailyAgree", "Read.Daily", "Read.Daily2"), ("Cm.SpentAgree", "Read.Spent", "Read.Spent2")):
        add({"name": name, "recognition": {"type": "AliceCompare", "compare": {
            "left": number("a", left), "op": "eq", "right": number("b", right)}}, "action": {"type": "DoNothing"}})
    add({"name": "Cm.All4", "recognition": {"type": "AliceCompare", "compare": {
        "left": number("daily", "Read.Daily"), "op": "eq", "value": "4"}}, "action": {"type": "DoNothing"}})
    combo("Cm.Done", "And", ["Sig.Commission", "Cm.DailyAgree", "Cm.All4"])
    readings = [number("daily", "Read.Daily"), number("spent", "Read.Spent"), number("spent_max", "Read.SpentMax")]

    # After the 04:00 (server) reset the page reads 0/4 with nothing to
    # claim: the commission page without a claimable gift ends the entry.
    lst = refs("CM.Done", "CM.Snap", "CM.NoGift", "CM.Close", "CM.Tab", "CM.Open", "CM.Wait")
    err = refs("CM.Blocked")
    entry("Commission", lst, err)
    add({"name": "CM.Done", "recognition": {"type": "And", "all_of": ["Cm.Done"]},
         "action": {"type": "AliceSnapshot", "snapshot": {"id": "commission_done", "readings": readings}}, "post_delay_ms": 0})
    done("CM.NoGift", {"type": "And", "all_of": ["Sig.Commission", "Cm.DailyAgree"]})
    gated("CM.Open", scr("world"), {"readings": [text("party", "Read.Party")], "when": WORLD, "key": F1},
          lst, err, post=2500, max_hit=1)
    gated("CM.Tab", {"type": "And", "all_of": ["Lbl.BookSeen", "Lbl.BookDomains", "Lbl.BookCommissionTab"]},
          {"readings": [text("seen", "Lbl.BookSeen"), text("tab", "Lbl.BookCommissionTab")],
           "when": {"all": [{"roi": "seen", "equals": "见闻"}, {"roi": "tab", "equals": "委托"}]}, "click": "tab"},
          lst, err, post=1500, max_hit=2)
    # Below 4/4 with resin spent and the gift red: snapshot, then one tap
    # on the gift.
    add({"name": "CM.Snap", "recognition": {"type": "And", "all_of": ["Sig.Commission", "Cm.DailyAgree", "Cm.SpentAgree",
                                                                    "Gift.Claimable"]},
         "action": {"type": "AliceSnapshot", "snapshot": {"id": "commission_before", "readings": readings}},
         "next": refs("CM.Claim"), "on_error": err, "timeout_ms": 10000, "post_delay_ms": 0, "max_hit": 1})
    gated("CM.Claim", {"type": "And", "all_of": ["Sig.Commission", "Cm.SpentAgree", "Gift.Claimable"]},
          {"readings": [number("daily", "Read.Daily"), presence("red", "Gift.Claimable"), presence("gift", "Pt.Gift"),
                        number("spent", "Read.Spent"), number("spent_max", "Read.SpentMax")],
           "when": {"all": [{"roi": "daily", "min": 0, "max": 3}, {"roi": "red", "not_empty": True}, {"roi": "gift", "not_empty": True},
                            {"roi": "spent", "min": 1}]},
           "click": "gift"}, refs("CM.Close", "CM.Done", "CM.C.Wait"), err, post=2000, max_hit=1)
    gated("CM.Close", scr("receipt"),
          {"readings": [text("title", "Lbl.Obtained"), text("blank", "Lbl.ClickBlank")],
           "when": {"all": [{"roi": "title", "contains": "获得"}, {"roi": "blank", "contains": "点击空白区域继续"}]}, "click": "blank"},
          lst, err, post=2000, max_hit=2)
    wait("CM.Wait", lst, err, 20)
    # Close: any 获得 receipt (the daily welkin moon 90 原石 at login,
    # 2026-10-27) by its own 点击空白区域继续 text, until the world shows.
    # A run that ended on the commission page leaves it open (2026-10-30
    # 03:55: the next run was refused on handbook_commission): ESC closes it.
    c_list, c_err = refs("CL.Done", "CL.Receipt", "CL.Welkin", "CL.Map", "CL.Panel", "CL.Book", "CL.Entrance", "CL.Title", "CL.Door", "CL.Wait"), refs("CL.Blocked")
    entry("Close", c_list, c_err)
    done("CL.Done", scr("world"))
    gated("CL.Receipt", scr("receipt"),
          {"readings": [text("title", "Lbl.Obtained"), text("blank", "Lbl.ClickBlank")],
           "when": {"all": [{"roi": "title", "contains": "获得"}, {"roi": "blank", "contains": "点击空白区域继续"}]}, "click": "blank"},
          c_list, c_err, post=2000, max_hit=3)
    # The welkin claim page (2026-10-29): click its line, then the receipt.
    gated("CL.Welkin", scr("welkin"),
          {"readings": [text("hint", "Lbl.Welkin")],
           "when": {"roi": "hint", "contains": "点击领取今日空月祝福奖励"}, "click": "hint"},
          c_list, c_err, post=3000, max_hit=2)
    # A map left open by a stopped run (2026-10-29 02:51): ESC closes it.
    gated("CL.Map", scr("map"), {"readings": [text("resin", "Lbl.MapResin")], "when": {"roi": "resin", "contains": "/"}, "key": ESC},
          c_list, c_err, post=1500, max_hit=2)
    # A crafting panel left open by a stopped craft (2026-10-29 03:26): ESC.
    gated("CL.Panel", scr("craft_panel"), {"readings": [text("title", "Lbl.CraftTitle")], "when": {"roi": "title", "equals": "合成"}, "key": ESC},
          c_list, c_err, post=1500, max_hit=2)
    gated("CL.Book", scr("handbook_commission"), {"readings": [text("page", "Lbl.DailyReward")], "when": {"roi": "page", "not_empty": True}, "key": ESC},
          c_list, c_err, post=2000, max_hit=2)
    # A domain entrance left open by DM.NoResin (2026-10-30 04:26).
    gated("CL.Entrance", scr("domain_entrance"), {"readings": [text("solo", "Lbl.Solo")], "when": {"roi": "solo", "equals": "单人挑战"}, "key": ESC},
          c_list, c_err, post=2000, max_hit=2)
    # The title after a launch: a click anywhere (here on 开始游戏) logs in; a
    # hot update (2026-11-13) shows the title again after its check, so a
    # few are allowed.
    gated("CL.Title", scr("title"), {"readings": [text("start", "Lbl.StartGame")], "when": {"roi": "start", "contains": "开始游戏"}, "click": "start"},
          c_list, c_err, post=8000, max_hit=4)
    gated("CL.Door", scr("title_door"), {"readings": [text("enter", "Lbl.DoorEnter")], "when": {"roi": "enter", "equals": "点击进入"}, "click": "enter"},
          c_list, c_err, post=8000, max_hit=4)
    # The login's loading screens are unknown: up to 90 s of waiting.
    wait("CL.Wait", c_list, c_err, 60)
    blocked("CL.Blocked", "unknown_screen", "close: neither a receipt nor the world", [])
    wait("CM.C.Wait", refs("CM.Close", "CM.Done", "CM.C.Wait"), err, 20)
    blocked("CM.Blocked", "unknown_screen",
            "commission: below 4/4 without a claimable gift and a full resin allowance, or an unfamiliar screen", [])

    # CloseBook: ESC on the commission page back to the world.
    entry("CloseBook", refs("CB2.Esc"), refs("CM.Blocked"))
    gated("CB2.Esc", scr("handbook_commission"), {"readings": [text("page", "Lbl.DailyReward")],
          "when": {"roi": "page", "contains": "每日委托奖励"}, "key": 27}, refs("CB2.Done", "CB2.Wait"), refs("CM.Blocked"),
          post=1500, max_hit=1)
    add({"name": "CB2.Done", "recognition": scr("world"), "action": {"type": "DoNothing"}, "post_delay_ms": 0})
    wait("CB2.Wait", refs("CB2.Done", "CB2.Wait"), refs("CM.Blocked"), 20)
    # Guild: 领取奖励 → 冒险家协会 detail → 传送至蒙德城 → the city.
    ocr("Read.ClaimEntry", "^领取奖励$", [410, 680, 140, 44])
    g_list, g_err = refs("GD.ToCity", "GD.Entry", "CM.Tab", "CM.Open", "GD.Wait"), refs("GD.Blocked")
    entry("Guild", g_list, g_err)
    gated("GD.Entry", scr("handbook_commission"),
          {"readings": [text("entry", "Read.ClaimEntry")], "when": {"roi": "entry", "equals": "领取奖励"}, "click": "entry"},
          g_list, g_err, post=2500, max_hit=1)
    gated("GD.ToCity", scr("guild_map"),
          {"readings": [text("guild", "Lbl.Guild"), text("go", "Lbl.ToCity")],
           "when": {"all": [{"roi": "guild", "equals": "冒险家协会"}, {"roi": "go", "equals": "传送至蒙德城"}]}, "click": "go"},
          refs("GD.Arrived", "GD.A.Wait"), g_err, post=8000, max_hit=2)  # a first 传送至蒙德城 click went unanswered at 20:47
    add({"name": "GD.Arrived", "recognition": scr("world"),
         "action": {"type": "AliceSnapshot", "snapshot": {"id": "city", "readings": [number("hp", "Read.HpCur")]}}, "post_delay_ms": 0})
    wait("GD.A.Wait", refs("GD.Arrived", "GD.A.Wait"), g_err, 40)
    wait("GD.Wait", g_list, g_err, 20)
    blocked("GD.Blocked", "unknown_screen", "guild: the 冒险家协会 detail or its 传送至蒙德城 was not reached", [])
