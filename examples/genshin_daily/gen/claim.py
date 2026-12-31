"""Stage domain, part 3: after a won challenge (the countdown is replaced by
"804秒后自动退出", 2026-10-27) the reward tree stands east of the arena, up
the stairs. `ToReward`: W 600 ms steps until an F prompt shows, then stop
and record the frame (no F); `FindReward` finds the tree from anywhere."""

from genshin import F_KEY, KEY_1, KEY_S, KEY_W, MMB, add, combo, number, screen, blocked, entry, gated, ocr, refs, scr, text, wait

WORLD = {"roi": "party", "not_empty": True}
KEY_A, KEY_D = 65, 68
# Three crops of the 石化古树 (near, at the stairs; mid; far, from the spawn
# point) for Maa's FeatureMatch (SIFT). On the 2026-10-27 frames the tree
# scored 62–614 matches wherever it was in view and at any angle; frames
# without it (the gate, the white dead tree beside it, the arena) at most
# 29, one at 45. The count threshold sits between.
TREE = ["tree_near.png", "tree_mid.png", "tree_far.png", "tree_far2.png"]  # far2: across the arena, 2026-10-30 04:13
TREE_COUNT = 30


def build():
    ocr("Read.AutoExit", "秒后自动退出", [500, 770, 600, 60])
    lst, err = refs("RW.Seen", "RW.Walk", "RW.Wait"), refs("RW.Blocked")
    entry("ToReward", lst, err)
    add({"name": "RW.Seen", "recognition": {"type": "And", "all_of": ["Sig.World", "Read.Prompt"]},
         "action": {"type": "AliceSnapshot", "snapshot": {"id": "reward_prompt", "readings": [
             {"name": "hp", "node": "Read.HpCur", "kind": "number"}]}}, "post_delay_ms": 0})
    gated("RW.Walk", {"type": "And", "all_of": ["Sig.World", "Read.AutoExit"]},
          {"readings": [text("party", "Read.Party"), text("exit", "Read.AutoExit")],
           "when": {"all": [WORLD, {"roi": "exit", "contains": "自动退出"}]}, "key": KEY_W, "hold_ms": 600},
          lst, err, post=600, max_hit=10)
    wait("RW.Wait", lst, err, 20)
    # ToRewardBack: the same walk with S, for a fight that ended facing
    # away from the tree (round 2, 2026-10-27: the open vista ahead).
    b_list = refs("RW.Seen", "RW.WalkBack", "RW.B.Wait")
    entry("ToRewardBack", b_list, err)
    gated("RW.WalkBack", {"type": "And", "all_of": ["Sig.World", "Read.AutoExit"]},
          {"readings": [text("party", "Read.Party"), text("exit", "Read.AutoExit")],
           "when": {"all": [WORLD, {"roi": "exit", "contains": "自动退出"}]}, "key": KEY_S, "hold_ms": 600},
          b_list, err, post=600, max_hit=14)
    wait("RW.B.Wait", b_list, err, 20)
    # CamReset: the middle button with no enemy near puts the camera behind
    # the character; snapshot the result (observation entry).
    entry("CamReset", refs("RW.Center"), err)
    gated("RW.Center", {"type": "And", "all_of": ["Sig.World"]}, {"readings": [text("party", "Read.Party")], "when": WORLD, "key": MMB},
          refs("RW.Centered"), err, post=1500, max_hit=1)
    add({"name": "RW.Centered", "recognition": scr("world"), "action": {"type": "AliceSnapshot", "snapshot": {
        "id": "camera", "readings": [number("hp", "Read.HpCur"), number("heading", "Read.Heading")]}}, "post_delay_ms": 0})
    blocked("RW.Blocked", "unknown_screen", "reward: no F prompt within ten 600 ms steps toward the reward", [])
    open_claim()
    find()
    result()
    claim()


