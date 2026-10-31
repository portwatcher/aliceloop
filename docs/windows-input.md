# Windows keyboard and mouse input

Windows uses the [Interception driver](https://github.com/oblitum/Interception)
for every keyboard and mouse operation. This is software that sends packets
through an installed keyboard/mouse filter driver, similar to a macro utility;
it does not turn the computer into a physical USB macro device. Android uses
Maa's ADB controller. There is no input backend selector or fallback.

## Setup

1. Download the driver installer from the project's
   [official release](https://github.com/oblitum/Interception/releases/tag/v1.0.1).
2. Extract it and open an Administrator terminal in its command-line installer
   directory. Run `install-interception.exe` for its instructions, then
   `install-interception.exe /install`.
3. Restart Windows and connect a keyboard and mouse.
4. Run `aliceloop doctor`. Its `Windows input` row should say
   `OK — Interception keyboard and mouse`.
5. Run or cook a recipe normally. Windows recipes always use this driver;
   `--controller` was removed. The existing administrator permission prompt
   still applies when connecting to an elevated game.

Driver installation is a separate system operation. AliceLoop neither bundles
nor installs the driver. Its binaries and installer have their own upstream
license. The upstream README lists Windows XP through Windows 10 as tested;
AliceLoop's Interception path has not been tested on Windows hardware yet.
Driver availability on a particular Windows version must be checked there.

## Delivery and failure behavior

AliceLoop opens `\\.\interception00` through `\\.\interception19`, queries
hardware IDs, and retains the first attached keyboard (slots 00–09) and mouse
(10–19). It writes the driver's `IOCTL_WRITE` packets directly with pure-Go
Windows calls. It needs no Interception DLL, compiler, Maa library or network
request for these input calls. A recipe still needs its usual Maa runtime and
recognition resources.

No physical input is intercepted: no filters, event hooks or receive loop are
installed. The user's physical keyboard and mouse remain usable. Missing
devices, access errors, driver rejection and short writes are reported.
`run` checks the driver before starting a game; `cook` checks on connection.
The elevated helper opens its own devices and sends startup errors back through
the existing authenticated pipe.

Input requires the target window in the foreground. Finite holds and drags
release on cancellation or loss of focus. Explicit `key_down` stays down until
`key_up`, session cancellation or close. Closing also retries pending releases
from failed operations on the original device handles. A release failure is
reported, with its pending state retained for another close attempt. If a
device is unplugged during a press, software cannot guarantee delivery of the
release; reconnect it and inspect the target before continuing.

Capture remains PrintWindow/BitBlt. Installing an input driver does not repair
an empty capture or guarantee that a particular application accepts input.
If Windows refuses foreground activation, focus the target and retry.

## Manual acceptance on Windows

These checks still need a real Windows host with the driver installed:

- Verify `doctor` and a run fail clearly before installation, then pass the
  driver check after installation and reboot.
- In a disposable target, verify letters, cursor keys, a finite key hold,
  left/right/middle buttons, absolute clicks, a drag, relative movement and
  wheel direction. Check coordinates on a second monitor with negative origin.
- Stop during a hold and drag, switch focus during each, and close while an
  explicit key or mouse button is down. Confirm every input is released.
- Repeat through the elevated helper, including Stop during permission and
  closing the owning process during a held input.
- Verify input and capture against the intended game. Previous SendInput game
  results are not evidence for this path.

The packet layouts and control codes follow upstream's
[driver interface implementation](https://github.com/oblitum/Interception/blob/master/library/interception.c).
Automated tests check literal kernel packets, extended-key flags, button and
wheel encoding, and release retry behavior without injecting system input.
