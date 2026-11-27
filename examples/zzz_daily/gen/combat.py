"""Stage combat (former YAML battery recipe): from the handbook's training tab to
Combat Simulation → Basic Materials (丁尼 reward), card setup, 出战, the
former YAML fixed combo gated on the agent HP text containing "/", the result
screen, and again until the observed battery is below 20. Each enemy card
costs 20 battery."""

from handbook import POPUPS, chain, popups
from zzz import KEY_E, LMB, R_MENU, RMB, SPACE, add, blocked, classify, color, combo, done, entry, gated, number, ocr, point, presence, refs, scr, screen, text, wait

# A full battery plus the coffee is 320, sixteen fights of 20 (2026-11-02: 240,
# coffee to 320, and 完成's old limit of 10 stopped the eleventh). Every step
# taken once per fight shares this limit, with room above sixteen.
MAX_FIGHTS = 30


def build():
    add({"name": "Is.SimSetup", "recognition": scr("sim_setup"), "action": {"type": "DoNothing"}})
    ocr("Read.TrainingTab", "^训练$", [461, 86, 640, 72])  # former YAML handbook_tabs ROI
    # A result left over from an earlier process has no snapshot: leave it
    # with 完成 (no verification claimed); after a fight, f_list verifies.
    g_names = ["CB.CloseRename", "CB.FinishSetup", "CB.Complete", "CB.Fight", "CB.Snap", "CB.Ed.Save", "CB.Ed.Remove5", "CB.Ed.Remove4", "CB.Ed.Remove3", "CB.Ed.Remove2", "CB.Edit", "CB.Next", "CB.Bounty", "CB.ConfirmTeleport", "CB.Basic", "CB.Sim", "CB.Training", *[f"CB.G{s}" for s in POPUPS], "CB.G.Wait"]
    # A guard reading can miss once on a fresh frame (2026-10-30 03:19: 下一步
    # read empty on the setup page while the screen itself matched it); an
    # error first rescans the list a few times before it is a blocker.
    g_list, g_err = refs(*g_names), refs("CB.G.Blocked")
    a_list, a_err = chain("CB.A", ["CB.Training"], "combat: the handbook was not reached")
    entry("Combat", g_list + a_list, a_err)
    gated("CB.Training", scr("handbook_daily"),
          {"readings": [text("page", "Sig.Handbook"), text("tab", "Read.TrainingTab")],
           "when": {"all": [{"roi": "page", "contains": "今日最大活跃度"}, {"roi": "tab", "equals": "训练"}]}, "click": "tab"},
          g_list, g_err, post=1500, max_hit=2)
    # Training tab (observed 2026-10-27): 请选择特训目标, left menu 实战模拟室
    # (former YAML select_combat_simulation).
    ocr("Read.SimMenu", "^实战模拟室$", [100, 300, 200, 60])
    gated("CB.Sim", scr("handbook_training"),
          {"readings": [text("page", "Sig.Training"), text("sim", "Read.SimMenu")],
           "when": {"all": [{"roi": "page", "contains": "请选择特训目标"}, {"roi": "sim", "equals": "实战模拟室"}]}, "click": "sim"},
          g_list, g_err, post=1500, max_hit=2)
    # Combat Simulation list (observed 2026-10-27): 养成材料; the first row
    # 基础材料 (20-100) with its own 前往 (former YAML point 1474,477).
    # An event banner above the rows (「数据悬赏」, 2026-11-28) moves the
    # row 62 px down, so both crops span the row with and without it; the
    # second row's 前往 stays below the taller crop.
    ocr("Read.BasicRow", "^基础材料$", [340, 245, 220, 105])
    ocr("Read.BasicGo", "^前往$", [890, 298, 185, 105])
    gated("CB.Basic", scr("sim_list"),
          {"readings": [text("row", "Read.BasicRow"), text("go", "Read.BasicGo")],
           "when": {"all": [{"roi": "row", "equals": "基础材料"}, {"roi": "go", "equals": "前往"}]}, "click": "go"},
          g_list, g_err, post=2500, max_hit=2)
    gated("CB.ConfirmTeleport", scr("teleport_confirm"),
          {"readings": [text("ask", "Read.TeleportAsk"), text("confirm", "Read.Confirm")],
           "when": {"all": [{"roi": "ask", "contains": "是否立即传送"}, {"roi": "confirm", "equals": "确认"}]}, "click": "confirm"},
          g_list, g_err, post=6000, max_hit=2)
    # Card setup (observed 2026-10-27; 前往 lands here directly, no VR
    # console): enemy cards above, saved templates below (调查专项, 音擎专项,
    # 赏金专项 = the 丁尼 coin, 镀剂专项), 随机敌人, 自动战斗 (never: avoid),
    # the battery/cost ratio "400/40" and 下一步.
    ocr("Read.Bounty", "^赏金专项$", [60, 470, 1160, 50])  # small crops misread (员金专项)
    # Select 赏金专项 only while another template carries the pencil: tapping
    # the selected one opens 模板重命名 (observed 2026-10-27, attempt 31).
    for i, x in enumerate((263, 493, 948, 1178), 1):
        color(f"Template{i}.Selected", [x - 10, 493, 20, 20], [220, 220, 220], [255, 255, 255], 50)
    combo("Other.Selected", "Or", [f"Template{i}.Selected" for i in (1, 2, 3, 4)])
    gated("CB.Bounty", {"type": "And", "all_of": ["Is.SimSetup", "Other.Selected"]},
          {"readings": [text("next", "Lbl.SetupNext"), text("bounty", "Read.Bounty"), presence("other", "Other.Selected")],
           "when": {"all": [{"roi": "next", "equals": "下一步"}, {"roi": "bounty", "equals": "赏金专项"}, {"roi": "other", "not_empty": True}]},
           "click": "bounty"},
          g_list, g_err, post=1500, max_hit=3)
    # 模板重命名 (template rename) opened by mistake: its red X, nothing typed.
    ocr("Read.Rename", "^模板重命名$", R_MENU)
    add({"name": "Pt.RenameClose", "recognition": {"type": "DirectHit", "roi": [825, 237, 12, 12]}, "action": {"type": "DoNothing"}})
    gated("CB.CloseRename", {"type": "And", "all_of": ["Read.Rename"]},
          {"readings": [text("title", "Read.Rename"), presence("close", "Pt.RenameClose")],
           "when": {"all": [{"roi": "title", "equals": "模板重命名"}, {"roi": "close", "not_empty": True}]}, "click": "close"},
          g_list, g_err, post=1500, max_hit=3)
    # The selected template carries a pencil icon (measured 77 white pixels
    # on the selected 赏金专项, 0 otherwise): 赏金专项's five cards cost 100.
    color("Bounty.Selected", [708, 493, 20, 20], [220, 220, 220], [255, 255, 255], 50)
    # The battery/cost ratio right of its icon. Both crops exclude the icon
    # (2026-10-25: "4 39/40"); a tighter crop misread 400/100 as 406/100 on
    # 2026-10-27, so two crops must agree. Replace keeps one side only of a
    # complete ratio; anything else stays unparsable and fails closed.
    ratio = r"^(\d+)/(\d+)$"
    for name, r in (("Read.CbBattery", [1000, 660, 80, 50]), ("Read.CbBattery2", [995, 655, 90, 60])):
        ocr(name, r"^\d+$", r, replace=[[ratio, "$1"]])
    ocr("Read.CbCost", r"^\d+$", [1000, 660, 80, 50], replace=[[ratio, "$2"]])
    add({"name": "Cb.Agree", "recognition": {"type": "AliceCompare", "compare": {
        "left": number("battery", "Read.CbBattery"), "op": "eq", "right": number("battery2", "Read.CbBattery2")}},
        "action": {"type": "DoNothing"}})
    affordable = {"any": [{"all": [{"roi": "battery", "min": n}, {"roi": "cost", "min": n, "max": n}]} for n in (100, 80, 60, 40, 20)]}
    gated("CB.Next", {"type": "And", "all_of": ["Is.SimSetup", "Bounty.Selected", "Cb.Agree"]},
          {"readings": [text("next", "Lbl.SetupNext"), text("bounty", "Read.Bounty"), presence("selected", "Bounty.Selected"),
                        number("battery", "Read.CbBattery"), number("cost", "Read.CbCost")],
           "when": {"all": [{"roi": "next", "equals": "下一步"}, {"roi": "bounty", "equals": "赏金专项"},
                            {"roi": "selected", "not_empty": True}, affordable]}, "click": "next"},
          g_list, g_err, post=2000, max_hit=MAX_FIGHTS)
    # Partial stage, ported from the former YAML open_partial_stage_editor,
    # remove_*_card and save_partial_stage (1080p taps calibrated 2026-10-25;
    # live again 2026-10-29 02:51 with 20 battery against the 100 template):
    # when the selected 赏金专项 costs more than the battery, the first enemy
    # card opens the editor (保存方案 shown, the ratio still read by the
    # setup crops), the selected cards are removed from the bottom up while
    # the cost exceeds the battery, and 保存方案 saves an affordable set.
    ocr("Read.Save", "^保存方案$", R_MENU)
    combo("Sig.SimEditor", "And", ["Read.Save"]); screen("sim_editor", "Sig.SimEditor")
    # The editor's 电量消耗 ratio sits further left than the setup's ("22/100"
    # at x 962-1020, y 678-695 on 2026-10-29 02:59; the setup crops cut it
    # and read 00 against 100), so it has its own two crops.
    for name, r in (("Read.EdBattery", [940, 662, 100, 48]), ("Read.EdBattery2", [935, 657, 110, 58])):
        ocr(name, r"^\d+$", r, replace=[[ratio, "$1"]])
    ocr("Read.EdCost", r"^\d+$", [940, 662, 100, 48], replace=[[ratio, "$2"]])
    add({"name": "Ed.Agree", "recognition": {"type": "AliceCompare", "compare": {
        "left": number("battery", "Read.EdBattery"), "op": "eq", "right": number("battery2", "Read.EdBattery2")}},
        "action": {"type": "DoNothing"}})
    # Recognized before the guard, so an unaffordable cost never reaches the
    # save step's guard (a false guard is an error, 2026-10-29 03:09) and an
    # affordable one never reaches a removal.
    for name, op in (("Ed.Short", "lt"), ("Ed.Enough", "gte")):
        add({"name": name, "recognition": {"type": "AliceCompare", "compare": {
            "left": number("battery", "Read.EdBattery"), "op": op, "right": number("cost", "Read.EdCost")}},
            "action": {"type": "DoNothing"}})
    add({"name": "Cb.Short", "recognition": {"type": "AliceCompare", "compare": {
        "left": number("battery", "Read.CbBattery"), "op": "lt", "right": number("cost", "Read.CbCost")}},
        "action": {"type": "DoNothing"}})
    unaffordable = {"any": [{"all": [{"roi": "battery", "min": 20, "max": hi}, {"roi": "cost", "min": lo}]}
                            for hi, lo in ((99, 100), (79, 80), (59, 60), (39, 40))]}
    point("Pt.EdOpen", 280, 435)
    gated("CB.Edit", {"type": "And", "all_of": ["Is.SimSetup", "Bounty.Selected", "Cb.Agree", "Cb.Short"]},
          {"readings": [text("next", "Lbl.SetupNext"), presence("card", "Pt.EdOpen"),
                        number("battery", "Read.CbBattery"), number("cost", "Read.CbCost")],
           "when": {"all": [{"roi": "next", "equals": "下一步"}, {"roi": "card", "not_empty": True}, unaffordable]}, "click": "card"},
          g_list, g_err, post=1500, max_hit=3)
    for n, y, hi, lo in ((5, 810, 99, 100), (4, 657, 79, 80), (3, 502, 59, 60), (2, 345, 39, 40)):
        point(f"Pt.EdCard{n}", 352, y)
        gated(f"CB.Ed.Remove{n}", {"type": "And", "all_of": ["Read.Save", "Ed.Agree", "Ed.Short"]},
              {"readings": [text("save", "Read.Save"), presence("card", f"Pt.EdCard{n}"),
                            number("battery", "Read.EdBattery"), number("cost", "Read.EdCost")],
               "when": {"all": [{"roi": "save", "equals": "保存方案"}, {"roi": "card", "not_empty": True},
                                {"roi": "battery", "min": 20, "max": hi}, {"roi": "cost", "min": lo, "max": lo + 19}]}, "click": "card"},
              g_list, g_list, post=800, max_hit=3)
    gated("CB.Ed.Save", {"type": "And", "all_of": ["Read.Save", "Ed.Agree", "Ed.Enough"]},
          {"readings": [text("save", "Read.Save"), number("battery", "Read.EdBattery"), number("cost", "Read.EdCost")],
           "when": {"all": [{"roi": "save", "equals": "保存方案"}, affordable]}, "click": "save"},
          g_list, g_list, post=1500, max_hit=3)
    # Squad (observed 2026-10-27): 战斗设置 / 预备编队 (never touched), the
    # same ratio further left, 出战 (former YAML deploy_squad).
    for name, r in (("Read.SqBattery", [985, 660, 95, 50]), ("Read.SqBattery2", [980, 655, 105, 60])):
        ocr(name, r"^\d+$", r, replace=[[ratio, "$1"]])
    ocr("Read.SqCost", r"^\d+$", [985, 660, 95, 50], replace=[[ratio, "$2"]])
    add({"name": "Sq.Agree", "recognition": {"type": "AliceCompare", "compare": {
        "left": number("battery", "Read.SqBattery"), "op": "eq", "right": number("battery2", "Read.SqBattery2")}},
        "action": {"type": "DoNothing"}})
    ocr("Read.Deploy", "^出战$", [1080, 660, 180, 60])
    # Battery and cost just before 出战, for the delta on the result screen.
    add({"name": "CB.Snap", "recognition": {"type": "And", "all_of": ["Is.Squad", "Sq.Agree"]},
         "action": {"type": "AliceSnapshot", "snapshot": {"id": "combat_before", "readings": [
             number("battery", "Read.SqBattery"), number("cost", "Read.SqCost")]}},
         "next": refs("CB.Deploy"), "on_error": g_err, "timeout_ms": 10000, "post_delay_ms": 0})
    gated("CB.Deploy", {"type": "And", "all_of": ["Is.Squad", "Sq.Agree"]},
          {"readings": [text("deploy", "Read.Deploy"), number("battery", "Read.SqBattery"), number("cost", "Read.SqCost")],
           "when": {"all": [{"roi": "deploy", "equals": "出战"}, affordable]}, "click": "deploy"},
          refs("CB.Fight", "CB.F.Wait"), g_err, post=3000, max_hit=MAX_FIGHTS)
    add({"name": "Is.Squad", "recognition": scr("sim_squad"), "action": {"type": "DoNothing"}})
    results(ratio, g_list, g_err)
    # Finish on the card setup: both crops agree and read below 20 (former YAML
    # finish_from_stage_setup).
    add({"name": "Cb.Low", "recognition": {"type": "AliceCompare", "compare": {
        "left": number("battery", "Read.CbBattery"), "op": "lt", "value": "20"}}, "action": {"type": "DoNothing"}})
    done("CB.FinishSetup", {"type": "And", "all_of": ["Is.SimSetup", "Cb.Agree", "Cb.Low"]})
    fight()
    popups("CB.G", g_list, g_err)
    wait("CB.G.Wait", g_list, g_err, 2 * MAX_FIGHTS)  # one wait per fight, on the load after 完成 (2026-11-02)
    blocked("CB.G.Blocked", "unknown_screen", "combat: no calibrated step matched (new screen observed; see the last frame)", g_list)