def find():
    """FindReward, after BetterGI's AutoDomain: after a won challenge the
    character faces anywhere. The middle button puts the camera behind the
    character; with the 石化古树 in view (feature matching over the upper
    view) an observed macro aims the camera at it and strides until the F
    领取奖励 prompt; with no tree in view the camera sweeps right until it
    shows (2026-10-28)."""
    # Earlier steering by thirds (2026-10-27: a wide centre band walked into
    # the pedestal, the left strip matched a brazier at 25 and the pedestal
    # at 40) failed again on 2026-10-28 02:39-02:45 in daylight: the tree
    # scored only 15-32 per strip, and a strip's box is clipped to the strip,
    # so the tree straddling an edge read as "centre" while the trunk stood
    # 200 px right; the walk ended against the left pedestal twice. Now one
    # full-width match (its box unclipped, the whole tree scoring 30-45)
    # and the observed macro's aim step: the camera turns until the tree's
    # box is on the centre line, then W walks at it (BetterGI's AutoDomain
    # centres the tree and walks, too).
    add({"name": "Tree.Any", "recognition": {"type": "FeatureMatch", "roi": [0, 0, 1600, 520],
         "image": {"templates": TREE, "count": TREE_COUNT}}, "action": {"type": "DoNothing"}})
    combo("Rw.Done", "And", ["Sig.World", "Read.ClaimPrompt"])
    # A full sweep (13 steps) with no match, then one stride forward and
    # another sweep, twice (2026-10-30 04:13: from the arena's far edge the
    # tree passed through the view too small for the match).
    lst = refs("FR.Seen", "FR.Approach", "FR.Sweep", "FR.Stride", "FR.Sweep2", "FR.Stride2", "FR.Sweep3", "FR.Wait")
    err = refs("RW.Blocked")
    entry("FindReward", refs("FR.Seen", "FR.Lead", "FR.Reset", "FR.Wait"), err)
    add({"name": "FR.Seen", "recognition": {"type": "And", "all_of": ["Rw.Done"]},
         "action": {"type": "AliceSnapshot", "snapshot": {"id": "reward_prompt", "readings": [number("hp", "Read.HpCur")]}},
         "post_delay_ms": 0})
    # Outside a challenge (no 自动退出 countdown): the manifest skips the
    # stages inside the domain. An AliceAbsent, not an inverse node, so the
    # Claim and ClaimResin skips can Or it with their own condition.
    add({"name": "Dm.Outside", "recognition": {"type": "AliceAbsent", "absent": {"node": "Read.AutoExit"}}, "action": {"type": "DoNothing"}})
    live = ["Sig.World", "Read.AutoExit"]
    exit_shown = {"roi": "exit", "contains": "自动退出"}
    guard = {"readings": [text("party", "Read.Party"), text("exit", "Read.AutoExit")], "when": {"all": [WORLD, exit_shown]}}
    # Slot 1 in front first: the fight leaves whoever finished it there, and
    # 迪奥娜's low camera (2026-11-29 05:55) brought the approach to the foot
    # of the tree's stairs, where none of the templates matched the trunk
    # from that height, and the sweep turned away. 1 on an active slot 1
    # does nothing (the slot boxes cannot tell the active one, guild.py).
    # With slot 1 fallen, 1 opens 使用道具复苏角色: 取消, never food, and
    # the walk goes on with whoever is in front.
    gated("FR.Lead", {"type": "And", "all_of": live}, dict(guard, key=KEY_1), refs("FR.Revive", "FR.Reset"), err, post=1000, max_hit=1)
    gated("FR.Revive", {"type": "And", "all_of": ["Cb.Revive"]},
          {"readings": [text("ask", "Read.ReviveAsk"), text("cancel", "Lbl.Cancel")],
           "when": {"all": [{"roi": "ask", "contains": "复苏"}, {"roi": "cancel", "equals": "取消"}]}, "click": "cancel"},
          refs("FR.Reset"), err, post=1000, max_hit=1)
    # The camera behind the character, once; then the heading is read.
    gated("FR.Reset", {"type": "And", "all_of": live}, dict(guard, key=MMB), lst, err, post=1200, max_hit=1)
    # The tree in view: aim the camera at it (a tolerance of 50 px, a
    # match costing about a second a frame), then a 1.2 s stride; the
    # claim prompt stops the stride at once. aim_sweep 1: when a frame
    # misses the tree the camera stays put instead of sweeping away.
    approach = {"aim": "Tree.Any", "aim_ms": 5000, "gain": 0.25, "aim_tolerance": 50, "aim_sweep": 1}
    gated("FR.Approach", {"type": "And", "all_of": [*live, "Tree.Any"]},
          dict(guard, macro=[approach, {"key": KEY_W, "hold_ms": 1200}], watch=[{"node": "Read.ClaimPrompt"}], repeat=12),
          lst, lst, post=150, max_hit=10, timeout=120000, pre=0, rate=0)
    # No tree in view: sweep the camera right, about 28° a step, until it
    # shows (the camera only; Approach's strides follow the camera). The
    # east lock by the minimap arrow is gone: at 04:38 the arrow's shape
    # read 346, 136, 355, 136 at one facing (the direction flipped), so the
    # turns undid each other until the run's cap and the challenge was left
    # unclaimed.
    # A step turned about 14° on 2026-11-29 (thirteen went from the
    # character's back to her face), so a full turn takes 26.
    for name in ("FR.Sweep", "FR.Sweep2", "FR.Sweep3"):
        gated(name, {"type": "And", "all_of": live}, dict(guard, move={"dx": 120, "dy": 0}), lst, lst, post=300, max_hit=26,
              timeout=20000, pre=0, rate=0)
    for name in ("FR.Stride", "FR.Stride2"):
        gated(name, {"type": "And", "all_of": live}, dict(guard, key=KEY_W, hold_ms=1500), lst, lst, post=500, max_hit=1)
    wait("FR.Wait", lst, err, 20)
    # ExitDomain: after a won challenge whose reward is not claimed, ESC
    # and 确认 退出秘境 (no resin is spent on an unclaimed reward).
    ocr("Read.LeaveUnclaimed", "尚未领取当前秘境的奖励", [450, 380, 700, 100])
    x_list = refs("XD.Out", "XD.Confirm", "XD.Esc", "XD.Wait")
    gated("XD.Confirm", scr("confirm_dialog"),
          {"readings": [text("ask", "Read.LeaveUnclaimed"), text("confirm", "Lbl.Confirm")],
           "when": {"all": [{"roi": "ask", "contains": "是否退出"}, {"roi": "confirm", "equals": "确认"}]}, "click": "confirm"},
          x_list, err, post=6000, max_hit=1)
    entry("ExitDomain", x_list, err)
    gated("XD.Esc", {"type": "And", "all_of": live}, dict(guard, key=27), x_list, err, post=1000, max_hit=2)
    # Outside the domain the world shows no prompt (20:43: the exit worked
    # but the run reported a blocker), so the plain world ends the run.
    add({"name": "XD.Out", "recognition": scr("world"), "action": {"type": "DoNothing"}, "post_delay_ms": 0})
    wait("XD.Wait", x_list, err, 30)


