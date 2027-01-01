"""Shared readings, the handbook's daily card columns and the chain from the
title screen or the city to the handbook's daily page."""

from zzz import (F2, OPTION, R_HUD, R_MENU, R_TITLE, add, blocked, combo, done, entry, gated, number, ocr,
                 point, presence, refs, scr, text, wait)

# Visible daily card columns (x, width); column 1 is the weekly card. The
# list rests on two grids: cards from x=545/758/971 (start, and after wheel
# scrolls) or from x=482/697/911 (scrolled to the end, observed 2026-10-27).
# Each column is the overlap of one card in both grids, so a column never
# straddles two cards.
COLS = {"2": (545, 135), "3": (758, 137), "4": (971, 137)}


def readings():
    ocr("Read.Title", "^点击进入游戏$", R_TITLE)
    ocr("Read.Hud", "快捷轮盘", R_HUD)
    ocr("Read.LoginEvent", "全新放送", R_MENU)
    ocr("Read.MonthlyCard", "今日到账", R_MENU)
    point("Pt.LoginEventClose", 114, 53)
    # A 7-day login event (「嗯呢」从天降, 2026-11-17 21:18: days in a row of
    # cards, the claimable one's button reads 领取×01, claimed ones 已领取×02,
    # the round back arrow top left); the run stopped on it as unknown. A
    # second one (决战于黎明之前, 2026-11-20) says 累计签到 instead.
    ocr("Read.LoginDays", r"累计(登录|签到)\d+[天日]", R_MENU)
    # Several days can be claimable at once (days 04-06 on 2026-12-10, the
    # click target then had three boxes). Day cards are 153 px apart, so a
    # crop 153 px wide holds at most one label's start; the Or reads as its
    # first crop that hit, the leftmost claimable day. The crops start right
    # of the left arrow, which hides the 已 of a claimed day's 已领取.
    claim = []
    for i, x in enumerate(range(440, 1260, 153), 1):
        ocr(f"Read.LoginDayClaim{i}", "^领取", [x, 505, min(153, 1260 - x), 48])
        claim.append(f"Read.LoginDayClaim{i}")
    combo("Read.LoginDayClaim", "Or", claim)
    # The two-row page (login_cards): one crop per card's bar, days 1-6 in
    # columns 167 px apart and day 7 alone on the right.
    ocr("Read.DayCard", "^DAYS", [590, 225, 80, 35])
    bars = [[590 + 167 * c, y, 167, 40] for y in (361, 539) for c in range(3)] + [[1091, 539, 140, 40]]
    for i, r in enumerate(bars, 1):
        ocr(f"Read.DayCardClaim{i}", "^领取$", r)
    combo("Read.DayCardClaim", "Or", [f"Read.DayCardClaim{i}" for i in range(1, len(bars) + 1)])
    ocr("Read.CoffeeSpeaker", "曼大师", [540, 525, 200, 32])
    ocr("Read.CloseHint", "点击.{0,4}(关闭|继续)", R_MENU)
    point("Pt.MonthlyCardClaim", 1377, 829)
    # Battery "240/240" right of its icon; the icon is outside the crop (the
    # 2026-10-25 run misread the icon as a digit). Replace keeps the balance.
    # The crop starts in the gap after the icon (ends near x=864): from x=882
    # it cut the first digit's left edge and read 320 as 820 (2026-11-06).
    point("Pt.Back", 114, 53)  # the round back arrow top left
    ocr("Read.SimHome", "^街区$", [120, 5, 200, 60])
    ocr("Read.VideoOpenNow", "正在营业|营业中|经营中", R_MENU)  # 正在营业 on 2026-10-27
    ocr("Read.VideoView", "^查看经营状况$", R_MENU, replace=OPTION)
    ocr("Read.VideoLater", "^暂时不用$", R_MENU, replace=OPTION)
    ocr("Read.Battery", r"^\d+(/\d+)?$", [868, 32, 110, 34], replace=[["/.*$", ""]])
    add({"name": "Is.Handbook", "recognition": scr("handbook_daily"), "action": {"type": "DoNothing"}})
    add({"name": "Is.Obtained", "recognition": scr("obtained"), "action": {"type": "DoNothing"}})
    add({"name": "Is.Lottery", "recognition": scr("lottery"), "action": {"type": "DoNothing"}})
    add({"name": "Is.City", "recognition": scr("city"), "action": {"type": "DoNothing"}})