def fight():
    """The former YAML fixed combo as one observed macro, gated on the agent HP
    text containing "/" (former YAML combat_hp ROI) and repeated with a fresh
    frame between runs. The former YAML reflexes ride on it as watch items:
    SPACE on a gold flash (defensive assist, former YAML cooldown 650 ms), RMB
    on a red flash (dodge, 450 ms); the result screen's 完成 stops it. A
    reflex lands within a frame through the native driver (`run
    --native`, as the former YAML recipe ran) or Maa's own key events; the
    console path of the live run (one thing at a time, the flash seen
    between segments at best) was removed on 2026-10-28. Held
    inputs (W during the taps, the 750 ms LMB hold) stay taps. Added
    2026-10-27 after the Genshin rotation work; ran live 2026-10-29/30,
    where the owner saw almost no parry: the gold node hit 1–2 s gold
    effects on every frame (up to 70k px), and the 完成 OCR (77 ms) on
    every frame held the loop near 133 ms a frame (data fix: every_ms,
    then engine: min_rise, 2026-10-31). The macro's own SPACE is the
    party rotation; a parry it lands is luck.

    On the 2026-10-31 live night all 62 reflex frames of the ColorMatch
    flash nodes were false positives (arena scaffolding, damage numbers, our
    own effects, the result banner) and none was a real flash. The reflexes
    now read OneDragon's flash classifier (zzz_flash: none, red, yellow;
    ZenlessZoneZero-OneDragon, GPL-3.0, installed by `aliceloop runtime
    install`) over the whole frame: offline through Maa on the 195 frames of
    that night's first fight it named exactly the four real flashes (red on
    two, yellow on two) and nothing else (data fix: the recipe's
    recognition; the schema gained NeuralNetworkClassify for it)."""
    # The next macro starts as soon as the HP text is back: on the
    # 2026-10-31 14:48 live run the watch was off 4.6-7.9 s between macros
    # (72-84 % of a fight watched) and the first macro began up to 4 s after
    # the HUD, because CB.Verify and CB.Fight each waited for a whole screen
    # classification (~2-3 s, every catalog signature). CB.Fight now reads
    # its own signature only and runs first; CB.Verify reads the result's
    # signature before the full classification (data fix).
    f_list = refs("CB.Fight", "CB.Verify", "CB.F.Wait")
    f_err = refs("CB.F.Blocked")
    # The classifier decides on its top class alone: Maa softmaxes the
    # model's already softmaxed output, so a confident class reads about
    # 0.58 and a score threshold would only drop real flashes. A yellow
    # flash is the defensive assist window (SPACE), a red one an
    # unblockable attack (dodge). Each reflex saves its frame (AliceReflex).
    classify("Zz.Flash.Yellow", "zzz_flash", "yellow")
    classify("Zz.Flash.Red", "zzz_flash", "red")
    combo = []
    for keys, gap in (([LMB, LMB, LMB], 140), ([LMB], 100), ([KEY_E], 100), ([SPACE], 100), ([LMB, LMB, LMB], 140)):
        for k in keys:
            combo += [{"key": k}, {"wait_ms": gap}]
    gated("CB.Fight", {"type": "And", "all_of": ["Sig.Combat"]},
          {"readings": [text("hp", "Sig.Combat")], "when": {"roi": "hp", "contains": "/"}, "macro": combo,  # record_ms 250 was the 2026-10-31 calibration: two live runs showed the classifier on real flashes, so only reflex frames are kept now
           "watch": [{"node": "Zz.Flash.Yellow", "key": SPACE, "cooldown_ms": 650},
                     {"node": "Zz.Flash.Red", "key": RMB, "cooldown_ms": 450},
                     {"node": "Read.ResultDone", "every_ms": 600}], "repeat": 8},  # the result screen stays for seconds; its OCR (77 ms) on every frame halved the frame rate
          f_list, f_list, post=0, max_hit=3000, timeout=60000, pre=0)  # a one-card fight ends inside the macro: the HP text is gone on the next frame, which is the result's fade, not a blocker (2026-10-29 03:17)
    wait("CB.F.Wait", f_list, f_err, 600)
    blocked("CB.F.Blocked", "unknown_screen", "combat: no fight step matched (new screen observed; see the last frame)", f_list)