def open_claim():
    """ClaimOpen: F on the observed 领取奖励 prompt, then stop on the next
    screen (its frame is saved as a classification change)."""
    ocr("Read.ClaimPrompt", "领取奖励", [960, 415, 330, 55])
    entry("ClaimOpen", refs("CO.F"), refs("RW.Blocked"))
    # 2026-12-10 06:09 (山脊守望): one F left the prompt in place and no
    # dialog opened; Claim then gave up and the run teleported away from the
    # unclaimed reward. A second F if the prompt is still there, and a
    # bag-full toast on F stops the run inside the domain (the toast lasts
    # about 2 s, so the next poll comes after 1.2 s).
    gated("CO.F", {"type": "And", "all_of": ["Sig.World", "Read.ClaimPrompt"]},
          {"readings": [text("party", "Read.Party"), text("prompt", "Read.ClaimPrompt")],
           "when": {"all": [WORLD, {"roi": "prompt", "contains": "领取奖励"}]}, "key": F_KEY},
          refs("CLM.BagFull", "CO.Seen", "CO.F", "CO.World"), refs("RW.Blocked"), post=1200, max_hit=2)
    add({"name": "CO.Seen", "recognition": scr("unknown"), "action": {"type": "DoNothing"}, "post_delay_ms": 0})
    add({"name": "CO.World", "recognition": scr("world"), "action": {"type": "DoNothing"}, "post_delay_ms": 0})