def columns():
    for c, (x, w) in COLS.items():
        ocr(f"Col{c}.Coffee", "咖啡", [x, 310, w, 50])
        ocr(f"Col{c}.Open", "0/1", [x, 286, w, 26])
        ocr(f"Col{c}.Go", "^前往$", [x, 558, w, 42])
        combo(f"Col{c}.CoffeeOpen", "And", ["Is.Handbook", f"Col{c}.Coffee", f"Col{c}.Open", f"Col{c}.Go"])


def card(kind, label):
    """Per column: the card titled `label`, open (0/1 and its own 前往) or
    complete (1/1)."""
    for c, (x, w) in COLS.items():
        ocr(f"Col{c}.{kind}", label, [x, 310, w, 50])
        combo(f"Col{c}.{kind}Open", "And", ["Is.Handbook", f"Col{c}.{kind}", f"Col{c}.Open", f"Col{c}.Go"])
        combo(f"Col{c}.{kind}Done", "And", ["Is.Handbook", f"Col{c}.{kind}", f"Col{c}.Done"])


def done_columns():
    for c, (x, w) in COLS.items():
        ocr(f"Col{c}.Done", "1/1", [x, 286, w, 26])


def talk(name, nxt, err, max_hit=6):
    """Advance a line of the barista's dialogue (nameplate 汀曼大师)."""
    gated(name, {"type": "And", "all_of": ["Sig.Coffee", "Read.CoffeeSpeaker"]},
          {"readings": [text("speaker", "Read.CoffeeSpeaker"), presence("next", "Pt.DialogueAdvance")],
           "when": {"all": [{"roi": "speaker", "contains": "曼大师"}, {"roi": "next", "not_empty": True}]}, "click": "next"},
          nxt, err, post=1200, max_hit=max_hit)


def close_hint(name, nxt, err):
    """Close a result panel that says 点击…关闭/继续 by clicking that hint."""
    gated(name, {"type": "Or", "any_of": ["Read.CloseHint"]},
          {"readings": [text("hint", "Read.CloseHint")], "when": {"roi": "hint", "contains": "点击"}, "click": "hint"},
          nxt, err, post=1500)


# Popup steps every chain and stage list tries late, in this order.
POPUPS = (".Obtained", ".ClaimMonthly", ".CloseLogin", ".ClaimLoginDay", ".CloseLoginDays", ".ClaimDayCard", ".CloseDayCards")


def popups(prefix, lst, err):
    """Popups that can appear after any login or teleport: a 获得 receipt,
    the monthly-card delivery (claimed), the login event (closed) and the
    7-day login event (the day's reward claimed, then closed). Defines
    prefix + each of POPUPS."""
    # A 获得 receipt left by an interrupted stage (2026-10-29 02:35: the
    # coffee's 80 电量 receipt) or a claim: 确认 closes it.
    gated(prefix + ".Obtained", scr("obtained"),
          {"readings": [text("title", "Read.Obtained"), text("confirm", "Read.Confirm")],
           "when": {"all": [{"roi": "title", "contains": "获得"}, {"roi": "confirm", "equals": "确认"}]}, "click": "confirm"},
          lst, err, post=1500)
    gated(prefix + ".ClaimMonthly", scr("monthly_card"), {"readings": [text("page", "Read.MonthlyCard"), presence("claim", "Pt.MonthlyCardClaim")],
          "when": {"all": [{"roi": "page", "contains": "今日到账"}, {"roi": "claim", "not_empty": True}]}, "click": "claim"}, lst, err)
    gated(prefix + ".CloseLogin", scr("login_event"), {"readings": [text("page", "Read.LoginEvent"), presence("close", "Pt.LoginEventClose")],
          "when": {"all": [{"roi": "page", "contains": "全新放送"}, {"roi": "close", "not_empty": True}]}, "click": "close"}, lst, err)
    gated(prefix + ".ClaimLoginDay", {"type": "And", "all_of": ["Sig.LoginDays", "Read.LoginDayClaim"]},
          {"readings": [text("page", "Read.LoginDays"), text("claim", "Read.LoginDayClaim")],
           "when": {"all": [{"roi": "page", "contains": "累计"}, {"roi": "claim", "contains": "领取"}]}, "click": "claim"}, lst, err, post=2000,
          max_hit=7)  # one hit per day: up to all seven days at once
    gated(prefix + ".CloseLoginDays", scr("login_days"), {"readings": [text("page", "Read.LoginDays"), presence("close", "Pt.LoginEventClose")],
          "when": {"all": [{"roi": "page", "contains": "累计"}, {"roi": "close", "not_empty": True}]}, "click": "close"}, lst, err)
    gated(prefix + ".ClaimDayCard", {"type": "And", "all_of": ["Sig.LoginCards", "Read.DayCardClaim"]},
          {"readings": [text("page", "Read.DayCard"), text("claim", "Read.DayCardClaim")],
           "when": {"all": [{"roi": "page", "contains": "DAYS"}, {"roi": "claim", "equals": "领取"}]}, "click": "claim"}, lst, err, post=2000,
          max_hit=7)
    gated(prefix + ".CloseDayCards", scr("login_cards"), {"readings": [text("page", "Read.DayCard"), presence("close", "Pt.LoginEventClose")],
          "when": {"all": [{"roi": "page", "contains": "DAYS"}, {"roi": "close", "not_empty": True}]}, "click": "close"}, lst, err)
    return [prefix + s for s in POPUPS]


