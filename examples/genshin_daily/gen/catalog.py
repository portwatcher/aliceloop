"""The screen catalog, the Observe entry (classifies every frame, never
sends input) and Glance (classifies one frame and ends). Signatures are
ordinary OCR/And/Or nodes; exactly one hit names the screen, none is
`unknown`."""

from genshin import R_FULL, add, color, combo, ocr, refs, scr, screen, screens


def define():
    """Screens observed on the account's native frames (2026-10-26
    overnight evidence under .research/genshin-live) unless noted."""
    # World (also inside a domain): the party column and the chat hint, with
    # no 取消/确认 dialog over it.
    # The chat key's label; the key cap's left edge reads as "[" at times
    # ("[Enter" on 2026-10-28 02:50 failed Sig.World for 40 s and the walk
    # to the reward stopped), so the label only has to contain Enter.
    ocr("Lbl.Enter", "Enter", [20, 838, 130, 44])
    ocr("Lbl.Cancel", "^取消$", R_FULL)
    ocr("Lbl.Confirm", "^确认$", R_FULL)
    # A dialog dims the HUD: at least one inactive slot's number box must
    # read white (inverse nodes cannot be combined with And in Maa).
    combo("Slots.Lit", "Or", ["Slot1.Shown", "Slot2.Shown", "Slot3.Shown", "Slot4.Shown"])  # shown, lit or faded (2026-10-29 04:20)
    # The party column fades on its own while exploring (to 80 by 04:24 on
    # 2026-10-29, ten attacks later still faded), so the "no dialog over the
    # HUD" test is the chat key cap instead: 232-243 on the world whatever
    # the column's fade, 106 under a receipt, absent on the map.
    color("Enter.Bright", [72, 855, 51, 20], [180, 180, 180], [255, 255, 255], 300)
    combo("Sig.World", "And", ["Read.Party", "Lbl.Enter", "Enter.Bright"]); screen("world", "Sig.World")
    combo("Sig.Dialog", "And", ["Lbl.Cancel", "Lbl.Confirm"]); screen("confirm_dialog", "Sig.Dialog")
    # The title after a launch (2026-11-20 05:41: 开始游戏 over 点击进入, the
    # server button below); earlier nights clicked it from outside the recipe.
    # The 点击进入 hint pulses and fades out on some frames, so 开始游戏 alone
    # is the signature (both title frames, none of 45 sampled others). Client
    # 7.3.0 draws it about 25 px lower (y 437-482, 2027-01-01): the old crop
    # ended at y 462, cut the glyphs and read 开验戏, so it now spans both.
    ocr("Lbl.StartGame", "开始游戏", [680, 390, 240, 105])
    combo("Sig.Title", "And", ["Lbl.StartGame"]); screen("title", "Sig.Title")
    # After 开始游戏 (and a hot update, R49411577 → R49530578 on 2026-11-20)
    # the door: 点击进入 alone in a bar along the bottom.
    ocr("Lbl.DoorEnter", "^点击进入$", [680, 828, 240, 44]); screen("title_door", "Lbl.DoorEnter")
    # The welkin moon's claim page after login (2026-10-29 02:27: the blurred
    # world behind a medallion and the line 点击领取今日空月祝福奖励 at the
    # bottom); one click on the line yields the 获得 receipt.
    ocr("Lbl.Welkin", "点击领取今日空月祝福奖励", [540, 690, 520, 50]); screen("welkin", "Lbl.Welkin")
    # The crafting panel (title 合成 top left, any item): a stopped craft
    # leaves it open (2026-10-29 03:26).
    ocr("Lbl.CraftTitle", "^合成$", [100, 22, 80, 36]); screen("craft_panel", "Lbl.CraftTitle")
    # Map: original resin "92/200" in the top bar (the domain entrance shows
    # its own further right); a detail panel hides the bar.
    # A region label can sit behind the bar ("200/200 地", 2026-10-27);
    # [1030,18,140,44] read 24/200 as "17200" on a still map (2026-11-17
    # 21:06, the map never recognized), this crop reads all 14 saved maps.
    ocr("Lbl.MapResin", r"\d+/\d+", [1040, 22, 130, 36])
    ocr("Lbl.MapZoomPlus", ".", [20, 350, 40, 40])
    combo("Sig.Map", "And", ["Lbl.MapResin"]); screen("map", "Sig.Map")
    ocr("Lbl.Teleport", "^传送$", [1340, 810, 140, 55])
    ocr("Lbl.StatueTitle", "七天神像", [1230, 5, 260, 50])
    combo("Sig.MapStatue", "And", ["Lbl.Teleport", "Lbl.StatueTitle"]); screen("map_statue", "Sig.MapStatue")
    ocr("Lbl.DomainRewards", "可能获得奖励", [1200, 480, 200, 40])
    combo("Sig.MapDomain", "And", ["Lbl.Teleport", "Lbl.DomainRewards"]); screen("map_domain", "Sig.MapDomain")
    # Character screen (C): the left menu.
    for name, label in (("Attr", "属性"), ("Artifact", "圣遗物"), ("Data", "资料")):
        ocr(f"Lbl.Menu{name}", label, [80, 95, 180, 345])
    ocr("Lbl.ArtifactReplace", "^替换$", [1395, 815, 90, 40])
    combo("Sig.Character", "And", ["Lbl.MenuAttr", "Lbl.MenuArtifact", "Lbl.MenuData"]); screen("character", "Sig.Character")
    # Artifact inventory (替换), its recommendation panel, and a set detail.
    # The button reads 套装筛选生效中 while a set filter is active (2026-11-01).
    ocr("Lbl.SetFilter", "^套装筛选", [180, 812, 130, 42])
    ocr("Lbl.Recommend", "^圣遗物推荐$", [1225, 16, 140, 34])
    combo("Sig.Inventory", "And", ["Lbl.SetFilter", "Lbl.Recommend"]); screen("artifact_inventory", "Sig.Inventory")
    ocr("Lbl.RecommendPanel", "推荐套装搭配", [725, 22, 170, 46])
    ocr("Lbl.SetTitle", "^圣遗物套装$", [600, 125, 150, 40])
    # The recommendation panel alone: its first row's orange set icon (386
    # of 1600 pixels; the set detail covers it: 73).
    color("Lbl.FirstSetIcon", [755, 90, 40, 40], [170, 110, 30], [230, 175, 110], 250)
    combo("Sig.Recommend", "And", ["Lbl.SetFilter", "Lbl.RecommendPanel", "Lbl.FirstSetIcon"]); screen("artifact_recommend", "Sig.Recommend")
    ocr("Lbl.Source", "^来源$", [605, 748, 110, 42])
    combo("Sig.SetDetail", "And", ["Lbl.SetTitle", "Lbl.Source"]); screen("set_detail", "Sig.SetDetail")
    # Domain entrance panel, party setup, the ley-line notice.
    ocr("Lbl.DomainEntrance", "^秘境入口$", [100, 12, 140, 42])
    ocr("Lbl.Solo", "^单人挑战$", [1365, 818, 160, 48])
    combo("Sig.DomainEntrance", "And", ["Lbl.DomainEntrance", "Lbl.Solo"]); screen("domain_entrance", "Sig.DomainEntrance")
    ocr("Lbl.StartChallenge", "^开始挑战$", [1345, 820, 160, 50])
    ocr("Lbl.QuickTeam", "^快速编队$", [1055, 820, 160, 50])
    combo("Sig.PartySetup", "And", ["Lbl.StartChallenge", "Lbl.QuickTeam"]); screen("party_setup", "Sig.PartySetup")
    ocr("Lbl.LeyNotice", "^地脉异常$", [670, 325, 200, 60])
    ocr("Lbl.CloseAnywhere", "关闭$", [600, 520, 500, 80])
    combo("Sig.LeyNotice", "And", ["Lbl.LeyNotice", "Lbl.CloseAnywhere"]); screen("ley_notice", "Sig.LeyNotice")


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
    # Glance: one classification (its frame is saved as the first
    # transition), then the run ends. Its long timeout (renewed through
    # on_error until the run's --timeout) lets the first
    # capture wait for the elevated helper's permission prompt.
    once = [{"node": "Glance." + s["name"]} for s in screens] + [{"node": "Glance.unknown"}]
    add({"name": "Glance", "recognition": {"type": "DirectHit"}, "action": {"type": "DoNothing"},
         "next": once, "on_error": refs("Glance"), "timeout_ms": 3600 * 1000, "post_delay_ms": 0})
    for s in [x["name"] for x in screens] + ["unknown"]:
        add({"name": "Glance." + s, "recognition": scr(s), "action": {"type": "DoNothing"}, "post_delay_ms": 0})