def result():
    ocr("Lbl.ResultLeave", "^退出秘境$", [470, 800, 320, 65])
    ocr("Lbl.ResultContinue", "^继续挑战$", [820, 800, 320, 65])
    combo("Sig.Result", "And", ["Lbl.ResultLeave", "Lbl.ResultContinue"])
    screen("domain_result", "Sig.Result")
    # The wide crop detected a lone "1" at score 0.07 and dropped it
    # (2026-10-29 03:43: condensed 2 → 1 after a claim, the result page's
    # first crop empty against the second's 1), so both crops are medium.
    ocr("Read.ResultCondensed", r"^\d+$", [1150, 12, 75, 52], replace=[[r"[^0-9]", ""]])
    # The top bar slides right as the resin number narrows: with "14 / 200"
    # the condensed digit stood at x 1196-1209 (2026-10-30 03:52) and the
    # narrow crop cut it, so the second crop reaches the first one's edge.
    # [1165,20,60,40] read 7.2's "3" as "5" on both result frames of
    # 2026-11-07 03:34; this one reads 3 there and agrees with the first
    # crop on every older result frame where both read. On 2027-01-01 it
    # boxed only part of a "4" and read 1 for 30 s after a good claim, so the
    # crop is now the digit's own cell without text detection: right on all
    # 21 saved result frames (digits at x 1186-1209, scores 0.89 and up).
    ocr("Read.ResultCondensed2", r"^\d+$", [1186, 28, 34, 32], only_rec=True)
    add({"name": "Rs.Agree", "recognition": {"type": "AliceCompare", "compare": {
        "left": number("condensed", "Read.ResultCondensed"), "op": "eq", "right": number("condensed2", "Read.ResultCondensed2")}},
        "action": {"type": "DoNothing"}})
    add({"name": "Rs.Zero", "recognition": {"type": "AliceCompare", "compare": {
        "left": number("condensed", "Read.ResultCondensed"), "op": "eq", "value": "0"}}, "action": {"type": "DoNothing"}})
    readings = [number("condensed", "Read.ResultCondensed")]
    # ResultProbe: no input, record the count on the result screen.
    add({"name": "ResultProbe", "recognition": {"type": "And", "all_of": ["Sig.Result", "Rs.Agree"]},
         "action": {"type": "AliceSnapshot", "snapshot": {"id": "result", "readings": readings}}, "timeout_ms": 10000, "post_delay_ms": 0})
    # Continue: 继续挑战 while condensed resin remains; Leave: 退出秘境 at 0.
    c_err = refs("CLM.Blocked")
    entry("Continue", refs("RS.Continue"), c_err)
    gated("RS.Continue", {"type": "And", "all_of": ["Sig.Result", "Rs.Agree"]},
          {"readings": [text("go", "Lbl.ResultContinue"), number("condensed", "Read.ResultCondensed")],
           "when": {"all": [{"roi": "go", "equals": "继续挑战"}, {"roi": "condensed", "min": 1}]}, "click": "go"},
          refs("RS.Back", "RS.Wait"), c_err, post=4000, max_hit=1)
    add({"name": "RS.Back", "recognition": scr("world", "ley_notice"), "action": {"type": "DoNothing"}, "post_delay_ms": 0})
    wait("RS.Wait", refs("RS.Back", "RS.Wait"), c_err, 40)
    entry("Leave", refs("RS.Leave"), c_err)
    gated("RS.Leave", {"type": "And", "all_of": ["Sig.Result", "Rs.Agree", "Rs.Zero"]},
          {"readings": [text("leave", "Lbl.ResultLeave"), number("condensed", "Read.ResultCondensed")],
           "when": {"all": [{"roi": "leave", "equals": "退出秘境"}, {"roi": "condensed", "max": 0}]}, "click": "leave"},
          refs("RS.Out", "RS.O.Wait"), c_err, post=6000, max_hit=1)
    add({"name": "RS.Out", "recognition": scr("world"), "action": {"type": "DoNothing"}, "post_delay_ms": 0})
    # LeaveAny: 退出秘境 whatever remains, to heal at a statue before the
    # next challenge (HP carries over; 2026-10-28 02:56).
    entry("LeaveAny", refs("RS.LeaveAny"), c_err)
    gated("RS.LeaveAny", {"type": "And", "all_of": ["Sig.Result"]},
          {"readings": [text("leave", "Lbl.ResultLeave"), text("go", "Lbl.ResultContinue")],
           "when": {"all": [{"roi": "leave", "equals": "退出秘境"}, {"roi": "go", "equals": "继续挑战"}]}, "click": "leave"},
          refs("RS.Out", "RS.O.Wait"), c_err, post=6000, max_hit=1)
    wait("RS.O.Wait", refs("RS.Out", "RS.O.Wait"), c_err, 40)
    # The manifest's challenge loop repeats until Rs.Spent: the result page
    # without anything left to claim with. The page hides the condensed
    # count at 0 (2026-10-28 03:10), so the node is the inverse of what
    # remains: condensed shown (both crops agreeing) or 40 original resin.
    # Inverse is on the condition node itself, which run's probe applies
    # (Maa's RunRecognition ignores it, and Maa ignores it inside an And or
    # Or, see catalog.py). Any other frame also hits, which ends the loop
    # rather than starting another challenge.
    add({"name": "Rs.Resin40", "recognition": {"type": "AliceCompare", "compare": {
        "left": number("resin", "Read.ResultResin"), "op": "gte", "value": "40"}}, "action": {"type": "DoNothing"}})
    # At 0 the condensed block leaves the bar and the 须臾树脂 count slides
    # into its crops ("1" beside "18 / 200" on 2026-10-30 04:22, which read
    # as one condensed left and started a challenge with nothing to spend):
    # the condensed icon itself must be in the bar.
    add({"name": "Icon.Condensed", "recognition": {"type": "TemplateMatch", "roi": [1050, 10, 260, 60],
         "image": {"templates": ["result_condensed.png"], "threshold": [0.8], "method": 5}}, "action": {"type": "DoNothing"}})
    combo("Rs.HasCondensed", "And", ["Sig.Result", "Icon.Condensed", "Rs.Agree"])
    # The icon already rules out the 须臾树脂 count at 0, so the second crop
    # alone may count what is left: on 2026-11-28 05:41 the first crop read
    # the 2 left as "3" at score 0.12 on the probe's frame (it had read 2
    # on the claim's verify frame a second before), the crops disagreed,
    # and the loop ended with two condensed unspent.
    add({"name": "Rs.Pos2", "recognition": {"type": "AliceCompare", "compare": {
        "left": number("condensed2", "Read.ResultCondensed2"), "op": "gte", "value": "1"}}, "action": {"type": "DoNothing"}})
    combo("Rs.HasCondensed2", "And", ["Sig.Result", "Icon.Condensed", "Rs.Pos2"])
    combo("Rs.HasResin", "And", ["Sig.Result", "Rs.Resin40"])
    add({"name": "Rs.Spent", "recognition": {"type": "Or", "any_of": ["Rs.HasCondensed", "Rs.HasCondensed2", "Rs.HasResin"]},
         "action": {"type": "DoNothing"}, "inverse": True})


