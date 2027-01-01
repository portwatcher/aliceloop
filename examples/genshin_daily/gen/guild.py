"""Stage 10 (the guild): the walk from the Mondstadt city waypoint to
Katheryne at the 冒险家协会, then her rewards. All of it passed live on
2026-11-15 between 05:59 and 06:13.

- `ToGuild`: from the commission page `Commission` leaves open, ESC, then
  the same region route as `ToMondstadt` (M → 地图 → 蒙德 → the gate's pin →
  传送锚点 → 传送). The manifest skips it, and every guild entry after it,
  while that page reads 今日奖励已领取 (`Gd.Nothing`): the day's bonus is
  collected and the expeditions with it.
- `GuildWalk`: dead reckoning along BetterGI's route to her, then her name
  tag is aimed at and W strides close in until the F 凯瑟琳 prompt.
- `GuildTalk`, `GuildDaily`, `GuildExpedition`, `GuildLeave`: her menu, the
  每日委托 bonus and the expeditions (全部领取, 再次派遣) while each option is
  orange, 再见.
- `GuildCheck`: the commission page reads 今日奖励已领取 (task book 10.4).
"""

from bench import reckon
from genshin import ESC, F1, F_KEY, KEY_1, KEY_S, KEY_W, MMB, SPACE, add, blocked, color, combo, done, entry, gated, number, ocr, refs, scr, screen, text, wait

WORLD = {"roi": "party", "not_empty": True}

# BetterGI's own route to Katheryne (better-genshin-impact,
# GameTask/Common/Element/Assets/Json/冒险家协会_蒙德.json, used by its
# GoToAdventurersGuildTask; an external reference, read here, never
# vendored): teleport (-867.69, 2281.37) → (-882.15, 2262.40) → (-911.31,
# 2240.56) → (-913.51, 2232.67), x growing west and y north in metres. The
# community scripts (AutoCatherine, 一条龙领奖) share its first two points.
# BetterGI localizes on the minimap, so its teleport point is only the
# waypoint to pick; dead reckoning needs the landing point, which is the
# start of BenchWalk's route (-872.75, 2275.5), 8 m south-east of it. From
# the guild file's own teleport point the walk ran onto the 猎鹿人's terrace,
# 6 m south of the street (2026-11-15 05:59, the guild's sign behind its
# railing). From the landing: 16 m at 144°, 36 m at 127°, then 8 m at 164°.
# The second leg passes about 4 m from the house on its left, and a leg's
# heading band is 20° wide: on 2026-11-22 05:45 it was walked at 121-127
# (11-20: 122-137), ran into that house's planters 15 m short of the booth
# and climbed it, too far for her tag to show in the sweep. BetterGI's third
# point is therefore moved 3 m to the right of the leg, onto the open
# square: 16 m at 144°, 37 m at 132°, then 7 m at 144°.
KEY_X = 88  # let go of a wall
LANDING = (-872.75, 2275.5)
ROUTE = [LANDING, (-882.1455078125, 2262.399658203125), (-909.5, 2238.2), (-913.51, 2232.67)]


