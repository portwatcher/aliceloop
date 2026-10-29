"""Stage lottery (former YAML lottery_* choices): 前往 on the daily lottery card,
which routes to a free snack blind box (叽叽饼铺); take the free box once and
open it. Ends on the observed result or a 1/1 card. No character gacha."""

from handbook import COLS, card, chain, popups, skip_done
from zzz import F_KEY, R_FULL, R_MENU, add, blocked, combo, done, entry, gated, ocr, point, presence, refs, retry, scr, text, wait


def build():
    card("Lottery", "刮刮乐")  # 盲盒 ends the second line, outside the narrowed column
    combo("Lottery.Open", "Or", [f"Col{c}.LotteryOpen" for c in COLS])
    combo("Lottery.Done", "Or", [f"Col{c}.LotteryDone" for c in COLS])

    shop = ["LT.Claimed", "LT.CardOK", "LT.Result", "LT.OpenBox", "LT.Choose", "LT.Interact"]  # steps resumable at the shop, added as their screens are observed
    b_names = [*shop, "LT.ConfirmTeleport", *[f"LT.Go.Col{c}" for c in COLS], "LT.B.ClaimMonthly", "LT.B.CloseLogin", "LT.B.Wait"]
    b_list, b_err = refs(*b_names), refs("LT.B.Retry", "LT.B.Blocked")
    retry("LT.B.Retry", b_list)
    a_list, a_err = chain("LT.A", ["LT.Start", "LT.Skip"], "lottery: the handbook with the lottery card was not reached", scan=True)
    entry("Lottery", refs(*shop) + a_list, a_err)
    skip_done("LT.Skip", {"type": "Or", "any_of": ["Lottery.Done"]})
    add({"name": "LT.Start", "recognition": {"type": "Or", "any_of": ["Lottery.Open"]}, "action": {"type": "DoNothing"},
         "next": b_list, "on_error": b_err, "timeout_ms": 30000, "post_delay_ms": 0})
    for c in COLS:
        gated(f"LT.Go.Col{c}", {"type": "Or", "any_of": [f"Col{c}.LotteryOpen"]},
              {"readings": [text("title", f"Col{c}.Lottery"), text("open", f"Col{c}.Open"), text("go", f"Col{c}.Go")],
               "when": {"all": [{"roi": "title", "contains": "刮刮乐"}, {"roi": "open", "contains": "0/1"}, {"roi": "go", "equals": "前往"}]}, "click": "go"},
              b_list, b_err, post=2500, max_hit=2)
    gated("LT.ConfirmTeleport", scr("teleport_confirm"),
          {"readings": [text("ask", "Read.TeleportAsk"), text("confirm", "Read.Confirm")],
           "when": {"all": [{"roi": "ask", "contains": "是否立即传送"}, {"roi": "confirm", "equals": "确认"}]}, "click": "confirm"},
          b_list, b_err, post=6000, max_hit=2)
    # After 前往 the player faces the snack shop's owner 叽叽先生 (focused
    # label above him; Maa OCR read it as 吼风先生 on 2026-10-27).
    ocr("Read.LotteryPrompt", "先生$", [380, 30, 520, 90])
    combo("Lottery.Prompt", "And", ["Is.City", "Read.LotteryPrompt"])
    gated("LT.Interact", {"type": "And", "all_of": ["Lottery.Prompt"]},
          {"readings": [text("hud", "Read.Hud"), text("prompt", "Read.LotteryPrompt")],
           "when": {"all": [{"roi": "hud", "contains": "快捷轮盘"}, {"roi": "prompt", "contains": "先生"}]}, "key": F_KEY},
          b_list, b_err, post=2000, max_hit=2)
    # The blind-box shelf (observed 2026-10-27): 每日可领取一次「零食盲盒」,
    # six boxes, 集卡兑换 (never touched). Former YAML lottery_choose_box taps the
    # top middle box.
    ocr("Read.LotteryDaily", "每日可领取一次", R_MENU)
    point("Pt.LotteryBox", 1389, 500)
    gated("LT.Choose", {"type": "And", "all_of": ["Sig.Lottery", "Read.LotteryDaily"]},
          {"readings": [text("daily", "Read.LotteryDaily"), presence("box", "Pt.LotteryBox")],
           "when": {"all": [{"roi": "daily", "contains": "每日可领取一次"}, {"roi": "box", "not_empty": True}]}, "click": "box"},
          b_list, b_err, post=1800, max_hit=1)
    # The chosen box (observed 2026-10-27): 点击盲盒，查看今天的「卡片」吧！;
    # former YAML lottery_open_box taps the box in the centre.
    point("Pt.BoxCenter", 960, 540)
    gated("LT.OpenBox", scr("lottery_box"),
          {"readings": [text("hint", "Read.OpenBoxHint"), presence("box", "Pt.BoxCenter")],
           "when": {"all": [{"roi": "hint", "contains": "点击盲盒"}, {"roi": "box", "not_empty": True}]}, "click": "box"},
          b_list, b_err, post=2500, max_hit=3)  # the first tap lifts the lid; the hint stays
    # The box's content (observed 2026-10-27: 获得 20 菲林 with 确认). The
    # result ends the stage (former YAML lottery until: 获得 with 丁尼 or 菲林);
    # 确认 only acknowledges the receipt.
    ocr("Read.BoxReward", "菲林|丁尼", R_FULL)  # the small item name reads 正材/正花 in narrower crops
    gated("LT.Result", {"type": "And", "all_of": ["Is.Obtained", "Read.BoxReward"]},
          {"readings": [text("title", "Read.Obtained"), text("confirm", "Read.Confirm")],
           "when": {"all": [{"roi": "title", "contains": "获得"}, {"roi": "confirm", "equals": "确认"}]}, "click": "confirm"},
          refs("LT.CardOK", "LT.C.Wait"), b_err, post=1500, max_hit=1)
    # Then the drawn card (observed 2026-10-27: a prize card with 确定 and
    # 分享; 分享 is a recipe-level avoid label). 确定 returns to the shelf,
    # where the run stops without input.
    ocr("Read.CardOK", "^确定$", R_MENU)
    gated("LT.CardOK", scr("lottery_card"),
          {"readings": [text("ok", "Read.CardOK"), text("share", "Read.Share")],
           "when": {"all": [{"roi": "ok", "equals": "确定"}, {"roi": "share", "contains": "分享"}]}, "click": "ok"},
          refs("LT.Shelf", "LT.C.Wait"), b_err, post=1500, max_hit=1)
    done("LT.Shelf", scr("lottery"))
    # The shelf after today's box: SOLD OUT and 今日已领取同类型奖励 (observed
    # 2026-10-27; former YAML lottery until). The stage is complete.
    ocr("Read.LotteryClaimed", "今日已领取同类型奖励", R_MENU)
    done("LT.Claimed", {"type": "And", "all_of": ["Is.Lottery", "Read.LotteryClaimed"]})
    wait("LT.C.Wait", refs("LT.Shelf", "LT.CardOK", "LT.C.Wait"), b_err, 10)
    popups("LT.B", b_list, b_err)
    wait("LT.B.Wait", b_list, b_err, 20)
    blocked("LT.B.Blocked", "unknown_screen", "lottery: no calibrated step matched (new screen observed; see the last frame)", b_list)
