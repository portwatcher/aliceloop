"""Stage domain, part 1: the menu chain that passed live on 2026-10-26
(C → 桑多涅 (Q) → 圣遗物 → 替换 → 圣遗物推荐 → first set → 来源 → 传送), the
walk from the landing point to the door (finite W holds until the door's F
prompt; the 2026-10-26 run needed two 600 ms probes), the entrance panel
(highest level; condensed resin read twice), 单人挑战, 开始挑战, the
ley-line notice, and the walk to the pillar (F on 启动). Combat follows in
combat.py."""

from genshin import (ESC, F_KEY, KEY_C, KEY_Q, KEY_W, add, blocked, done, entry, gated, number, ocr, point, presence, refs,
                     scr, text, wait)

WORLD = {"roi": "party", "not_empty": True}
A_NAMES = ["DM.Teleport", "DM.Source", "DM.FirstSet", "DM.Recommend", "DM.Replace", "DM.ArtifactTab", "DM.Sandrone",
           "DM.OpenChar", "DM.A.Wait"]


def menus(after):
    """C to the domain detail's 传送; after the teleport `after` takes over."""
    ocr("Read.CharTitle", ".+", [110, 18, 230, 42])
    ocr("Read.TitleSandrone", "桑多", [110, 18, 230, 42])
    point("Pt.FirstSet", 775, 110)      # the first recommended set's icon (2026-10-26: 775,109)
    ocr("Read.SourceDomain", "秘境", [605, 790, 420, 50])
    lst, err = refs(*A_NAMES), refs("DM.A.Blocked")
    gated("DM.OpenChar", scr("world"), {"readings": [text("party", "Read.Party")], "when": WORLD, "key": KEY_C},
          lst, err, post=2500, max_hit=1)
    # The top bar's avatars shift with the selection (2026-10-27: 443 with
    # the third selected, 476 with the first), so Q (the bar's own key for
    # the previous character) steps back to 桑多涅, slot 1.
    gated("DM.Sandrone", {"type": "And", "all_of": ["Sig.Character"]},
          {"readings": [text("title", "Read.CharTitle")],
           "when": {"all": [{"roi": "title", "contains": "元素"}, {"roi": "title", "not_contains": "桑多"}]},
           "key": KEY_Q}, lst, err, post=1500, max_hit=4)
    gated("DM.ArtifactTab", {"type": "And", "all_of": ["Sig.Character", "Read.TitleSandrone"]},
          {"readings": [text("title", "Read.CharTitle"), text("tab", "Lbl.MenuArtifact")],
           "when": {"all": [{"roi": "title", "contains": "桑多"}, {"roi": "tab", "contains": "圣遗物"}]}, "click": "tab"},
          lst, err, post=1500, max_hit=2)
    gated("DM.Replace", {"type": "And", "all_of": ["Sig.Character", "Read.TitleSandrone", "Lbl.ArtifactReplace"]},
          {"readings": [text("title", "Read.CharTitle"), text("replace", "Lbl.ArtifactReplace")],
           "when": {"all": [{"roi": "title", "contains": "桑多"}, {"roi": "replace", "equals": "替换"}]}, "click": "replace"},
          lst, err, post=2000, max_hit=2)
    gated("DM.Recommend", scr("artifact_inventory"),
          {"readings": [text("rec", "Lbl.Recommend")], "when": {"roi": "rec", "equals": "圣遗物推荐"}, "click": "rec"},
          lst, err, post=1500, max_hit=2)
    gated("DM.FirstSet", scr("artifact_recommend"),
          {"readings": [text("panel", "Lbl.RecommendPanel"), presence("icon", "Lbl.FirstSetIcon"), presence("set", "Pt.FirstSet")],
           "when": {"all": [{"roi": "panel", "contains": "推荐套装搭配"}, {"roi": "icon", "not_empty": True},
                            {"roi": "set", "not_empty": True}]},
           "click": "set"}, lst, err, post=1500, max_hit=2)
    gated("DM.Source", scr("set_detail"),
          {"readings": [text("source", "Lbl.Source"), text("domain", "Read.SourceDomain")],
           "when": {"all": [{"roi": "source", "equals": "来源"}, {"roi": "domain", "contains": "秘境"}]}, "click": "domain"},
          lst, err, post=3000, max_hit=2)
    gated("DM.Teleport", scr("map_domain"),
          {"readings": [text("rewards", "Lbl.DomainRewards"), text("go", "Lbl.Teleport")],
           "when": {"all": [{"roi": "rewards", "contains": "奖励"}, {"roi": "go", "equals": "传送"}]}, "click": "go"},
          after, err, post=8000, max_hit=2)  # a first 传送 click went unanswered twice on 2026-10-27; the panel stays, so click once more
    wait("DM.A.Wait", lst, err, 20)
    blocked("DM.A.Blocked", "unknown_screen", "domain: no menu step toward the recommended set's source matched", lst)