def screens():
    # Once Katheryne handed out the day's bonus the page reads 今日奖励已领取
    # where its 领取奖励 button was (2026-11-15 06:12, at (400-540, 700-722);
    # the button's red dot, there at 0/4 and 4/4 alike, went with it).
    ocr("Lbl.TodayClaimed", "今日奖励已领取", [320, 560, 300, 200])
    combo("Gd.Nothing", "And", ["Sig.Commission", "Lbl.TodayClaimed"])
    # Katheryne's talk screen (2026-11-15 06:06, 1920x1080 frame scaled):
    # 自动 top left, her name in orange above the line; the menu lists
    # 领取「每日委托」奖励, 领取「冒险等阶」奖励, 探索派遣, 查看「豪斗旅纪」信息,
    # 你是？ and 再见。 on the right, one row every 62 px from y≈359 to 669.
    # The talk's 自动 label, read without detection: Maa's batched OCR read
    # [60,20,110,44] as "一7" for 30 s on her greeting (2026-11-20 06:01),
    # though the same frames read 自动 alone, and GuildExpedition stopped.
    ocr("Lbl.TalkAuto", "自动", [86, 24, 48, 30], only_rec=True)
    ocr("Lbl.TalkKath", "^凯瑟琳$", [700, 700, 200, 50])
    combo("Sig.TalkKath", "And", ["Lbl.TalkAuto", "Lbl.TalkKath"]); screen("talk_katheryne", "Sig.TalkKath")
    ocr("Read.OptBye", "再见", R_OPTIONS)
    combo("Sig.TalkMenu", "And", ["Sig.TalkKath", "Read.OptBye"])
    add({"name": "Tk.NoMenu", "recognition": {"type": "AliceAbsent", "absent": {"node": "Read.OptBye"}}, "action": {"type": "DoNothing"}})
    combo("Sig.TalkLine", "And", ["Sig.TalkKath", "Tk.NoMenu"])
    # A claimable option is orange (BetterGI's ChooseTalkOptionTask, its
    # IsOrangeOption): 2361 orange pixels on the 每日委托 row and 1095 on
    # 探索派遣 at 1920x1080, none on the white rows. The schema has fixed
    # ROIs only, so each option row slot pairs the option's words with an
    # orange count; a second grid half a row off covers a menu that is
    # centred rather than anchored.
    for key, words in (("Daily", "每日委托"), ("Expedition", "探索派遣")):
        ocr(f"Read.Opt{key}", words, R_OPTIONS)
        hits = []
        for c in SLOTS:
            r = [1100, c - 26, 240, 52]
            ocr(f"Opt{key}.At{c}", words, r)
            color(f"Opt{key}.Orange{c}", r, [200, 120, 0], [255, 215, 120], 300)
            combo(f"Opt{key}.Claim{c}", "And", [f"Opt{key}.At{c}", f"Opt{key}.Orange{c}"])
            hits.append(f"Opt{key}.Claim{c}")
        combo(f"Opt{key}.Claimable", "Or", hits)


R_OPTIONS = [1090, 180, 500, 560]
SLOTS = sorted({round(669.2 - 62.1 * k) for k in range(8)} | {round(638.2 - 62.1 * k) for k in range(8)})


def build():
    to_guild()
    walk()
    talk()
    check()