def chain(prefix, done_node, reason, extra=(), scan=False):
    """From the title or the city (or a leftover dialogue) to the handbook's
    daily page; `done_node` (a name or a list) is tried first. `extra` are leave handlers the
    caller defines as prefix + suffix, tried after OpenHandbook."""
    steps = [".OpenHandbook", *extra, ".LeaveSimResult", ".LeaveEditor", ".LeaveSim", ".LeaveVideo", ".LeaveVideoTalk", ".LeaveLottery", ".LeaveCoffee", ".CoffeeTalk", ".CloseHint", *POPUPS, ".Relogin", ".Enter", ".Wait"]
    dones = [done_node] if isinstance(done_node, str) else list(done_node)
    if scan:
        # Neither the stage's open nor its complete card is in view: three
        # wheel notches over the cards (completed cards move to the end of
        # the list; observed 2026-10-27), at most four times.
        # Then back to the left, at most eight times, for a card that an
        # earlier stage's scan scrolled past.
        dones += [prefix + ".Scan", prefix + ".ScanBack"]
        for suffix, dy, hits in ((".Scan", -360, 4), (".ScanBack", 360, 8)):
            add({"name": prefix + suffix, "recognition": scr("handbook_daily"),
                 "action": {"type": "Scroll", "target": {"rect": [790, 430, 20, 20]}, "dy": dy},
                 "next": refs(*dones, *[prefix + x for x in steps]), "on_error": refs(prefix + ".Blocked"),
                 "timeout_ms": 30000, "post_delay_ms": 1500, "max_hit": hits})
    lst = refs(*dones, *[prefix + x for x in steps])
    err = refs(prefix + ".Blocked")
    # An open coffee dialogue (former YAML leave_existing_coffee_dialogue): advance
    # it, then leave with 不喝了 without ordering.
    gated(prefix + ".LeaveCoffee", {"type": "And", "all_of": ["Sig.Coffee", "Read.CoffeeLeave"]},
          {"readings": [text("leave", "Read.CoffeeLeave")], "when": {"roi": "leave", "equals": "不喝了"}, "click": "leave"}, lst, err)
    talk(prefix + ".CoffeeTalk", lst, err)
    # The video store's management page once the store is open, and 阿玖's
    # dialogue (former YAML leave_existing_video_management / _dialogue).
    gated(prefix + ".LeaveVideo", {"type": "And", "all_of": ["Sig.Video", "Read.VideoOpenNow"]},
          {"readings": [text("open", "Read.VideoOpenNow"), presence("back", "Pt.Back")],
           "when": {"all": [{"roi": "open", "contains": "营业"}, {"roi": "back", "not_empty": True}]}, "click": "back"}, lst, err)
    # Combat Simulation: 完成 on a result, then 街区 (home) on the card setup.
    gated(prefix + ".LeaveSimResult", scr("sim_result"),
          {"readings": [text("done", "Read.ResultDone")], "when": {"roi": "done", "equals": "完成"}, "click": "done"}, lst, err, post=3000)
    # The template editor left open by a stopped run (2026-10-29 03:03): its
    # back arrow returns to the card setup, which .LeaveSim leaves.
    gated(prefix + ".LeaveEditor", scr("sim_editor"),
          {"readings": [text("save", "Read.Save"), presence("back", "Pt.Back")],
           "when": {"all": [{"roi": "save", "equals": "保存方案"}, {"roi": "back", "not_empty": True}]}, "click": "back"}, lst, err, post=2000)
    gated(prefix + ".LeaveSim", scr("sim_setup"),
          {"readings": [text("home", "Read.SimHome")], "when": {"roi": "home", "equals": "街区"}, "click": "home"}, lst, err, post=3000)
    # The snack shop's shelf (former YAML *_leave_lottery): its back arrow.
    gated(prefix + ".LeaveLottery", {"type": "And", "all_of": ["Is.Lottery"]},
          {"readings": [text("shelf", "Lbl.LotteryCards"), presence("back", "Pt.Back")],
           "when": {"all": [{"roi": "shelf", "contains": "集卡兑换"}, {"roi": "back", "not_empty": True}]}, "click": "back"}, lst, err)
    gated(prefix + ".LeaveVideoTalk", {"type": "And", "all_of": ["Read.VideoView", "Read.VideoLater"]},
          {"readings": [text("view", "Read.VideoView"), text("later", "Read.VideoLater")],
           "when": {"all": [{"roi": "view", "equals": "查看经营状况"}, {"roi": "later", "equals": "暂时不用"}]}, "click": "later"}, lst, err)
    close_hint(prefix + ".CloseHint", lst, err)
    gated(prefix + ".OpenHandbook", scr("city"), {"readings": [text("hud", "Read.Hud")], "when": {"roi": "hud", "contains": "快捷轮盘"}, "key": F2},
          lst, err, post=1500, max_hit=4)
    popups(prefix, lst, err)
    # A hot update after the first click runs 资源完整性校验 and 加载配置数据中,
    # then shows the title again (2026-11-11 02:53, resource R19916124 →
    # R20245314); three clicks were spent before it, so six are allowed.
    # The hint can turn into 加载配置数据中 between the screen check and the
    # step's own capture (2026-11-29 05:12, client 3.3.0): the step then
    # finds no 点击进入游戏 and goes back to the list, whose Wait outlasts
    # the loading, instead of stopping on a blocker.
    # 游戏数据已更新，请重新登录 (2026-12-10 05:14): 确定 returns to the title.
    # OCR splits the line at the comma on some frames, so the check reads
    # only its first half.
    gated(prefix + ".Relogin", scr("relogin"),
          {"readings": [text("page", "Lbl.Relogin"), text("ok", "Read.ReloginOK")],
           "when": {"all": [{"roi": "page", "contains": "游戏数据已更新"}, {"roi": "ok", "equals": "确定"}]}, "click": "ok"},
          lst, err, post=5000)
    gated(prefix + ".Enter", scr("title"), {"readings": [text("enter", "Read.Title")], "when": {"roi": "enter", "contains": "点击进入游戏"}, "click": "enter"},
          lst, lst, post=5000, max_hit=6)
    wait(prefix + ".Wait", lst, err, 40)
    blocked(prefix + ".Blocked", "unknown_screen", reason, lst)
    return lst, err