def claim():
    """The 石化古树 dialog (2026-10-27): 40 原粹树脂 (2 outputs today, a
    double-output event), 1 浓缩树脂 (3 outputs), 50 原石 (never). Claim:
    snapshot the condensed count in the dialog's top bar (two crops spanning
    the count and the resin ratio), then 使用 on the 浓缩树脂 row only."""
    ocr("Lbl.Tree", "^石化古树$", [650, 200, 300, 60])
    ocr("Read.CondensedRow", "浓缩树脂", [550, 495, 320, 45])
    ocr("Read.CondensedUse", "^使用$", [985, 490, 160, 55])
    # Both crops hold the count only: the wide one read "1" joined to the
    # resin ratio as one line on 2026-10-27 20:33 and the claim stalled.
    # A lone "1" read "?1" and "O" with detection (2026-10-28 03:09; "3"
    # was at [1060,30,14,19], "2" at [1065,33,10,15]), so both are
    # recognition-only over the digit, non-digits stripped, as at the
    # entrance; a wrong read makes them disagree. The bar slides with the
    # width of the resin ratio right of it (2026-11-01): at 194/200 the "3"
    # sat at x 1050-1059 (its icon ending at 1033) and the narrow crop
    # missed it; at 115/200 at 1057-1066 (icon to 1038). Both crops start
    # past the icon in either state and reach a digit 10 px further right.
    for name, r in (("Read.TreeCondensed", [1042, 24, 46, 30]), ("Read.TreeCondensed2", [1046, 27, 38, 26])):
        ocr(name, r"^\d+$", r, only_rec=True, replace=[[r"[^0-9]", ""]])
    combo("Sig.Tree", "And", ["Lbl.Tree", "Read.CondensedRow"])
    # With a full artifact inventory the game refuses the claim: a toast
    # (圣遗物背包空间不足，请清理出足够的空间再试, centred at y 445, about
    # 2 s) and the dialog closes to the world with the F prompt back
    # (2026-10-31 02:27, 02:34 and 02:36: three identical misses, the
    # condensed count still 3). The use steps' post delay is 800 ms so the
    # first poll's frame still shows the toast; the blocker names what the
    # owner must do, since no step of this recipe can free the inventory.
    add({"name": "CLM.BagFull", "recognition": {"type": "OCR", "roi": [500, 400, 600, 95], "ocr": {"expected": ["背包空间不足"]}},
         "action": {"type": "AliceResolve", "resolve": {"kind": "inventory_full",
                    "reason": "claim: 圣遗物背包空间不足 — the game refused the reward; clear artifacts before the next domain claim"}},
         "post_delay_ms": 0})
    # With no condensed resin the second row offers 须臾树脂 (2026-10-28
    # 04:42): the manifest skips Claim on it. Recognition only; the label is
    # avoided for every input.
    ocr("Read.EphemeralRow", "须臾树脂", [550, 495, 320, 45])
    # Skipped outside a challenge too (2026-10-30 05:28: outside, the entry
    # ran and failed as optional, since the skip could not say "or").
    combo("CLM.Skip", "Or", ["Dm.Outside", "Read.EphemeralRow"])
    add({"name": "Cl.Agree", "recognition": {"type": "AliceCompare", "compare": {
        "left": number("condensed", "Read.TreeCondensed"), "op": "eq", "right": number("condensed2", "Read.TreeCondensed2")}},
        "action": {"type": "DoNothing"}})
    lst, err = refs("CLM.Snap"), refs("CLM.Blocked")
    entry("Claim", lst, err)
    add({"name": "CLM.Snap", "recognition": {"type": "And", "all_of": ["Sig.Tree", "Cl.Agree"]},
         "action": {"type": "AliceSnapshot", "snapshot": {"id": "claim_before", "readings": [number("condensed", "Read.TreeCondensed")]}},
         "next": refs("CLM.Use", "CLM.UseLast"), "on_error": err, "timeout_ms": 10000, "post_delay_ms": 0, "max_hit": 1})
    use_reads = [text("title", "Lbl.Tree"), text("row", "Read.CondensedRow"), text("use", "Read.CondensedUse"),
                 number("condensed", "Read.TreeCondensed")]
    use_when = [{"roi": "title", "equals": "石化古树"}, {"roi": "row", "contains": "1个浓缩树脂"}, {"roi": "use", "equals": "使用"}]
    # Maa picks the first node whose recognition hits, so the count's two
    # cases are told apart there (03:55: CLM.Use's guard refused a 1 and
    # the claim stopped before CLM.UseLast was tried).
    for name, op, value in (("Cl.Two", "gte", "2"), ("Cl.One", "eq", "1")):
        add({"name": name, "recognition": {"type": "AliceCompare", "compare": {
            "left": number("condensed", "Read.TreeCondensed"), "op": op, "value": value}}, "action": {"type": "DoNothing"}})
    gated("CLM.Use", {"type": "And", "all_of": ["Sig.Tree", "Cl.Agree", "Cl.Two"]},
          {"readings": use_reads, "when": {"all": [*use_when, {"roi": "condensed", "min": 2}]}, "click": "use"},
          refs("CLM.Verify", "CLM.BagFull", "CLM.Wait"), err, post=800, max_hit=1)
    # The last one: the result page hides the condensed entry at 0
    # (2026-10-28 03:10, only 脆弱 1 and the resin shown), so −1 cannot be
    # read there; the page itself (获得, 退出秘境 / 继续挑战) ends the claim
    # and its resin count is recorded.
    gated("CLM.UseLast", {"type": "And", "all_of": ["Sig.Tree", "Cl.Agree", "Cl.One"]},
          {"readings": use_reads, "when": {"all": [*use_when, {"roi": "condensed", "min": 1, "max": 1}]}, "click": "use"},
          refs("CLM.LastDone", "CLM.BagFull", "CLM.L.Wait"), err, post=800, max_hit=1)
    add({"name": "CLM.LastDone", "recognition": {"type": "And", "all_of": ["Sig.Result"]},
         "action": {"type": "AliceSnapshot", "snapshot": {"id": "claim_last", "readings": [number("resin", "Read.ResultResin")]}},
         "timeout_ms": 10000, "post_delay_ms": 0})
    wait("CLM.L.Wait", refs("CLM.LastDone", "CLM.BagFull", "CLM.L.Wait"), err, 20)
    # The result after a claim (2026-10-27): 获得 drops, the condensed count
    # in the top bar ("4" after 5), 退出秘境 / 继续挑战. The count is read by
    # two crops that must agree, and must be the snapshot minus exactly 1.
    add({"name": "CLM.Verify", "recognition": {"type": "And", "all_of": ["Sig.Result", "Rs.Agree"]},
         "action": {"type": "AliceVerifyDelta", "verify_delta": {"readings": [number("condensed", "Read.ResultCondensed")],
                    "checks": [{"snapshot": "claim_before", "roi": "condensed", "equals": {"value": "-1"}}]}},
         "on_error": refs("CLM.Delta"), "timeout_ms": 10000, "post_delay_ms": 0})
    blocked("CLM.Delta", "resource_delta", "claim: the condensed count did not fall by exactly 1", [])
    wait("CLM.Wait", refs("CLM.Verify", "CLM.BagFull", "CLM.Wait"), err, 20)
    blocked("CLM.Blocked", "unknown_screen", "claim: the 石化古树 dialog with an agreeing condensed count was not reached", [])
    claim_resin()