def results(ratio, g_list, g_err):
    """Result screen (observed 2026-10-27: 挑战结果, S rank, 125000 丁尼,
    300/100, 再来一次, 完成). The run counts only when the battery fell by the
    snapshot's cost (or cost - 1: one naturally regenerated point); then
    finish below 20, otherwise 完成 back to the card setup (former YAML
    return_to_stage_setup), where 赏金专项 is checked again."""
    add({"name": "Is.Result", "recognition": scr("sim_result"), "action": {"type": "DoNothing"}})
    for name, r in (("Read.RsBattery", [720, 660, 90, 50]), ("Read.RsBattery2", [715, 655, 100, 60])):
        ocr(name, r"^\d+$", r, replace=[[ratio, "$1"]])
    add({"name": "Rs.Agree", "recognition": {"type": "AliceCompare", "compare": {
        "left": number("battery", "Read.RsBattery"), "op": "eq", "right": number("battery2", "Read.RsBattery2")}},
        "action": {"type": "DoNothing"}})
    add({"name": "Rs.Low", "recognition": {"type": "AliceCompare", "compare": {
        "left": number("battery", "Read.RsBattery"), "op": "lt", "value": "20"}}, "action": {"type": "DoNothing"}})
    # Verified: then finish or 完成; a transient unknown frame is waited on.
    # (Separate node so a timeout here never reaches the delta fallbacks.)
    after = refs("CB.Verified")
    add({"name": "CB.Verified", "recognition": {"type": "DirectHit"}, "action": {"type": "DoNothing"},
         "next": refs("CB.Finish", "CB.Complete", "CB.R.Wait"), "on_error": refs("CB.R.Stuck"), "timeout_ms": 30000, "post_delay_ms": 0})
    wait("CB.R.Wait", refs("CB.Finish", "CB.Complete", "CB.R.Wait"), refs("CB.R.Stuck"), 600)
    blocked("CB.R.Stuck", "unknown_screen", "combat: after a verified result neither the finish nor 完成 matched", [])
    verify = [("CB.Verify", {"amount_roi": "cost", "sign": -1})] + [
        (f"CB.Verify.Regen{n}", {"value": str(1 - n)}) for n in (100, 80, 60, 40, 20)]
    for i, (name, delta) in enumerate(verify):
        err = refs(verify[i + 1][0]) if i + 1 < len(verify) else refs("CB.R.Blocked")
        add({"name": name, "recognition": {"type": "And", "all_of": ["Sig.SimResult", "Is.Result", "Rs.Agree"]} if i == 0 else {"type": "DirectHit"},
             "action": {"type": "AliceVerifyDelta", "verify_delta": {"readings": [number("battery", "Read.RsBattery")],
                        "checks": [{"snapshot": "combat_before", "roi": "battery", "equals": delta, "drift": "1"}]}},  # the battery regenerates 1 per 6 min during a fight
             "next": after, "on_error": err, "timeout_ms": 10000, "post_delay_ms": 0})
    blocked("CB.R.Blocked", "battery_delta", "combat: the result battery did not fall by the stage cost", [])
    done("CB.Finish", {"type": "And", "all_of": ["Is.Result", "Rs.Agree", "Rs.Low"]})
    gated("CB.Complete", scr("sim_result"),
          {"readings": [text("done", "Read.ResultDone"), number("battery", "Read.RsBattery")],
           "when": {"all": [{"roi": "done", "equals": "完成"}, {"roi": "battery", "min": 20}]}, "click": "done"},
          g_list, g_err, post=3000, max_hit=MAX_FIGHTS)
