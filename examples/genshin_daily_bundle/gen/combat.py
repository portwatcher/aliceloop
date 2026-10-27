"""Stage domain, part 2: the owner's rotation inside a running challenge
(the countdown "04:58" is the in-combat signal), as gated cycles:

  迪奥娜 (3): E held 1 s (shield), then the middle button (lock-on);
  八重神子 (4): E three times (the cue for the next E is a 杀生樱 on the
  field; not perceived here, so the presses are spaced by the cast time),
  then Q; 桑多涅 (1): E, then a held LMB (charged attack; the fill bar left
  of center is not perceived, the hold is 2 s); 奥黛塔 (2): E, and a second
  E after the first animation.

Each character's switch is its own gated step on a fresh frame with the
countdown, so a 使用道具复苏角色 dialog (opened by switching to a fallen
member) is seen before anything else is pressed; the character's own
presses then run as one macro at the game's rhythm (BetterGI's combat
scripts do the same: the controller keeps the timing, not the console
round trips of 2026-10-27, which stretched a cycle to about ten seconds).
Low health (the active bar turns red; the owner's rule is 30 %): 迪奥娜
and Q, twice at most; red health a third time: ESC and 确认 退出秘境 at
once. The owner's "leave when a member falls" is not perceivable in a
fight: the party column turns translucent (2026-10-26 frames: a standing
member's bar read as empty), so that rule is approximated by the red-health
exit. The game's own 300 s countdown caps the challenge; 40 cycles cap the
run. When the countdown is gone (won, failed or left) nothing matches and
the run stops on the frame; claiming the reward is claim.py's part."""

from domain import WORLD, leave
from genshin import ESC, KEY_1, KEY_2, KEY_3, KEY_4, KEY_E, KEY_Q, LMB, MMB, add, blocked, combo, entry, gated, ocr, refs, scr, text, wait

FIGHT = ["CB.Won", "CB.ReviveCancel", "CB.FailedLeave", "DM.ExitConfirm", "CB.Heal", "CB.Exit", "CB.Gate", "CB.F.Wait"]


def tap_step(key):
    return {"key": key}


def hold_step(key, ms):
    return {"key": key, "hold_ms": ms}


def wait_step(ms):
    return {"wait_ms": ms}


