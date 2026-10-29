"""Stage coffee: snapshot the battery on the handbook while the coffee card
is open, 前往, F on the barista (汀曼大师), order 汀曼特调, confirm 获得, back to
the handbook and verify battery +80 (AliceVerifyDelta)."""

from handbook import COLS, chain, close_hint, skip_done, talk
from zzz import (F2, F_KEY, R_MENU, add, blocked, combo, done, entry, gated, number, ocr, point, presence,
                 refs, retry, scr, text, wait)


def build():
    ocr("Read.TeleportAsk", "是否立即传送", R_MENU)
    ocr("Read.Confirm", "^确认$", R_MENU)
    ocr("Read.CoffeePrompt", "曼大师", [380, 60, 520, 220])  # the barista's focused label 汀曼大师; Maa OCR reads 汀 as 打 here
    ocr("Read.CoffeeAsk", "喝点什么", R_MENU)  # 想喝点什么 (2026-10-25) and 想要喝点什么 (2026-10-27)
    ocr("Read.Tinman", "汀曼特调", R_MENU)
    ocr("Read.CoffeeLeave", "^不喝了$", R_MENU)
    ocr("Read.Obtained", "^获得", R_MENU)
    point("Pt.DialogueAdvance", 960, 930)
    combo("Coffee.Open", "Or", [f"Col{c}.CoffeeOpen" for c in COLS])
    for c in COLS:
        combo(f"Col{c}.CoffeeDone", "And", ["Is.Handbook", f"Col{c}.Coffee", f"Col{c}.Done"])
    combo("Coffee.Done", "Or", [f"Col{c}.CoffeeDone" for c in COLS])
    combo("Coffee.Prompt", "And", ["Is.City", "Read.CoffeePrompt"])

    b_list = refs("CF.Order", "CF.Talk", "CF.Interact", "CF.ConfirmTeleport", *[f"CF.Go.Col{c}" for c in COLS], "CF.B.Wait")
    c_list = refs("CF.Verify", "CF.C.Obtained", "CF.C.CloseHint", "CF.C.Leave", "CF.C.Talk", "CF.C.OpenHandbook", "CF.C.Wait")
    b_err, c_err = refs("CF.B.Retry", "CF.B.Blocked"), refs("CF.C.Retry", "CF.C.Blocked")
    retry("CF.B.Retry", b_list)
    retry("CF.C.Retry", c_list)

    # Skip only on the observed complete card (1/1).
    a_list, a_err = chain("CF.A", ["CF.Snapshot", "CF.Skip"], "coffee: the handbook with an open coffee card was not reached", scan=True)
    skip_done("CF.Skip", {"type": "Or", "any_of": ["Coffee.Done"]})
    entry("Coffee", a_list, a_err)
    add({"name": "CF.Snapshot", "recognition": {"type": "Or", "any_of": ["Coffee.Open"]},
         "action": {"type": "AliceSnapshot", "snapshot": {"id": "coffee_before", "readings": [number("battery", "Read.Battery")]}},
         "next": b_list, "on_error": b_err, "timeout_ms": 30000, "post_delay_ms": 0})
    for c in COLS:
        gated(f"CF.Go.Col{c}", {"type": "Or", "any_of": [f"Col{c}.CoffeeOpen"]},
              {"readings": [text("title", f"Col{c}.Coffee"), text("open", f"Col{c}.Open"), text("go", f"Col{c}.Go")],
               "when": {"all": [{"roi": "title", "contains": "咖啡"}, {"roi": "open", "contains": "0/1"}, {"roi": "go", "equals": "前往"}]}, "click": "go"},
              b_list, b_err, post=2500, max_hit=2)
    gated("CF.ConfirmTeleport", scr("teleport_confirm"),
          {"readings": [text("ask", "Read.TeleportAsk"), text("confirm", "Read.Confirm")],
           "when": {"all": [{"roi": "ask", "contains": "是否立即传送"}, {"roi": "confirm", "equals": "确认"}]}, "click": "confirm"},
          b_list, b_err, post=6000, max_hit=2)
    gated("CF.Interact", {"type": "And", "all_of": ["Coffee.Prompt"]},
          {"readings": [text("hud", "Read.Hud"), text("prompt", "Read.CoffeePrompt")],
           "when": {"all": [{"roi": "hud", "contains": "快捷轮盘"}, {"roi": "prompt", "not_empty": True}]}, "key": F_KEY},
          b_list, b_err, post=2000, max_hit=2)
    gated("CF.Order", {"type": "And", "all_of": ["Sig.Coffee", "Read.Tinman"]},
          {"readings": [text("drink", "Read.Tinman")], "when": {"roi": "drink", "contains": "汀曼特调"}, "click": "drink"},
          c_list, c_err, post=2500, max_hit=1)
    talk("CF.Talk", b_list, b_err, max_hit=4)
    wait("CF.B.Wait", b_list, b_err, 40)
    blocked("CF.B.Blocked", "unknown_screen", "coffee: no step toward the order matched (prompt, dialogue or menu not as calibrated)", b_list)

    add({"name": "CF.Verify", "recognition": {"type": "Or", "any_of": ["Is.Handbook"]},
         "action": {"type": "AliceVerifyDelta", "verify_delta": {"readings": [number("battery", "Read.Battery")],
                    # The battery regenerates 1 per 6 min between the handbook snapshot
                    # and this check (23 → 104 for the 80 on 2026-10-30 05:12).
                    "checks": [{"snapshot": "coffee_before", "roi": "battery", "equals": {"value": "80"}, "drift": "2"}]}},
         "on_error": c_err, "post_delay_ms": 0})
    gated("CF.C.Obtained", scr("obtained"),
          {"readings": [text("title", "Read.Obtained"), text("confirm", "Read.Confirm")],
           "when": {"all": [{"roi": "title", "contains": "获得"}, {"roi": "confirm", "equals": "确认"}]}, "click": "confirm"},
          c_list, c_err, post=1500)
    gated("CF.C.Leave", {"type": "And", "all_of": ["Sig.Coffee", "Read.CoffeeLeave"]},
          {"readings": [text("leave", "Read.CoffeeLeave")], "when": {"roi": "leave", "equals": "不喝了"}, "click": "leave"},
          c_list, c_err, post=1500, max_hit=2)
    close_hint("CF.C.CloseHint", c_list, c_err)
    talk("CF.C.Talk", c_list, c_err, max_hit=10)
    # The 获得 receipt can pop up between this node's recognition and its
    # authorization frame (2026-10-29 02:34:57: the city was recognized,
    # the fresh frame showed the receipt, the HUD read empty), so a refused
    # authorization here retries the list, which then closes the receipt.
    gated("CF.C.OpenHandbook", scr("city"),
          {"readings": [text("hud", "Read.Hud")], "when": {"roi": "hud", "contains": "快捷轮盘"}, "key": F2},
          c_list, c_list, post=1500)
    wait("CF.C.Wait", c_list, c_err, 80)
    blocked("CF.C.Blocked", "unknown_screen", "coffee: after the order, no step back to the handbook matched", c_list)

    # Probe: open the coffee menu from the dialogue, never order.
    add({"name": "MenuProbe", "recognition": {"type": "DirectHit"}, "action": {"type": "DoNothing"},
         "next": refs("MenuProbe.Seen", "MenuProbe.Advance"), "timeout_ms": 20000, "post_delay_ms": 0})
    add({"name": "MenuProbe.Seen", "recognition": {"type": "And", "all_of": ["Sig.Coffee", "Read.Tinman"]},
         "action": {"type": "DoNothing"}, "post_delay_ms": 0})
    gated("MenuProbe.Advance", {"type": "And", "all_of": ["Sig.Coffee", "Read.CoffeeAsk"]},
          {"readings": [text("ask", "Read.CoffeeAsk"), presence("next", "Pt.DialogueAdvance")],
           "when": {"all": [{"roi": "ask", "contains": "喝点什么"}, {"roi": "next", "not_empty": True}]}, "click": "next"},
          refs("MenuProbe.Seen", "MenuProbe.Advance"), [], post=1500, max_hit=2, timeout=20000)

