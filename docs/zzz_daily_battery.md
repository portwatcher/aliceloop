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
card setup screen. A few naturally regenerated points may remain because they
cannot fund a card. Refill dialogs are cancelled; reserve charge, Ether Batteries,
Polychrome, and instant-combat items are not used by the recipe.

When the game runs as administrator, an ordinary AliceLoop process requests UAC
for its controller helper. A running AliceLoop console at the same privilege
level can perform multiple runs without requesting elevation for each one. The
normal helper path keeps OCR and the console in the original process.

The regression scenario covers 240 → 140 → 40 → 0, including the final reduction
from five cards to two, mid-combo interruption, held-key release, refill
cancellation, and waiting on an unknown screen. Real-game acceptance on
2026-10-25 consumed 100 + 100 + 40 battery and finished with 1 naturally
regenerated point remaining.