def talk():
    """GuildTalk: F on her prompt, the greeting continued, ending on the
    menu. GuildDaily: the 每日委托 option while it is orange, then each
    following page by its own evidence (her lines continued with SPACE,
    the 获得 receipt closed by its 点击空白区域继续 text), ending on the menu
    with the option white. GuildExpedition: the same for 探索派遣.
    GuildLeave: 再见 until the world."""
    err = refs("KT.Blocked")
    line = {"readings": [text("name", "Lbl.TalkKath")], "when": {"roi": "name", "equals": "凯瑟琳"}, "key": SPACE}
    t_list = refs("KT.Menu", "KT.Line", "KT.F", "KT.Wait")
    entry("GuildTalk", t_list, err)
    done("KT.Menu", {"type": "And", "all_of": ["Sig.TalkMenu"]})
    gated("KT.Line", {"type": "And", "all_of": ["Sig.TalkLine"]}, line, t_list, err, post=1200, max_hit=4)
    gated("KT.F", {"type": "And", "all_of": ["Kw.Seen"]},
          {"readings": [text("party", "Read.Party"), text("prompt", "Read.KathPrompt")],
           "when": {"all": [WORLD, {"roi": "prompt", "contains": "凯瑟琳"}]}, "key": F_KEY}, t_list, err, post=2000, max_hit=2)
    wait("KT.Wait", t_list, err, 20)
    # The daily bonus (2026-11-15 06:09): her line 感谢你完成了今天的委托，这是
    # 给你的奖励。, then the 获得 receipt (原石 20, 好感经验 100, 摩拉 18175 and
    # two items), and the talk closes to the world. The expeditions open
    # their own screen (探索派遣 top left, 探索派遣限制 5/5 top right, 全部领取
    # bottom left), after which she is talked to again.
    flows = (("Daily", "GDy", "每日委托", ["GDy.Out"]),
             ("Expedition", "GEx", "探索派遣", ["GEx.Again", "GEx.All", "GEx.Close", "GEx.F"]))
    for key, p, words, extra in flows:
        lst = refs(f"{p}.Receipt", *extra, f"{p}.Pick", f"{p}.Done", f"{p}.Line", f"{p}.Wait")
        entry(f"Guild{key}", lst, err)
        gated(f"{p}.Pick", {"type": "And", "all_of": ["Sig.TalkMenu", f"Opt{key}.Claimable"]},
              {"readings": [text("name", "Lbl.TalkKath"), text("option", f"Read.Opt{key}")],
               "when": {"all": [{"roi": "name", "equals": "凯瑟琳"}, {"roi": "option", "contains": words}]}, "click": "option"},
              lst, err, post=2500, max_hit=1)
        # Done only with the option white: one still orange after its one
        # pick stops the stage instead of passing it.
        add({"name": f"Opt{key}.Spent", "recognition": {"type": "AliceAbsent", "absent": {"node": f"Opt{key}.Claimable"}}, "action": {"type": "DoNothing"}})
        done(f"{p}.Done", {"type": "And", "all_of": ["Sig.TalkMenu", f"Opt{key}.Spent"]})
        gated(f"{p}.Line", {"type": "And", "all_of": ["Sig.TalkLine"]}, line, lst, err, post=1200, max_hit=8)
        gated(f"{p}.Receipt", scr("receipt"),
              {"readings": [text("title", "Lbl.Obtained"), text("blank", "Lbl.ClickBlank")],
               "when": {"all": [{"roi": "title", "contains": "获得"}, {"roi": "blank", "contains": "点击空白区域继续"}]}, "click": "blank"},
              lst, err, post=2000, max_hit=2)
        wait(f"{p}.Wait", lst, err, 20)
        if key == "Daily":
            done("GDy.Out", scr("world"))
        else:
            expedition(lst, err)
    l_list = refs("KL.Done", "KL.Bye", "KL.Line", "KL.Wait")
    entry("GuildLeave", l_list, err)
    done("KL.Done", scr("world"))
    gated("KL.Bye", {"type": "And", "all_of": ["Sig.TalkMenu"]},
          {"readings": [text("name", "Lbl.TalkKath"), text("bye", "Read.OptBye")],
           "when": {"all": [{"roi": "name", "equals": "凯瑟琳"}, {"roi": "bye", "contains": "再见"}]}, "click": "bye"},
          l_list, err, post=2000, max_hit=2)
    gated("KL.Line", {"type": "And", "all_of": ["Sig.TalkLine"]}, line, l_list, err, post=1200, max_hit=4)
    wait("KL.Wait", l_list, err, 20)
    blocked("KT.Blocked", "unknown_screen", "guild: neither Katheryne's talk screen nor a page that follows one of her options", [])


def expedition(lst, err):
    """On the expedition screen: 全部领取 once, then 再次派遣 (BetterGI's
    OneKeyExpeditionTask: Collect, then Re within about a second), then
    ESC back to her."""
    ocr("Lbl.ExpTitle", "^探索派遣$", [100, 20, 140, 44])
    ocr("Lbl.ExpLimit", "探索派遣限制", [1290, 20, 230, 44])
    combo("Sig.Expedition", "And", ["Lbl.ExpTitle", "Lbl.ExpLimit"]); screen("expedition", "Sig.Expedition")
    ocr("Read.ExpAll", "^全部领取$", [100, 825, 200, 50])
    ocr("Read.ExpAgain", "^再次派遣$", [0, 250, 1600, 650])
    gated("GEx.All", {"type": "And", "all_of": ["Sig.Expedition", "Read.ExpAll"]},
          {"readings": [text("title", "Lbl.ExpTitle"), text("all", "Read.ExpAll")],
           "when": {"all": [{"roi": "title", "equals": "探索派遣"}, {"roi": "all", "equals": "全部领取"}]}, "click": "all"},
          lst, err, post=2500, max_hit=1)
    gated("GEx.Again", {"type": "And", "all_of": ["Read.ExpAgain"]},
          {"readings": [text("again", "Read.ExpAgain")], "when": {"roi": "again", "equals": "再次派遣"}, "click": "again"},
          lst, err, post=2500, max_hit=2)
    # Back on the world after the daily bonus: talk to her again.
    gated("GEx.F", {"type": "And", "all_of": ["Kw.Seen"]},
          {"readings": [text("party", "Read.Party"), text("prompt", "Read.KathPrompt")],
           "when": {"all": [WORLD, {"roi": "prompt", "contains": "凯瑟琳"}]}, "key": F_KEY}, lst, err, post=2000, max_hit=2)
    gated("GEx.Close", scr("expedition"), {"readings": [text("title", "Lbl.ExpTitle")], "when": {"roi": "title", "equals": "探索派遣"}, "key": ESC},
          lst, err, post=2000, max_hit=2)


