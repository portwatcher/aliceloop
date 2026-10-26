# Zenless Zone Zero full daily routine

With the Chinese PC client open and logged in, start in the city with menus
closed and the shortcut-wheel HUD visible:

```powershell
.\aliceloop.exe runtime install
.\aliceloop.exe run examples/zzz_daily.alice.yaml --ui
```

Install the runtime only once. Keep the desktop unlocked and use a squad that
can clear the selected HIA difficulty. The recipe was calibrated on a 1280×720
client area; pixel actions scale from a 1920×1080 reference to other 16:9 sizes.
Other languages, city vendors, and changed layouts need their labels checked.
This recipe needs local Maa OCR, without a model endpoint or API key.

The routine proceeds through observed stages:

1. Find the coffee card in the handbook, follow its own **前往** button, and order
   **汀曼特调**. The verified purchase supplies 80 battery. A completed coffee
   card skips the order.
2. Follow the daily lottery card. The verified district routes to a free snack
   blind box: select a box and open it once. This is the handbook's daily task;
   it does not use character gacha. Other lottery vendor screens are not yet
   calibrated.
3. Open the video-store management dialogue, dismiss yesterday's ledger, select
   a promoter if empty, and use **推荐上架** to fill the three tape slots. The
   recommendation shelves the tapes directly. After all three requested themes
   are blue and the promoter bonus is visible, start business and acknowledge
   both confirmation dialogs. Manual selection when **推荐上架** is absent has
   not been calibrated; an unfamiliar catalog waits instead of shelving arbitrary
   tapes.
4. Claim the 400 activity reward. All four 100/200/300/400 claimed checkmarks
   must be observed before entering HIA; activity reaching 400 alone is not
   sufficient.
5. Clear available battery using the [battery routine](zzz_daily_battery.md).
   Each enemy card costs 20. Completion requires an observed remaining balance
   below 20; refill currency and instant-combat items are not used.

Daily cards move and completed cards can reorder. Each card's title anchors its
own progress and button; a neighboring card's `1/1` cannot skip an unfinished
task. Unknown screens wait. Use `--max-ticks N` to stop an unrecognized flow after
a bounded number of observations.

Start a new run on each daily cycle. `--resume` keeps verified stages from the
same interrupted run and must not be used to start a new day. Repeated runs skip
chores whose handbook cards are already complete. Normal Windows UAC applies;
`aliceloop serve --keep-connected` can reuse one approved, target-bound controller
across runs in that console session.

## Validation recorded on 2026-10-25

Real-game calibration completed the 80-battery coffee order, free blind box,
promoter and recommended tapes, business opening, and activity claims. The
integrated rerun observed the completed chores, claimed the remaining 400-tier
reward, and entered HIA. All four reward checkmarks were captured. Combat then
consumed 100 + 40 + 40 battery, including naturally regenerated points, and the
final setup screen showed **0/40**. This was iterative calibration and reruns,
not a fresh-day unattended run from an untouched account state.

That run exposed a battery icon OCR error (`4 39/40`) which falsely finished with
39 remaining. The final recipe extracts the unambiguous `39/40` ratio; regression
coverage verifies the remaining affordable card is played. The final native
40-battery run used a narrower crop while preserving the approved controller.

Offline coverage exercises a fresh full routine, completed-task skips,
recommendation use, unclaimed activity preventing combat/completion, affordable
partial stages, and input interruption/release. Flash polling and static-color
filters are covered by tests; no measured real-game perfect-assist success rate
is claimed. See the battery guide for the remaining recognition and latency
limits.

## Pipeline bundle (2026-10-27)

[examples/zzz_daily_bundle](../examples/zzz_daily_bundle) ports the first chore
to the pipeline path (design §9 M4). Its ROIs are raw client pixels of a
1280×720 client. Entries (`bundle run … --entry NODE`):

- `Observe` classifies every frame against the screen catalog and never sends
  input: `title`, `city`, `handbook_daily`, `teleport_confirm`, `coffee_shop`,
  `video_store`, `lottery`, `obtained`, `login_event`, `monthly_card`,
  `battery_refill`, otherwise `unknown`.
- `Handbook` goes from the title screen or the city to the handbook's daily
  page, closing the login event and claiming the monthly-card delivery.
- `Coffee` snapshots the battery on the handbook while the coffee card shows
  `0/1`, follows that card's **前往**, presses F only while the barista's
  label 汀曼大师 is in focus, orders 来杯「汀曼特调」！, confirms 获得, returns
  to the handbook and verifies the battery rose by exactly 80.

Every click and key is an `AliceRequire` authorized on a fresh frame; fixed
points (the dialogue advance, the event close button) are `DirectHit` readings
whose box is their ROI. Loading screens are `unknown` and only waited on.

Live run on 2026-10-27, 02:01–02:02 JST, through the retained console
controller after one UAC approval: battery **240 → 320**, delta `80` verified
by `AliceVerifyDelta`, coffee card completed. Calibration facts that differed
from 2026-10-25:

- 前往 teleports without a 是否立即传送 dialog.
- The greeting reads 想要喝点什么 (the old label was 想喝点什么); the bundle
  matches 喝点什么.
- Maa OCR reads the barista's label 汀曼大师 above the counter as 打曼大师; the
  prompt reading matches 曼大师.
- The order is a dialogue choice (来杯「汀曼特调」！ / 来杯「鲜萃红茶」！ / 不喝了),
  and the result is a 获得 80 电量 panel with 确认.
- Battery may exceed 240: the coffee raised a full 240/240 to 320/240.

The lottery, video store, activity rewards and combat are not ported yet; the
`video_store`, `lottery`, `teleport_confirm` and `battery_refill` signatures
have not been observed on live frames.