def handbook_entry():
    hb, hb_err = chain("HB", "HB.Done", "no handbook step matched: unfamiliar or ambiguous screen, or a step kept failing")
    entry("Handbook", hb, hb_err)
    done("HB.Done", scr("handbook_daily"))


def probe():
    """No input: checks the battery reading and the coffee card."""
    add({"name": "Probe", "recognition": scr("handbook_daily"),
         "action": {"type": "AliceSnapshot", "snapshot": {"id": "probe", "readings": [number("battery", "Read.Battery")]}},
         "next": refs(*[f"Probe.Col{c}" for c in COLS]), "timeout_ms": 5000})
    for c in COLS:
        add({"name": f"Probe.Col{c}", "recognition": {"type": "And", "all_of": [f"Col{c}.CoffeeOpen"]}, "action": {"type": "DoNothing"}, "post_delay_ms": 0})


def scan_probe():
    """ScanProbe: three wheel notches over the daily cards (neither a drag,
    the former YAML daily_card_scan through the console's swipe, nor the ">"
    arrow scrolled them on 2026-10-27), then stop on the handbook; observes
    the cards that moved out of view once their chores completed."""
    add({"name": "ScanProbe", "recognition": scr("handbook_daily"),
         "action": {"type": "Scroll", "target": {"rect": [790, 430, 20, 20]}, "dy": -360},
         "next": refs("ScanProbe.Seen"), "timeout_ms": 10000, "post_delay_ms": 1500, "max_hit": 1})
    # A snapshot saves the frame after the input (AliceScreen saves only on a
    # classification change).
    add({"name": "ScanProbe.Seen", "recognition": scr("handbook_daily"),
         "action": {"type": "AliceSnapshot", "snapshot": {"id": "scan", "readings": [number("battery", "Read.Battery")]}},
         "post_delay_ms": 0})


def skip_done(name, recognition):
    """A stage skipped on its observed complete card; the snapshot saves
    that handbook frame as evidence (no input)."""
    add({"name": name, "recognition": recognition,
         "action": {"type": "AliceSnapshot", "snapshot": {"id": "skip", "readings": [number("battery", "Read.Battery")]}},
         "post_delay_ms": 0})