def check():
    """GuildCheck: F1 → 委托 from the world; the page reading 今日奖励已领取 is
    the evidence that Katheryne handed out the day's bonus (task book
    10.4), recorded with the day's count. It ends on the page."""
    err = refs("GC.Blocked")
    lst = refs("GC.Done", "GC.Tab", "GC.Open", "GC.Wait")
    entry("GuildCheck", lst, err)
    add({"name": "GC.Done", "recognition": {"type": "And", "all_of": ["Gd.Nothing", "Cm.DailyAgree"]},
         "action": {"type": "AliceSnapshot", "snapshot": {"id": "guild_claimed", "readings": [number("daily", "Read.Daily")]}},
         "post_delay_ms": 0})
    gated("GC.Open", scr("world"), {"readings": [text("party", "Read.Party")], "when": WORLD, "key": F1}, lst, err, post=2500, max_hit=1)
    gated("GC.Tab", {"type": "And", "all_of": ["Lbl.BookSeen", "Lbl.BookDomains", "Lbl.BookCommissionTab"]},
          {"readings": [text("seen", "Lbl.BookSeen"), text("tab", "Lbl.BookCommissionTab")],
           "when": {"all": [{"roi": "seen", "equals": "见闻"}, {"roi": "tab", "equals": "委托"}]}, "click": "tab"},
          lst, err, post=1500, max_hit=2)
    wait("GC.Wait", lst, err, 20)
    blocked("GC.Blocked", "unknown_screen", "guild: the commission page does not read 今日奖励已领取", [])


def to_guild():
    """ToGuild: ESC on the commission page, then ToMondstadt's nodes."""
    tm = ["GD.ToCity", "TM.Teleport", "TM.Choose", "TM.Mond", "TM.Region", "TM.OpenMap", "TM.Wait"]
    err = refs("TG.Blocked")
    entry("ToGuild", refs("TG.Book", *tm), err)
    gated("TG.Book", scr("handbook_commission"), {"readings": [text("page", "Lbl.DailyReward")],
          "when": {"roi": "page", "contains": "每日委托奖励"}, "key": ESC}, refs(*tm), err, post=1500, max_hit=1)
    blocked("TG.Blocked", "unknown_screen", "guild: neither the commission page nor the way to the Mondstadt waypoint", [])


