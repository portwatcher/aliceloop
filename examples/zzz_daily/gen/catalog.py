"""The screen catalog and the Observe entry (classifies every frame, never
sends input). Signatures are ordinary OCR/And/Or nodes; exactly one hit names
the screen, none is `unknown`."""

from zzz import R_FULL, R_HUD, R_MENU, R_TITLE, add, roi, combo, ocr, refs, scr, screen, screens


def define():
    ocr("Sig.Title", "^点击进入游戏$", R_TITLE); screen("title", "Sig.Title")
    # 提示 游戏数据已更新，请重新登录。 with one 确定, shown after the first
    # click into the game right after the daily reset (2026-12-10 05:14,
    # client 3.4.0).
    ocr("Lbl.Relogin", "游戏数据已更新", R_MENU)
    ocr("Read.ReloginOK", "^确定$", R_MENU)
    combo("Sig.Relogin", "And", ["Lbl.Relogin", "Read.ReloginOK"]); screen("relogin", "Sig.Relogin")
    ocr("Sig.City", "快捷轮盘", R_HUD); screen("city", "Sig.City")
    ocr("Sig.Handbook", "今日最大活跃度", R_MENU); screen("handbook_daily", "Sig.Handbook")
    ocr("Sig.Teleport", "是否立即传送", R_MENU); screen("teleport_confirm", "Sig.Teleport")
    ocr("Lbl.CoffeeAsk", "喝点什么", R_MENU)  # 想喝点什么 (2026-10-25) and 想要喝点什么 (2026-10-27)
    ocr("Lbl.CoffeeTinman", "汀曼特调", R_MENU)
    ocr("Lbl.CoffeeLeave", "不喝了", R_MENU)
    ocr("Lbl.CoffeeSpeaker", "曼大师", [540, 525, 200, 32])  # dialogue nameplate 汀曼大师
    combo("Sig.Coffee", "Or", ["Lbl.CoffeeAsk", "Lbl.CoffeeTinman", "Lbl.CoffeeLeave", "Lbl.CoffeeSpeaker"]); screen("coffee_shop", "Sig.Coffee")
    ocr("Lbl.VideoStatus", "经营状况", R_MENU)
    ocr("Lbl.VideoAsk", "要看看今日的经营", R_MENU)
    combo("Sig.Video", "Or", ["Lbl.VideoStatus", "Lbl.VideoAsk"]); screen("video_store", "Sig.Video")
    ocr("Sig.VideoLedger", "^昨日账本$", R_MENU); screen("video_ledger", "Sig.VideoLedger")
    ocr("Read.Ledger", "^昨日账本$", R_MENU)
    ocr("Read.PromoterTraffic", "目标客流量", R_FULL)  # left panel, outside R_MENU
    ocr("Read.PromoterOK", "^确定$", R_MENU)
    combo("Sig.VideoPromoter", "And", ["Read.PromoterTraffic", "Read.PromoterOK"]); screen("video_promoter", "Sig.VideoPromoter")
    ocr("Read.Recommend", "^推荐上架$", R_FULL)
    ocr("Lbl.TapeFilter", "^上架筛选$", R_FULL)
    combo("Sig.VideoCatalog", "And", ["Read.Recommend", "Lbl.TapeFilter"]); screen("video_catalog", "Sig.VideoCatalog")
    ocr("Read.ReadyAsk", "是否准备营业", R_MENU)
    screen("video_confirm", "Read.ReadyAsk")
    # The opening slogan changes by day: 开店大吉，丁尼遍地！ (10-27), 丁尼广进，
    # 生意兴隆！ (11-06), 诚信经营，丁尼为本！ (11-07); any two-phrase line with 丁尼.
    ocr("Read.VideoOpened", "^.{2,6}[，,].{0,6}丁尼.{0,4}$|^.{0,4}丁尼.{0,6}[，,].{2,6}$", R_MENU)
    screen("video_opened", "Read.VideoOpened")
    ocr("Lbl.LotteryCards", "集卡兑换", R_MENU)
    ocr("Lbl.LotterySold", "SOLD OUT", R_MENU)
    combo("Sig.Lottery", "Or", ["Lbl.LotteryCards", "Lbl.LotterySold"]); screen("lottery", "Sig.Lottery")
    ocr("Read.OpenBoxHint", "点击盲盒", R_MENU)
    screen("lottery_box", "Read.OpenBoxHint")
    ocr("Read.Share", "^分享$", R_FULL)
    ocr("Lbl.CardOK", "^确定$", R_MENU)
    combo("Sig.LotteryCard", "And", ["Read.Share", "Lbl.CardOK"]); screen("lottery_card", "Sig.LotteryCard")
    ocr("Lbl.Obtained", "^获得", R_MENU)
    ocr("Lbl.Confirm", "^确认$", R_MENU)
    combo("Sig.Obtained", "And", ["Lbl.Obtained", "Lbl.Confirm"]); screen("obtained", "Sig.Obtained")
    ocr("Sig.Training", "请选择特训目标", R_MENU); screen("handbook_training", "Sig.Training")
    ocr("Lbl.SimMaterials", "^养成材料$", R_MENU)
    ocr("Lbl.SimBasic", "^基础材料$", R_MENU)
    combo("Sig.SimList", "And", ["Lbl.SimMaterials", "Lbl.SimBasic"]); screen("sim_list", "Sig.SimList")
    ocr("Lbl.SetupNext", "^下一步$", [1080, 660, 180, 60])
    ocr("Lbl.SetupWaves", "轮敌袭", [500, 90, 280, 40])
    combo("Sig.SimSetup", "And", ["Lbl.SetupNext", "Lbl.SetupWaves"]); screen("sim_setup", "Sig.SimSetup")
    ocr("Lbl.SquadDeploy", "^出战$", [1080, 660, 180, 60])
    ocr("Lbl.SquadReserve", "^预备编队$", [200, 660, 220, 60])
    combo("Sig.SimSquad", "And", ["Lbl.SquadDeploy", "Lbl.SquadReserve"]); screen("sim_squad", "Sig.SimSquad")
    # Combat HUD: the active agent's HP "cur/max" top left (former YAML combat_hp).
    ocr("Sig.Combat", r"\d+\s*/\s*\d+", roi(0.12, 0.07, 0.1, 0.04))
    screen("combat", "Sig.Combat")
    # The stylized title 挑战结果 reads 挑结果 on some frames; the bottom bar
    # 再来一次 + 完成 is stable.
    ocr("Lbl.ResultAgain", "^再来一次$", [800, 660, 230, 60])
    ocr("Read.ResultDone", "^完成$", [1040, 660, 200, 60])
    combo("Sig.SimResult", "And", ["Lbl.ResultAgain", "Read.ResultDone"]); screen("sim_result", "Sig.SimResult")
    # 全新放送 without a day count. Since 2026-12-08 its page also reads
    # 累计登录7天 with days to claim: that is login_days (claim, then close),
    # and the two signatures made it ambiguous.
    ocr("Lbl.LoginEvent", "全新放送", R_MENU)
    add({"name": "No.LoginDays", "recognition": {"type": "AliceAbsent", "absent": {"node": "Sig.LoginDays"}}, "action": {"type": "DoNothing"}})
    combo("Sig.LoginEvent", "And", ["Lbl.LoginEvent", "No.LoginDays"]); screen("login_event", "Sig.LoginEvent")
    # 7-day login events (累计登录7天 2026-11-17, 累计签到7日 11-20). The day count is part
    # of the signature: the handbook's weekly list can read 累计登录次数 1/4
    # (2026-11-23), which made its page ambiguous with this one.
    ocr("Sig.LoginDays", r"累计(登录|签到)\d+[天日]", R_MENU); screen("login_days", "Sig.LoginDays")
    # A 7-day event whose page has neither text, only its own name (惊喜派送中,
    # 2027-01-01): known by its layout, DAYS nn cards in two rows over
    # 领取 / 已领取 / 未解锁 bars, so the next event's name does not matter.
    ocr("Lbl.DayCard", "^DAYS", [585, 220, 675, 45])
    ocr("Lbl.DayBar", "^(领取|已领取|未解锁)$", [585, 355, 675, 220])
    add({"name": "No.LoginEvent", "recognition": {"type": "AliceAbsent", "absent": {"node": "Lbl.LoginEvent"}}, "action": {"type": "DoNothing"}})
    combo("Sig.LoginCards", "And", ["Lbl.DayCard", "Lbl.DayBar", "No.LoginDays", "No.LoginEvent"]); screen("login_cards", "Sig.LoginCards")
    ocr("Sig.MonthlyCard", "今日到账", R_MENU); screen("monthly_card", "Sig.MonthlyCard")
    ocr("Sig.Refill", "恢复电量", R_MENU); screen("battery_refill", "Sig.Refill")


def observe():
    """Observe: classify every frame against the catalog, never input."""
    seen = [{"node": "Seen." + s["name"]} for s in screens] + [{"node": "Seen.unknown"}]
    add({"name": "Observe", "recognition": {"type": "DirectHit"}, "action": {"type": "DoNothing"},
         "next": seen, "on_error": refs("Observe.Ambiguous"), "timeout_ms": 15000, "post_delay_ms": 0})
    for s in [x["name"] for x in screens] + ["unknown"]:
        add({"name": "Seen." + s, "recognition": scr(s), "action": {"type": "DoNothing"}, "next": seen,
             "on_error": refs("Observe.Ambiguous"), "timeout_ms": 15000, "rate_limit_ms": 1500, "pre_delay_ms": 0, "post_delay_ms": 0})
    add({"name": "Observe.Ambiguous", "recognition": {"type": "DirectHit"},
         "action": {"type": "AliceResolve", "resolve": {"kind": "ambiguous_screen", "reason": "no single catalog screen matched within 15 s (ambiguous or failing signatures)"}},
         "next": seen, "post_delay_ms": 0})