def door():
    """From the landing point to the domain door; F opens the entrance."""
    lst, err = refs("DM.Door", "DM.ToDoor", "DM.B.Wait"), refs("DM.B.Blocked")
    gated("DM.Door", {"type": "And", "all_of": ["Sig.World", "Read.Prompt"]},
          {"readings": [text("party", "Read.Party"), text("prompt", "Read.Prompt")],
           "when": {"all": [WORLD, {"roi": "prompt", "not_empty": True}]}, "key": F_KEY},
          refs("DM.Entrance", "DM.EntranceResin", "DM.NoResin", "DM.C.Wait"), err, post=3000, max_hit=1)
    gated("DM.ToDoor", scr("world"), {"readings": [text("party", "Read.Party")], "when": WORLD, "key": KEY_W, "hold_ms": 600},
          lst, err, post=600, max_hit=8)
    wait("DM.B.Wait", lst, err, 30)
    blocked("DM.B.Blocked", "unknown_screen", "domain: the door's prompt was not reached within eight 600 ms steps", lst)
    return lst


def entrance(fight):
    """Entrance panel → party → notice → pillar; `fight` takes over after 启动."""
    # The condensed count in the entrance's top bar. 2026-10-28 03:04: a lone "1" was never detected (the detector boxed
    # only "88/200" and "+"; "3" had been at [1263,31,14,17]), so both crops
    # are recognition-only over the count, non-digits stripped; a wrong
    # read makes them disagree.
    digits = [[r"[^0-9]", ""]]
    for name, r in (("Read.Condensed", [1250, 23, 42, 34]), ("Read.Condensed2", [1255, 26, 32, 28])):
        ocr(name, r"^\d+$", r, only_rec=True, replace=digits)
    ocr("Read.EntranceResin", r"^\d+$", [1330, 18, 140, 34], replace=[[r"^(\d+)/\d+$", "$1"]])
    ocr("Read.LevelTitle", "秘境", [1055, 112, 400, 46])
    ocr("Read.StartPrompt", "^启动$", [960, 415, 330, 55])
    add({"name": "Dm.CondensedAgree", "recognition": {"type": "AliceCompare", "compare": {
        "left": number("condensed", "Read.Condensed"), "op": "eq", "right": number("condensed2", "Read.Condensed2")}},
        "action": {"type": "DoNothing"}})
    add({"name": "Dm.NoCondensed", "recognition": {"type": "AliceCompare", "compare": {
        "left": number("condensed", "Read.Condensed"), "op": "eq", "value": "0"}}, "action": {"type": "DoNothing"}})
    # Original resin for a 40-resin claim once the condensed is spent (the
    # owner's rule: 40-resin claims while resin >= 40, IV only).
    add({"name": "Dm.HasCondensed", "recognition": {"type": "AliceCompare", "compare": {
        "left": number("condensed", "Read.Condensed"), "op": "gte", "value": "1"}}, "action": {"type": "DoNothing"}})
    for name, op, value in (("Dm.ResinOK", "gte", "40"), ("Dm.ResinLow", "lte", "39")):
        add({"name": name, "recognition": {"type": "AliceCompare", "compare": {
            "left": number("resin", "Read.EntranceResin"), "op": op, "value": value}}, "action": {"type": "DoNothing"}})
    lst = refs("DM.Entrance", "DM.EntranceResin", "DM.Pillar", "DM.Notice", "DM.Start", "DM.PickIV", "DM.Solo", "DM.SoloResin", "DM.WalkIn",
               "DM.C.Wait")
    err = refs("DM.C.Blocked")
    # The entrance opened by F: record the condensed count (two crops agree).
    add({"name": "DM.Entrance", "recognition": {"type": "And", "all_of": ["Sig.DomainEntrance", "Dm.CondensedAgree"]},
         "action": {"type": "AliceSnapshot", "snapshot": {"id": "entrance", "readings": [
             number("condensed", "Read.Condensed"), number("resin", "Read.EntranceResin")]}},
         "next": refs("DM.NoResin", "DM.PickIV", "DM.Solo", "DM.SoloResin"), "on_error": err, "timeout_ms": 20000, "post_delay_ms": 0, "max_hit": 1})
    # No condensed entry to read (hidden at 0 like the result page's, or
    # unreadable): the original resin decides.
    add({"name": "DM.EntranceResin", "recognition": {"type": "And", "all_of": ["Sig.DomainEntrance", "Dm.ResinOK"]},
         "action": {"type": "AliceSnapshot", "snapshot": {"id": "entrance_resin", "readings": [number("resin", "Read.EntranceResin")]}},
         "next": refs("DM.PickIV", "DM.SoloResin"), "on_error": err, "timeout_ms": 20000, "post_delay_ms": 0, "max_hit": 1})
    # The entrance remembers the last level: the IV row (推荐队伍等级 90,
    # 2026-10-27 20:10 frame) is clicked when the title shows another.
    ocr("Read.Level90", r"^推荐队伍等级\s*90$", [40, 430, 260, 40])
    gated("DM.PickIV", {"type": "And", "all_of": ["Sig.DomainEntrance", "Read.Level90"]},
          {"readings": [text("row", "Read.Level90"), text("level", "Read.LevelTitle")],
           "when": {"all": [{"roi": "row", "contains": "90"}, {"roi": "level", "contains": "秘境"}, {"roi": "level", "not_contains": "IV"}]}, "click": "row"},
          lst, refs("DM.Solo", "DM.SoloResin", "DM.C.Wait"), post=1500, max_hit=2)  # IV already shown: straight to 单人挑战 (21:39: Solo ran first and its refusal blocked the run)
    # Nothing to claim with: stop at the entrance without entering.
    done("DM.NoResin", {"type": "And", "all_of": ["Sig.DomainEntrance", "Dm.CondensedAgree", "Dm.NoCondensed", "Dm.ResinLow"]})
    # The highest level is preselected (2026-10-26: 花筵 IV, the last row).
    gated("DM.Solo", {"type": "And", "all_of": ["Sig.DomainEntrance", "Dm.CondensedAgree", "Dm.HasCondensed"]},  # Maa takes the first hit: a 0 must fall through to DM.SoloResin
          {"readings": [text("level", "Read.LevelTitle"), text("solo", "Lbl.Solo"), number("condensed", "Read.Condensed")],
           "when": {"all": [{"roi": "level", "contains": "IV"}, {"roi": "solo", "equals": "单人挑战"}, {"roi": "condensed", "min": 1}]},
           "click": "solo"}, lst, err, post=2500, max_hit=1)
    gated("DM.SoloResin", {"type": "And", "all_of": ["Sig.DomainEntrance", "Dm.ResinOK"]},
          {"readings": [text("level", "Read.LevelTitle"), text("solo", "Lbl.Solo"), number("resin", "Read.EntranceResin")],
           "when": {"all": [{"roi": "level", "contains": "IV"}, {"roi": "solo", "equals": "单人挑战"}, {"roi": "resin", "min": 40}]},
           "click": "solo"}, lst, err, post=2500, max_hit=1)
    gated("DM.Start", scr("party_setup"),
          {"readings": [text("start", "Lbl.StartChallenge"), text("team", "Lbl.QuickTeam")],
           "when": {"all": [{"roi": "start", "equals": "开始挑战"}, {"roi": "team", "equals": "快速编队"}]}, "click": "start"},
          lst, err, post=6000, max_hit=1)
    gated("DM.Notice", scr("ley_notice"),
          {"readings": [text("notice", "Lbl.LeyNotice"), text("close", "Lbl.CloseAnywhere")],
           "when": {"all": [{"roi": "notice", "equals": "地脉异常"}, {"roi": "close", "contains": "关闭"}]}, "click": "close"},
          lst, err, post=1500, max_hit=2)
    gated("DM.Pillar", {"type": "And", "all_of": ["Sig.World", "Read.StartPrompt"]},
          {"readings": [text("party", "Read.Party"), text("start", "Read.StartPrompt")],
           "when": {"all": [WORLD, {"roi": "start", "equals": "启动"}]}, "key": F_KEY},
          fight, err, post=1500, max_hit=1)
    # Inside, the pillar is straight ahead of the spawn point (2026-10-26).
    gated("DM.WalkIn", scr("world"), {"readings": [text("party", "Read.Party")], "when": WORLD, "key": KEY_W, "hold_ms": 600},
          lst, err, post=600, max_hit=12)
    wait("DM.C.Wait", lst, err, 40)
    # The task book's rule: after two failed challenges at one level, one
    # level lower (IV → III, recommended level 80). DomainDoorIII selects the
    # III row by its 推荐队伍等级80 text, then 单人挑战 on the III panel.
    ocr("Read.Level80", "^推荐队伍等级80$", [40, 340, 260, 40])
    l3 = refs("DM.EntranceIII", "DM.Pillar", "DM.Notice", "DM.Start", "DM.SoloIII", "DM.PickIII", "DM.WalkIn", "DM.C3.Wait")
    add({"name": "DM.EntranceIII", "recognition": {"type": "And", "all_of": ["Sig.DomainEntrance", "Dm.CondensedAgree"]},
         "action": {"type": "AliceSnapshot", "snapshot": {"id": "entrance", "readings": [
             number("condensed", "Read.Condensed"), number("resin", "Read.EntranceResin")]}},
         "next": refs("DM.NoResin", "DM.SoloIII", "DM.PickIII"), "on_error": err, "timeout_ms": 20000, "post_delay_ms": 0, "max_hit": 1})
    gated("DM.PickIII", {"type": "And", "all_of": ["Sig.DomainEntrance", "Read.Level80"]},
          {"readings": [text("row", "Read.Level80"), text("level", "Read.LevelTitle")],
           "when": {"all": [{"roi": "row", "equals": "推荐队伍等级80"}, {"roi": "level", "contains": "IV"}]}, "click": "row"},
          l3, err, post=1500, max_hit=1)
    gated("DM.SoloIII", {"type": "And", "all_of": ["Sig.DomainEntrance", "Dm.CondensedAgree"]},
          {"readings": [text("level", "Read.LevelTitle"), text("solo", "Lbl.Solo"), number("condensed", "Read.Condensed")],
           "when": {"all": [{"roi": "level", "contains": "秘境"}, {"roi": "level", "not_contains": "IV"}, {"roi": "solo", "equals": "单人挑战"},
                            {"roi": "condensed", "min": 1}]},
           "click": "solo"}, l3, err, post=2500, max_hit=1)
    wait("DM.C3.Wait", l3, err, 40)
    entry("DomainEnterIII", l3, err)  # the entrance already remembers III
    # CloseEntrance: ESC on an entrance left open (DM.NoResin ends there).
    x_list = refs("DM.X.Out", "DM.X.Esc", "DM.X.Wait")
    entry("CloseEntrance", x_list, err)
    gated("DM.X.Esc", {"type": "And", "all_of": ["Sig.DomainEntrance"]}, {"readings": [text("solo", "Lbl.Solo")],
          "when": {"roi": "solo", "equals": "单人挑战"}, "key": ESC}, x_list, err, post=2000, max_hit=2)
    done("DM.X.Out", scr("world"))
    wait("DM.X.Wait", x_list, err, 20)
    blocked("DM.C.Blocked", "unknown_screen", "domain: no entry step matched (entrance, party, notice or the 启动 prompt)", lst)
    return lst


