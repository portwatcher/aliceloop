"""Stage domain, part 2: the owner's rotation inside a running challenge
(the countdown "04:58" is the in-combat signal), as gated cycles:

  八重神子 (4): E three times (the cue for the next E is a 杀生樱 on the
  field; not perceived here, so the presses are spaced by the cast time);
  桑多涅 (1): E, then a held LMB (charged attack; the fill bar left of
  center is not perceived, the hold is 2 s); 奥黛塔 (2): E, and a second E
  after the first animation; 迪奥娜 (3): E held 1 s (shield).

Each cycle starts only on a fresh frame with the countdown. Low health
(the active bar turns red; the owner's rule is 30 %): 迪奥娜 and Q, twice
at most; red health a third time: ESC and 确认 退出秘境 at once. The
owner's "leave when a member falls" is not perceivable in a fight: the
party column turns translucent (2026-10-26 frames: a standing member's bar
read as empty), so that rule is approximated by the red-health exit. The
game's own 300 s countdown caps the challenge; 40 cycles cap the run. When
the countdown is gone (won, failed or left) nothing matches and the run
stops on the frame; claiming the reward is a separate, not yet observed
step."""

from domain import WORLD, leave
from genshin import KEY_1, KEY_2, KEY_3, KEY_4, KEY_E, KEY_Q, LMB, add, blocked, combo, entry, gated, refs, text, wait

FIGHT = ["DM.ExitConfirm", "CB.Heal", "CB.Exit", "CB.Gate", "CB.F.Wait"]


def build():
    lst, err = refs(*FIGHT), refs("CB.F.Blocked")
    entry("Fight", lst, err)  # resume inside a running challenge
    combo("Cb.Running", "And", ["Sig.World", "Read.Timer"])
    combo("Cb.Low", "And", ["Cb.Running", "Hp.Red"])
    timer = {"roi": "timer", "contains": ":"}
    readings = [text("party", "Read.Party"), text("timer", "Read.Timer")]
    leave(lst, err)
    # Red health after two heals: leave at once (ESC → 退出秘境 → 确认).
    add({"name": "CB.Exit", "recognition": {"type": "And", "all_of": ["Cb.Low"]},
         "action": {"type": "AliceSnapshot", "snapshot": {"id": "low", "readings": [
             {"name": "hp", "node": "Read.HpCur", "kind": "number"}]}},
         "next": refs("DM.ExitAsk"), "on_error": refs("DM.ExitAsk"), "timeout_ms": 5000, "post_delay_ms": 0, "max_hit": 1})
    gated("CB.Heal", {"type": "And", "all_of": ["Cb.Low"]}, {"readings": readings, "when": {"all": [WORLD, timer]}, "key": KEY_3},
          refs("CB.HealQ"), err, post=300, max_hit=2, timeout=10000)
    tap("CB.HealQ", [KEY_Q], lst, err, post=1500)
    # One cycle: gate on a fresh frame, then the four characters in turn.
    gated("CB.Gate", {"type": "And", "all_of": ["Cb.Running"]}, {"readings": readings, "when": {"all": [WORLD, timer]}, "key": KEY_4},
          refs("CB.YaeE1"), err, post=300, max_hit=40, timeout=60000)
    seq = [("CB.YaeE1", [KEY_E], 700), ("CB.YaeE2", [KEY_E], 700), ("CB.YaeE3", [KEY_E], 500),
           ("CB.ToSandrone", [KEY_1], 300), ("CB.SandroneE", [KEY_E], 500)]
    for i, (name, keys, post) in enumerate(seq):
        nxt = refs(seq[i + 1][0]) if i + 1 < len(seq) else refs("CB.Charge")
        tap(name, keys, nxt, err, post)
    gated("CB.Charge", {"type": "DirectHit"}, {"readings": readings, "when": {"all": [WORLD, timer]}, "key": LMB, "hold_ms": 2000},
          refs("CB.ToOdette"), err, post=200, max_hit=200, timeout=10000)
    seq = [("CB.ToOdette", [KEY_2], 300), ("CB.OdetteE1", [KEY_E], 1200), ("CB.OdetteE2", [KEY_E], 600),
           ("CB.ToDiona", [KEY_3], 300)]
    for i, (name, keys, post) in enumerate(seq):
        nxt = refs(seq[i + 1][0]) if i + 1 < len(seq) else refs("CB.Shield")
        tap(name, keys, nxt, err, post)
    gated("CB.Shield", {"type": "DirectHit"}, {"readings": readings, "when": {"all": [WORLD, timer]}, "key": KEY_E, "hold_ms": 1000},
          lst, err, post=300, max_hit=200, timeout=10000)
    wait("CB.F.Wait", lst, err, 60)
    blocked("CB.F.Blocked", "unknown_screen", "combat: no running challenge (countdown absent) or an unfamiliar screen; see the frame", [])


def tap(name, keys, nxt, err, post):
    add({"name": name, "recognition": {"type": "DirectHit"}, "action": {"type": "ClickKey", "keys": keys},
         "next": nxt, "on_error": err, "pre_delay_ms": 0, "post_delay_ms": post, "rate_limit_ms": 0, "timeout_ms": 10000,
         "max_hit": 400})
