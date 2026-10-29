"""Stage video store (former YAML video_* choices): 前往 on the video card, open
the management dialogue, put away yesterday's ledger, pick a promoter if the
slot is EMPTY, 推荐上架 for the tape slots, 开始营业, confirm both dialogs.
Ends on the observed open store (营业中/经营中/丁尼广进) or a 1/1 card."""

from handbook import COLS, card, chain, popups, skip_done
from zzz import F_KEY, R_FULL, R_MENU, add, color, blocked, combo, done, entry, gated, ocr, point, presence, refs, retry, scr, text, wait

# Steps enabled so far; a step is added only after its screen was observed
# live without input (2026-10-27 calibration).
ENABLED = set()


def build():
    card("Video", "录像店")
    combo("Video.Open", "Or", [f"Col{c}.VideoOpen" for c in COLS])
    combo("Video.Done", "Or", [f"Col{c}.VideoDone" for c in COLS])

    store = ["VD.Finished", "VD.Opened", "VD.ConfirmBiz", "VD.Begin", "VD.Recommend", "VD.Catalog", "VD.ConfirmPromoter", "VD.Promoter", "VD.Ledger", "VD.View", "VD.Talk", "VD.Interact"]  # resumable at the store
    b_names = [*store, "VD.ConfirmTeleport", *[f"VD.Go.Col{c}" for c in COLS], "VD.B.ClaimMonthly", "VD.B.CloseLogin", "VD.B.Wait"]
    b_list, b_err = refs(*b_names), refs("VD.B.Retry", "VD.B.Blocked")
    retry("VD.B.Retry", b_list)
    a_list, a_err = chain("VD.A", ["VD.Start", "VD.Skip"], "video: the handbook with the video card was not reached", scan=True)
    entry("Video", refs(*store) + a_list, a_err)
    # Skip on the observed complete card.
    skip_done("VD.Skip", {"type": "Or", "any_of": ["Video.Done"]})
    add({"name": "VD.Start", "recognition": {"type": "Or", "any_of": ["Video.Open"]}, "action": {"type": "DoNothing"},
         "next": b_list, "on_error": b_err, "timeout_ms": 30000, "post_delay_ms": 0})
    for c in COLS:
        gated(f"VD.Go.Col{c}", {"type": "Or", "any_of": [f"Col{c}.VideoOpen"]},
              {"readings": [text("title", f"Col{c}.Video"), text("open", f"Col{c}.Open"), text("go", f"Col{c}.Go")],
               "when": {"all": [{"roi": "title", "contains": "录像店"}, {"roi": "open", "contains": "0/1"}, {"roi": "go", "equals": "前往"}]}, "click": "go"},
              b_list, b_err, post=2500, max_hit=2)
    gated("VD.ConfirmTeleport", scr("teleport_confirm"),
          {"readings": [text("ask", "Read.TeleportAsk"), text("confirm", "Read.Confirm")],
           "when": {"all": [{"roi": "ask", "contains": "是否立即传送"}, {"roi": "confirm", "equals": "确认"}]}, "click": "confirm"},
          b_list, b_err, post=6000, max_hit=2)
    add({"name": "Is.Video", "recognition": scr("video_store"), "action": {"type": "DoNothing"}})
    done("VD.Finished", {"type": "And", "all_of": ["Is.Video", "Read.VideoOpenNow"]})
    # After 前往 the player stands at the store's stall facing 阿玖 (focused
    # label ">阿玖" above the stall, 2026-10-27).
    ocr("Read.VideoPrompt", "阿玖", [380, 60, 520, 220])
    combo("Video.Prompt", "And", ["Is.City", "Read.VideoPrompt"])
    gated("VD.Interact", {"type": "And", "all_of": ["Video.Prompt"]},
          {"readings": [text("hud", "Read.Hud"), text("prompt", "Read.VideoPrompt")],
           "when": {"all": [{"roi": "hud", "contains": "快捷轮盘"}, {"roi": "prompt", "contains": "阿玖"}]}, "key": F_KEY},
          b_list, b_err, post=2000, max_hit=2)
    # Former YAML video_advance_dialogue and video_view_management.
    ocr("Read.VideoAsk", "要看看今日的经营", R_MENU)
    gated("VD.Talk", {"type": "And", "all_of": ["Read.VideoAsk"]},
          {"readings": [text("ask", "Read.VideoAsk"), presence("next", "Pt.DialogueAdvance")],
           "when": {"all": [{"roi": "ask", "contains": "要看看今日的经营"}, {"roi": "next", "not_empty": True}]}, "click": "next"},
          b_list, b_err, post=1200, max_hit=3)
    gated("VD.View", {"type": "And", "all_of": ["Read.VideoView"]},
          {"readings": [text("view", "Read.VideoView")], "when": {"roi": "view", "equals": "查看经营状况"}, "click": "view"},
          b_list, b_err, post=2000, max_hit=2)
    # Yesterday's ledger (昨日账本, observed 2026-10-27): its red X top right.
    point("Pt.LedgerClose", 1365, 234)
    gated("VD.Ledger", scr("video_ledger"),
          {"readings": [text("title", "Read.Ledger"), presence("close", "Pt.LedgerClose")],
           "when": {"all": [{"roi": "title", "equals": "昨日账本"}, {"roi": "close", "not_empty": True}]}, "click": "close"},
          b_list, b_err, post=1500, max_hit=2)
    # Management page (经营状况 tab, observed 2026-10-27): 选择宣传员 with an
    # empty slot (+) at the former YAML point; the info panel says EMPTY.
    ocr("Read.ChoosePromoter", "^选择宣传员$", R_MENU)
    ocr("Read.Empty", "^EMPTY$", R_MENU)
    point("Pt.Promoter", 900, 760)
    gated("VD.Promoter", {"type": "And", "all_of": ["Sig.Video", "Read.ChoosePromoter", "Read.Empty"]},
          {"readings": [text("label", "Read.ChoosePromoter"), text("empty", "Read.Empty"), presence("slot", "Pt.Promoter")],
           "when": {"all": [{"roi": "label", "equals": "选择宣传员"}, {"roi": "empty", "contains": "EMPTY"}, {"roi": "slot", "not_empty": True}]}, "click": "slot"},
          b_list, b_err, post=1500, max_hit=2)
    # Promoter list (observed 2026-10-27): yesterday's promoter is
    # preselected; former YAML video_confirm_promoter confirms with 确定.
    gated("VD.ConfirmPromoter", scr("video_promoter"),
          {"readings": [text("traffic", "Read.PromoterTraffic"), text("ok", "Read.PromoterOK")],
           "when": {"all": [{"roi": "traffic", "contains": "目标客流量"}, {"roi": "ok", "equals": "确定"}]}, "click": "ok"},
          b_list, b_err, post=1500, max_hit=2)
    # With the promoter set (额外奖励 shown) the first tape slot opens the tape
    # catalog (former YAML video_open_tape_catalog), where 推荐上架 shelves the
    # recommended tapes (former YAML video_recommend_tapes).
    ocr("Read.StartBiz", "^开始营业$", R_MENU)
    ocr("Read.Bonus", "^额外奖励$", R_MENU)
    point("Pt.Catalog", 1188, 758)
    # Theme tabs 冒险/访谈/时尚 above the panel: gray while a theme has no
    # tape, blue once shelved (former YAML video_theme_1..3; measured 2026-10-27:
    # blue mean (50,124,242), gray mean (99,99,99) with dark texture).
    for i, x in enumerate((538, 618, 698), 1):
        color(f"Video.Theme{i}.Blue", [x, 104, 32, 36], [0, 60, 180], [90, 170, 255], 600)
        color(f"Video.Theme{i}.Gray", [x, 104, 32, 36], [0, 0, 0], [160, 160, 160], 600)
    combo("Video.ThemeMissing", "Or", ["Video.Theme1.Gray", "Video.Theme2.Gray", "Video.Theme3.Gray"])
    themes = [presence(f"t{i}", f"Video.Theme{i}.Blue") for i in (1, 2, 3)]
    gated("VD.Catalog", {"type": "And", "all_of": ["Sig.Video", "Read.StartBiz", "Read.Bonus", "Video.ThemeMissing"]},
          {"readings": [text("start", "Read.StartBiz"), text("bonus", "Read.Bonus"), presence("missing", "Video.ThemeMissing"), presence("slot", "Pt.Catalog")],
           "when": {"all": [{"roi": "start", "equals": "开始营业"}, {"roi": "bonus", "equals": "额外奖励"},
                            {"roi": "missing", "not_empty": True}, {"roi": "slot", "not_empty": True}]}, "click": "slot"},
          b_list, b_err, post=1500, max_hit=1)
    # All three themes blue and the promoter bonus shown: former YAML
    # video_begin_business.
    gated("VD.Begin", {"type": "And", "all_of": ["Sig.Video", "Read.StartBiz", "Read.Bonus", "Video.Theme1.Blue", "Video.Theme2.Blue", "Video.Theme3.Blue"]},
          {"readings": [text("start", "Read.StartBiz"), text("bonus", "Read.Bonus"), *themes],
           "when": {"all": [{"roi": "start", "equals": "开始营业"}, {"roi": "bonus", "equals": "额外奖励"},
                            *[{"roi": f"t{i}", "not_empty": True} for i in (1, 2, 3)]]}, "click": "start"},
          b_list, b_err, post=1800, max_hit=1)
    # Tape catalog (observed 2026-10-27): 上架筛选 top right, theme tabs and
    # 推荐上架 / 上架 bottom right.
    gated("VD.Recommend", scr("video_catalog"),
          {"readings": [text("rec", "Read.Recommend")], "when": {"roi": "rec", "equals": "推荐上架"}, "click": "rec"},
          b_list, b_err, post=1500, max_hit=1)
    # 是否准备营业？ 取消/确认 (observed 2026-10-27): former YAML confirm_video_business.
    gated("VD.ConfirmBiz", scr("video_confirm"),
          {"readings": [text("ask", "Read.ReadyAsk"), text("confirm", "Read.Confirm")],
           "when": {"all": [{"roi": "ask", "contains": "是否准备营业"}, {"roi": "confirm", "equals": "确认"}]}, "click": "confirm"},
          b_list, b_err, post=1700, max_hit=1)
    # 开店大吉，丁尼遍地！ 确认 (observed 2026-10-27; the former YAML text was
    # 丁尼广进): former YAML acknowledge_video_opened.
    gated("VD.Opened", scr("video_opened"),
          {"readings": [text("msg", "Read.VideoOpened"), text("confirm", "Read.Confirm")],
           "when": {"all": [{"roi": "msg", "contains": "丁尼"}, {"roi": "confirm", "equals": "确认"}]}, "click": "confirm"},
          b_list, b_err, post=1500, max_hit=1)
    popups("VD.B", b_list, b_err)
    wait("VD.B.Wait", b_list, b_err, 20)
    blocked("VD.B.Blocked", "unknown_screen", "video: no calibrated step matched (new screen observed; see the last frame)", b_list)
