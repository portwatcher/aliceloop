# Windows keyboard and mouse input

Windows uses the [Interception driver](https://github.com/oblitum/Interception)
for every keyboard and mouse operation. This is software that sends packets
through an installed keyboard/mouse filter driver, similar to a macro utility;
it does not turn the computer into a physical USB macro device. Android uses
Maa's ADB controller. There is no input backend selector or fallback.

## Automatic setup

1. Open AliceLoop normally. Its existing dependency manager checks the input
   driver along with MaaFramework and its models. When absent, it downloads
   the [official v1.0.1 release](https://github.com/oblitum/Interception/releases/tag/v1.0.1)
   and verifies both the archive and installer against pinned SHA-256 values.
2. Approve the Windows administrator permission prompt. AliceLoop runs the
   official installer with `/install`, using its existing UAC launcher.
3. The dependency gate shows **需要重启 Windows**. Save other work, restart
   Windows yourself, then reopen AliceLoop with a keyboard and mouse connected.
   AliceLoop never restarts the computer automatically.
4. Run or cook normally. For a terminal setup, `aliceloop runtime install`
   uses this same dependency, and `aliceloop doctor` reports its current status.

Already usable drivers cause no download or permission prompt. After an
installation, the receipt under `runtime/interception/installed-boot` records
Windows' kernel boot timestamp. Another app start or install click on that
boot waits for restart instead of reinstalling. After a new boot, a driver
that remains unusable is reported as a device or system problem rather than
asking for endless restarts. A canceled permission prompt or failed download
can be retried; verified archives and partial downloads are reused. Partial
registration is repaired by the official installer on the next attempt.

Driver installation is a system operation. An installer Windows has already
started is allowed to finish if AliceLoop closes; it is not killed mid-update.
Recipes and configuration cannot override the download source or digests.
The release cache retains the upstream archive and its included license
materials; AliceLoop does not bundle driver or installer binaries. Their
upstream license remains separate. The upstream README lists Windows XP
through Windows 10 as tested; actual installation, reboot detection and game
input on Windows hardware remain **unverified** here.

For manual recovery, download the official release, extract it, and run
`install-interception.exe /install` from an Administrator terminal in its
`command line installer` directory, then restart Windows. A manually installed
driver is detected without being installed again.

## Delivery and failure behavior

AliceLoop opens `\\.\interception00` through `\\.\interception19`, queries
hardware IDs, and retains the first attached keyboard (slots 00–09) and mouse
(10–19). It writes the driver's `IOCTL_WRITE` packets directly with pure-Go
Windows calls. It needs no Interception DLL, compiler, Maa library or network
request for these input calls. A recipe still needs its usual Maa runtime and
recognition resources.

The input connection installs no capture filters, event hooks or receive
loop; the system driver installed during setup is the keyboard/mouse filter.
The user's physical keyboard and mouse remain usable. Missing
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

These checks still need a real Windows host:

- Launch the console without the driver. Verify download, checksum validation,
  UAC approval/decline, successful installation and the pending restart gate.
  Relaunch before reboot: no repeated download or UAC. Restart Windows and
  verify the gate clears only when both devices are usable. Verify `doctor`
  reports RESTART before reboot, and an unusable device after reboot is not
  treated as another installation or restart request.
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
