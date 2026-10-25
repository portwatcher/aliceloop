# Zenless Zone Zero daily Battery Charge

Install local OCR once, then run the recipe with ZZZ open and logged in:

```powershell
.\aliceloop.exe runtime install
.\aliceloop.exe run examples/zzz_daily_battery.alice.yaml --ui
```

The recipe was verified against the Chinese PC interface with a 1280×720 client
area. Its pixel steps use a 1920×1080 reference and scale to other 16:9 client
sizes. Other interface languages need their menu labels and navigation checked.
Use a squad that can clear the selected HIA difficulty. Keep the Windows desktop
unlocked and the game available for foreground input.

The run opens the handbook, selects Training → Combat Simulation → Basic
Materials, confirms teleportation, and uses the selected material preset. Combat
input requires a visible character HP reading; unrecognized screens wait. Color
reflexes also require that combat HUD, so menu colors cannot start a parry.

Results use their own battery and button regions. A remaining balance of at least
100 can repeat the stage directly. With less, the run returns to setup, disables
randomized full-stage mode, opens the enemy card editor, and removes cards until
the selected cost fits the balance.
Each card costs 20 battery. The existing material type is retained; an edited
preset keeps the smaller card count for subsequent runs.

Completion requires an observed remaining balance below 20 on the results or
card setup screen, extracted from exactly one balance/cost reading. A noisy
icon digit or a missing/ambiguous ratio cannot satisfy that check. A few naturally
regenerated points may remain because they
cannot fund a card. Refill dialogs are cancelled; reserve charge, Ether Batteries,
Polychrome, and instant-combat items are not used by the recipe.

When the game runs as administrator, an ordinary AliceLoop process requests UAC
for its controller helper. A running AliceLoop console at the same privilege
level can perform multiple runs without requesting elevation for each one. The
normal helper path keeps OCR and the console in the original process. To retain
one Windows connection while changing recipes or running again, start
`aliceloop serve --keep-connected`. Approve its game controller once, then reuse
that console. The console stays unelevated. Changing targets or exiting the
console closes the retained connection; held keys are released after every run.

The combat loop is an input automation baseline. It checks reflexes between
steps and at 50ms intervals inside waits, repeated-click intervals, and key/mouse
holds when the driver supports key toggles. Capture, OCR, and input add latency;
this interval is not a guaranteed reaction time. Full tick OCR and other driver
calls can still leave detection gaps. Cheap color guards run before HP OCR, and
reflex macros do not recursively interrupt themselves.

Gold/Red Flash matching requires a rise in the matching pixel fraction as well
as its absolute threshold. The first sample establishes a baseline; a static
yellow wall no longer triggers on every check. Short per-action cooldowns also
limit repeated inputs. Camera movement and attack effects can still trigger false
positives, and small or brief flashes can be missed. A reflex log confirms that
its input macro ran, not that the game accepted a perfect assist or dodge. No
measured perfect-assist success rate is claimed. This battery-only example does
not perform coffee, scratch cards, or video-store management. Use the
[full daily recipe](zzz_daily.md) for those chores and activity reward claims.

The regression scenario covers 240 → 140 → 40 → 0, including the final reduction
from five cards to two, mid-combo interruption, held-key release, refill
cancellation, and waiting on an unknown screen. Real-game acceptance on
2026-10-25 consumed 100 + 100 + 40 battery and finished with 1 naturally
regenerated point remaining.