def build():
    lst, err = refs(*FIGHT), refs("CB.F.Blocked")
    entry("Fight", lst, err)  # resume inside a running challenge
    combo("Cb.Running", "And", ["Sig.World", "Read.Timer"])
    combo("Cb.Low", "And", ["Cb.Running", "Hp.Red"])
    timer = {"roi": "timer", "contains": ":"}
    readings = [text("party", "Read.Party"), text("timer", "Read.Timer")]
    leave(lst, err)
    # Won: the countdown gives way to "812秒后自动退出" (2026-10-27, 45 s
    # into the challenge with the macros); the run ends here, passed, and
    # FindReward takes over. Without this the fight list waited 60 rounds.
    add({"name": "CB.Won", "recognition": {"type": "And", "all_of": ["Sig.World", "Read.AutoExit"]},
         "action": {"type": "AliceSnapshot", "snapshot": {"id": "won", "readings": [
             {"name": "hp", "node": "Read.HpCur", "kind": "number"}]}}, "post_delay_ms": 0})
    # Red health after two heals: leave at once (ESC → 退出秘境 → 确认).
    add({"name": "CB.Exit", "recognition": {"type": "And", "all_of": ["Cb.Low"]},
         "action": {"type": "AliceSnapshot", "snapshot": {"id": "low", "readings": [
             {"name": "hp", "node": "Read.HpCur", "kind": "number"}]}},
         "next": refs("DM.ExitAsk"), "on_error": refs("DM.ExitAsk"), "timeout_ms": 5000, "post_delay_ms": 0, "max_hit": 1})
    gated("CB.Heal", {"type": "And", "all_of": ["Cb.Low"]}, {"readings": readings, "when": {"all": [WORLD, timer]}, "key": KEY_3},
          refs("CB.ReviveCancel", "CB.HealQ"), err, post=300, max_hit=2, timeout=10000)
    tap("CB.HealQ", [KEY_Q], lst, err, post=1500)

    def step(name, key, nxt, hold=None, post=100):
        """One gated press on a fresh frame of the running challenge; a
        refused step (the countdown hidden by an effect) returns to the
        fight list, never stops the run. No settle delays: each step
        already costs a capture and two readings."""
        req = {"readings": readings, "when": {"all": [WORLD, timer]}, "key": key}
        if hold:
            req["hold_ms"] = hold
        gated(name, {"type": "And", "all_of": ["Cb.Running"]}, req, refs("CB.ReviveCancel", *nxt), lst,
              post=post, max_hit=200, timeout=10000, pre=0, rate=0)

    def macro(name, steps, nxt, post=100):
        """One character's presses as one timed macro, gated like a step."""
        gated(name, {"type": "And", "all_of": ["Cb.Running"]}, {"readings": readings, "when": {"all": [WORLD, timer]}, "macro": steps},
              refs("CB.ReviveCancel", *nxt), lst, post=post, max_hit=200, timeout=15000, pre=0, rate=0)

    # One cycle (2026-10-27: 迪奥娜's shield first, after 奥黛塔 and 迪奥娜
    # fell in the first live attempt). The middle button locks the camera
    # on the nearest enemy (the game's 锁定辅助): without it the flying
    # enemies left the view (击败怪物 0/2 after 2.5 minutes).
    # The owner watched the 20:10 fight: a switch, then five seconds before
    # the first press; the charged attack half a second after E and too
    # short (it must be held at least three seconds); 迪奥娜's shield gone
    # by the time the next switch came. One macro now carries 迪奥娜 (3, E
    # held 1 s, the middle button), 八重神子 (4, E E E, Q) and 奥黛塔 (2, E, E)
    # with the switches inside it, 4.9 s at the game's rhythm; those keys
    # do nothing to a revive dialog. 桑多涅's switch stays a step of its own,
    # since her macro holds the mouse button for 3.2 s right after E; the
    # dialog check runs before it.
    gated("CB.Gate", {"type": "And", "all_of": ["Cb.Running"]}, {"readings": readings, "when": {"all": [WORLD, timer]}, "macro": [
        tap_step(KEY_3), wait_step(250), hold_step(KEY_E, 1000), wait_step(100), tap_step(MMB), wait_step(100),
        tap_step(KEY_4), wait_step(250), tap_step(KEY_E), wait_step(700), tap_step(KEY_E), wait_step(700), tap_step(KEY_E), wait_step(300), tap_step(KEY_Q),
        wait_step(200), tap_step(KEY_2), wait_step(250), tap_step(KEY_E), wait_step(600), tap_step(KEY_E)]},
          refs("CB.ReviveCancel", "CB.ToSandrone"), lst, post=100, max_hit=40, timeout=60000, pre=0, rate=0)
    step("CB.ToSandrone", KEY_1, ["CB.Sandrone"])
    # The charge must face an enemy (the owner, 20:40): the middle button
    # (the game's 锁定辅助, on) turns the camera to the nearest one right
    # before the 3.2 s hold; BetterGI keeps a targeting loop for the same.
    macro("CB.Sandrone", [tap_step(KEY_E), wait_step(150), tap_step(MMB), wait_step(100), hold_step(LMB, 3200)], [])
    # A world frame whose countdown is hidden (effects) is waited on too;
    # after the fight ends this waits 60 rounds, then stops.
    add({"name": "CB.F.Wait", "recognition": scr("world", "unknown"), "action": {"type": "DoNothing"},
         "next": lst, "on_error": err, "timeout_ms": 30000, "rate_limit_ms": 500, "post_delay_ms": 0, "max_hit": 60})
    # Switching to a fallen member opens 使用道具复苏角色 (revive with food;
    # 2026-10-27): never 确认 — 取消, then leave the domain (a member fell).
    ocr("Read.ReviveAsk", "使用道具复苏角色", [500, 170, 600, 90])
    combo("Cb.Revive", "And", ["Read.ReviveAsk", "Lbl.Cancel"])
    b_list, b_err = refs("CB.ReviveCancel", "CB.FailedLeave", "DM.ExitConfirm", "CB.Leave", "CB.B.Wait"), refs("CB.F.Blocked")
    entry("Bail", b_list, b_err)
    gated("CB.ReviveCancel", {"type": "And", "all_of": ["Cb.Revive"]},
          {"readings": [text("ask", "Read.ReviveAsk"), text("cancel", "Lbl.Cancel")],
           "when": {"all": [{"roi": "ask", "contains": "复苏"}, {"roi": "cancel", "equals": "取消"}]}, "click": "cancel"},
          b_list, b_err, post=1000, max_hit=2)
    # 挑战失败: 退出秘境 (never 复苏; the page also gives up by itself).
    ocr("Read.Failed", "挑战失败", [600, 190, 400, 100])
    ocr("Read.FailedLeave", "^退出秘境$", [520, 795, 240, 60])
    gated("CB.FailedLeave", {"type": "And", "all_of": ["Read.Failed", "Read.FailedLeave"]},
          {"readings": [text("failed", "Read.Failed"), text("leave", "Read.FailedLeave")],
           "when": {"all": [{"roi": "failed", "contains": "挑战失败"}, {"roi": "leave", "equals": "退出秘境"}]}, "click": "leave"},
          b_list, b_err, post=6000, max_hit=1)
    gated("CB.Leave", {"type": "And", "all_of": ["Cb.Running"]}, {"readings": readings, "when": {"all": [WORLD, timer]}, "key": ESC},
          b_list, b_err, post=1000, max_hit=2)
    wait("CB.B.Wait", b_list, b_err, 20)
    blocked("CB.F.Blocked", "unknown_screen", "combat: no running challenge (countdown absent) or an unfamiliar screen; see the frame", [])


def tap(name, keys, nxt, err, post):
    add({"name": name, "recognition": {"type": "DirectHit"}, "action": {"type": "ClickKey", "keys": keys},
         "next": nxt, "on_error": err, "pre_delay_ms": 0, "post_delay_ms": post, "rate_limit_ms": 0, "timeout_ms": 10000,
         "max_hit": 400})