def walk():
    """GuildWalk: BetterGI's legs by the minimap arrow, as BenchWalk; her
    name tag (凯瑟琳) in view is aimed at and approached, and the F prompt
    naming her ends the walk."""
    # The prompt's two-row crop, as the bench's: she may be the second row.
    ocr("Read.KathPrompt", "凯瑟琳", [960, 400, 330, 110])
    # Her tag is two lines, 凯瑟琳 over <冒险家协会接待员>; the awning hid the
    # name and left the title (2026-11-17 20:54, heading 154 at the booth),
    # the walk went on into the door and climbed it, so either line counts
    # (OCR also split them as "会接待员" and "琳", 21:10).
    # From the foot of the stairs below her booth (2026-11-28 05:43, the walk
    # a few metres short) her tag stands at y 85-130, above the old crop's
    # 120: the sweep passed her three times. The crop starts at 50. Behind a
    # pillar (06:05, after a climb at the end of the walk) only "凯" and
    # "冒险家协" showed, on the two sweep frames before she left the view,
    # so those count too. The pattern hits none of 167 other world frames
    # but one where she really stood in view.
    ocr("Read.KathTag", "凯瑟琳|瑟琳|接待员|^凯$|冒险家协", [0, 50, 1340, 490])
    combo("Kw.Seen", "And", ["Sig.World", "Read.KathPrompt"])
    # The walk is dead reckoning and can drift: on 2027-01-01 22:57 it ended
    # on the tavern's terrace, and the same teleport and walk run again
    # reached her. The manifest walks a second time unless this holds.
    combo("Gd.NoRetry", "Or", ["Gd.Nothing", "Kw.Seen"])
    guard = {"readings": [text("party", "Read.Party")], "when": WORLD}
    err = refs("KW.Blocked")
    add({"name": "KW.Seen", "recognition": {"type": "And", "all_of": ["Kw.Seen"]},
         "action": {"type": "AliceSnapshot", "snapshot": {"id": "katheryne_prompt", "readings": [number("hp", "Read.HpCur")]}},
         "post_delay_ms": 0})
    approach = {"aim": "Read.KathTag", "aim_ms": 3000, "gain": 0.25, "aim_tolerance": 60, "aim_sweep": 1}
    ends = refs("KW.Seen", "KW.Approach", "KW.Drop", "KW.A.Wait")
    gated("KW.Approach", {"type": "And", "all_of": ["Sig.World", "Read.KathTag"]},
          dict(guard, macro=[approach, {"key": KEY_W, "hold_ms": 700}], watch=[{"node": "Read.KathPrompt"}], repeat=12),
          ends, ends, post=150, max_hit=6, timeout=60000, pre=0, rate=0)
    wait("KW.A.Wait", ends, err, 10, expect="world")
    # A walk that drifted runs into a building and climbs it (2026-11-17
    # 20:54 on the guild's door, 20:59 on the wall by 玛乔丽's shop next to
    # the booth): the HUD's bottom right reads X / Space instead of E / Q and
    # the arrow stops following the camera. Let go (X), step back, and sweep
    # the camera for her tag, which shows from there.
    ocr("Read.Climbing", "^Space$", [1380, 845, 110, 40])
    sweep = refs("KW.Seen", "KW.Approach", "KW.Drop", "KW.Sweep", "KW.S.Wait")
    gated("KW.Drop", {"type": "And", "all_of": ["Read.Climbing"]},
          {"readings": [text("climb", "Read.Climbing")], "when": {"roi": "climb", "equals": "Space"}, "key": KEY_X},
          refs("KW.Back", "KW.Drop", "KW.S.Wait"), err, post=1500, max_hit=3)
    gated("KW.Back", scr("world"), dict(guard, key=KEY_S, hold_ms=600), sweep, err, post=500, max_hit=3)
    gated("KW.Sweep", scr("world"), dict(guard, move={"dx": 120, "dy": 0}), sweep, sweep, post=300, max_hit=13,
          timeout=20000, pre=0, rate=0)
    wait("KW.S.Wait", sweep, err, 10, expect="world")
    # The last leg's three extra strides carried the walk past the booth and
    # onto its roof (21:11); one extra, then the camera sweep for her tag.
    first = reckon("KW", "Kd", ROUTE, ("KW.Seen", "KW.Approach", "KW.Drop"), err, after=("KW.Sweep",), extra=1)
    entry("GuildWalk", refs("KW.Seen", "KW.Drop", "KW.Lead", "KW.Reset"), err)
    # The route was walked with 桑多涅 in front (slot 1). The domain's last
    # fight leaves whoever finished it in front: on 2026-11-28 八重神子 ended
    # the walk at the foot of the booth's stairs and 迪奥娜, whose low camera
    # looks through the tavern's terrace tables, ended it among them; the
    # sweep saw no tag either time. Slot 1 is brought to the front first,
    # unconditionally: 1 on an active slot 1 does nothing, and the slot
    # boxes' white counts (Slot{n}.Inactive) read 358-496 for the active box
    # and the others alike on that day's frames.
    # With slot 1 fallen (a member fell in the last fight, 2026-11-29),
    # 1 opens 使用道具复苏角色: 取消, never food.
    gated("KW.Lead", scr("world"), dict(guard, key=KEY_1), refs("KW.Revive", "KW.Reset"), err, post=1000, max_hit=1)
    gated("KW.Revive", {"type": "And", "all_of": ["Cb.Revive"]},
          {"readings": [text("ask", "Read.ReviveAsk"), text("cancel", "Lbl.Cancel")],
           "when": {"all": [{"roi": "ask", "contains": "复苏"}, {"roi": "cancel", "equals": "取消"}]}, "click": "cancel"},
          refs("KW.Reset"), err, post=1000, max_hit=1)
    gated("KW.Reset", scr("world"), dict(guard, key=MMB), refs(first), err, post=1200, max_hit=1)
    blocked("KW.Blocked", "unknown_screen", "guild: no 凯瑟琳 prompt at the end of BetterGI's route from the city waypoint", [])