def leave(lst, err):
    """ESC in a running challenge asks 退出秘境; 确认 leaves."""
    ocr("Read.ExitAsk", "退出秘境", [300, 150, 1000, 400])
    gated("DM.ExitAsk", {"type": "And", "all_of": ["Sig.World", "Read.Timer"]},
          {"readings": [text("party", "Read.Party"), text("timer", "Read.Timer")],
           "when": {"all": [WORLD, {"roi": "timer", "contains": ":"}]}, "key": ESC}, lst, err, post=1000, max_hit=2)
    gated("DM.ExitConfirm", scr("confirm_dialog"),
          {"readings": [text("ask", "Read.ExitAsk"), text("confirm", "Lbl.Confirm")],
           "when": {"all": [{"roi": "ask", "contains": "退出秘境"}, {"roi": "confirm", "equals": "确认"}]}, "click": "confirm"},
          lst, err, post=6000, max_hit=2)


def build(fight):
    door_list = door()
    # Domain ends on the landing point; DomainDoor continues from there.
    menus(refs("DM.Landed", "DM.L.Wait"))
    add({"name": "DM.Landed", "recognition": scr("world"), "action": {"type": "AliceSnapshot", "snapshot": {"id": "landed", "readings": [
        number("hp", "Read.HpCur")]}}, "post_delay_ms": 0})
    wait("DM.L.Wait", refs("DM.Landed", "DM.L.Wait"), refs("DM.A.Blocked"), 40)
    inside = entrance(fight)
    entry("Domain", refs(*A_NAMES), refs("DM.A.Blocked"))
    entry("DomainDoor", door_list, refs("DM.B.Blocked"))
    lst3 = refs("DM.DoorIII", "DM.ToDoorIII", "DM.B3.Wait")
    gated("DM.DoorIII", {"type": "And", "all_of": ["Sig.World", "Read.Prompt"]},
          {"readings": [text("party", "Read.Party"), text("prompt", "Read.Prompt")],
           "when": {"all": [WORLD, {"roi": "prompt", "not_empty": True}]}, "key": F_KEY},
          refs("DM.EntranceIII", "DM.C3.Wait"), refs("DM.B.Blocked"), post=3000, max_hit=1)
    gated("DM.ToDoorIII", scr("world"), {"readings": [text("party", "Read.Party")], "when": WORLD, "key": KEY_W, "hold_ms": 600},
          lst3, refs("DM.B.Blocked"), post=600, max_hit=8)
    wait("DM.B3.Wait", lst3, refs("DM.B.Blocked"), 30)
    entry("DomainDoorIII", lst3, refs("DM.B.Blocked"))
    entry("DomainEnter", refs("DM.Entrance", "DM.EntranceResin", "DM.NoResin", *[r["node"] for r in inside if r["node"] != "DM.EntranceResin"]),
          refs("DM.C.Blocked"))