def claim_resin():
    """ClaimResin (the owner, 2026-10-27 20:25: clear all the resin, at the
    highest level only): 使用 on the 40 原粹树脂 row (the first row; 2倍产出
    today) when the dialog's bar shows at least 40, verified as −40 on the
    result page. ContinueResin / LeaveResin: 继续挑战 while 40 remain,
    退出秘境 below that. The bars differ: the dialog shows 脆弱, 浓缩, the
    ratio and 原石; the result page has no 原石 entry."""
    ratio = [[r"^(\d+)\s*/\s*\d+$", "$1"]]
    ocr("Read.TreeResin", r"^\d+$", [1130, 18, 150, 46], replace=ratio)
    ocr("Read.ResinRow", "原粹树脂", [550, 385, 330, 45])
    ocr("Read.ResinUse", "^使用$", [985, 388, 160, 52])
    ocr("Read.ResultResin", r"^\d+$", [1230, 15, 170, 50], replace=ratio)
    # With no condensed resin the dialog's second row offers 须臾树脂
    # instead (2026-10-28 04:42), so the resin claim recognizes the dialog
    # by its title and the 原粹树脂 row, not by the condensed row.
    combo("Sig.TreeResin", "And", ["Lbl.Tree", "Read.ResinRow"])
    combo("CLR.Skip", "Or", ["Dm.Outside", "Sig.Result"])
    lst, err = refs("CLR.Snap"), refs("CLR.Blocked")
    entry("ClaimResin", lst, err)
    add({"name": "CLR.Snap", "recognition": {"type": "And", "all_of": ["Sig.TreeResin", "Read.TreeResin"]},
         "action": {"type": "AliceSnapshot", "snapshot": {"id": "claim_resin_before", "readings": [number("resin", "Read.TreeResin")]}},
         "next": refs("CLR.Use"), "on_error": err, "timeout_ms": 10000, "post_delay_ms": 0, "max_hit": 1})
    gated("CLR.Use", {"type": "And", "all_of": ["Sig.TreeResin", "Read.TreeResin"]},
          {"readings": [text("title", "Lbl.Tree"), text("row", "Read.ResinRow"), text("use", "Read.ResinUse"), number("resin", "Read.TreeResin")],
           "when": {"all": [{"roi": "title", "equals": "石化古树"}, {"roi": "row", "contains": "40个原粹树脂"},
                            {"roi": "use", "equals": "使用"}, {"roi": "resin", "min": 40}]}, "click": "use"},
          refs("CLR.Verify", "CLM.BagFull", "CLR.Wait"), err, post=800, max_hit=1)
    add({"name": "CLR.Verify", "recognition": {"type": "And", "all_of": ["Sig.Result", "Read.ResultResin"]},
         "action": {"type": "AliceVerifyDelta", "verify_delta": {"readings": [number("resin", "Read.ResultResin")],
                    "checks": [{"snapshot": "claim_resin_before", "roi": "resin", "equals": {"value": "-40"}, "drift": "1"}]}},  # resin regenerates 1 per 8 min
         "on_error": refs("CLR.Delta"), "timeout_ms": 10000, "post_delay_ms": 0})
    blocked("CLR.Delta", "resource_delta", "claim: the original resin did not fall by exactly 40", [])
    wait("CLR.Wait", refs("CLR.Verify", "CLM.BagFull", "CLR.Wait"), err, 20)
    blocked("CLR.Blocked", "unknown_screen", "claim: the 石化古树 dialog with a readable resin count was not reached", [])
    c_err = refs("CLM.Blocked")
    entry("ContinueResin", refs("RS.ContinueResin"), c_err)
    gated("RS.ContinueResin", {"type": "And", "all_of": ["Sig.Result", "Read.ResultResin"]},
          {"readings": [text("go", "Lbl.ResultContinue"), number("resin", "Read.ResultResin")],
           "when": {"all": [{"roi": "go", "equals": "继续挑战"}, {"roi": "resin", "min": 40}]}, "click": "go"},
          refs("RS.Back", "RS.Wait"), c_err, post=4000, max_hit=1)
    entry("LeaveResin", refs("RS.LeaveResin"), c_err)
    gated("RS.LeaveResin", {"type": "And", "all_of": ["Sig.Result", "Read.ResultResin"]},
          {"readings": [text("leave", "Lbl.ResultLeave"), number("resin", "Read.ResultResin")],
           "when": {"all": [{"roi": "leave", "equals": "退出秘境"}, {"roi": "resin", "max": 39}]}, "click": "leave"},
          refs("RS.Out", "RS.O.Wait"), c_err, post=6000, max_hit=1)
