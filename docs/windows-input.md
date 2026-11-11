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
through Windows 10 as tested; what has been checked on Windows 11 is under
[Checked on real Windows](#checked-on-real-windows).

For manual recovery, download the official release, extract it, and run
`install-interception.exe /install` from an Administrator terminal in its
`command line installer` directory, then restart Windows. A manually installed
driver is detected without being installed again.

## Windows driver policies

The v1.0.1 drivers were built in 2012: SHA-1 signed under Microsoft's retired
cross-signing root, without the NX-compatible flag, with a writable and
executable `INIT` section. Two Windows features could refuse them: memory
integrity, and the [Windows Driver Policy](https://support.microsoft.com/en-us/windows/hardware/drivers/the-windows-driver-policy),
which stops trusting cross-signed drivers once a device has had 250 hours and
3 restarts without a violation.

On 2026-11-02 both drivers loaded on Windows 11 build 26300 with Secure Boot
and memory integrity on and the policy still counting (118.8 hours, 3 boots),
without a code integrity event. Their SHA-1 hashes are listed in the policy's
audit and enforce files, which reads as its allow list of cross-signed drivers.
A device already in enforcement has not been tried, and the installer does not
check the policy first.

The drivers are upper filters of the keyboard and mouse classes, so one that
Windows refuses is expected (not observed) to stop every keyboard and mouse
after the restart. While input works, `install-interception.exe /uninstall`
from an Administrator terminal and a restart remove them. Without input, start
Windows Recovery and from its command prompt restore the filters (these
commands have not been exercised; the Windows drive letter may differ there,
and a machine with other filters lists those too):

```text
reg load HKLM\S C:\Windows\System32\config\SYSTEM
reg add "HKLM\S\ControlSet001\Control\Class\{4D36E96B-E325-11CE-BFC1-08002BE10318}" /v UpperFilters /t REG_MULTI_SZ /d kbdclass /f
reg add "HKLM\S\ControlSet001\Control\Class\{4D36E96F-E325-11CE-BFC1-08002BE10318}" /v UpperFilters /t REG_MULTI_SZ /d mouclass /f
reg unload HKLM\S
```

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
release on cancellation or loss of focus, and a hold sends one key-down with no
auto-repeat. Explicit `key_down` stays down until `key_up` or until the driver
closes, past the process's exit if nothing closes it: destroying Maa's
controller does not. A run's session, a cook's workbench and `run --queue` each
close their driver when they end; a controller still in use after its grace
period keeps the driver open and reports the error. Closing also retries pending
releases from failed operations on the original device handles. A release
failure is reported, with its pending state retained for another close attempt.
If a device is unplugged during a press, software cannot guarantee delivery of
the release; reconnect it and inspect the target before continuing.

A key-up is always delivered: through the elevated helper it has a two-second
deadline of its own, so a caller whose context has already ended still releases
(the local driver's key-up never looked at the context).

Pause is sent as Windows' keyboard class driver reports it: the E1 prefix with
make code 1D, then 45 (Interception's `INTERCEPTION_KEY_E1`). `MapVirtualKey`
returns it as `0xE11D`; earlier builds kept only `1D` and sent Left Ctrl.

### When the elevated helper dies

The helper keeps the authoritative ledger of held input and releases it
whenever its session ends, normally or by its parent's loss. A panic inside one
operation is turned into that operation's error, after which the session
releases as for any failure; a panic in the session itself releases while it
unwinds, and the helper finally closes its Interception connection, which sends
the key-up of every key and button it wrote down.

What the helper cannot cover is its own sudden end: `TerminateProcess` (a
stalled helper reaped three seconds after Close, a person or an anti-cheat
ending it). For that the run keeps a ledger of its own: every key of a
`key_down` or of a hold in flight, the button of a tap or drag in flight, the
keys of text in flight. An entry goes only when the helper acknowledged the
release (a successful `key_up` or finished hold, a clean cancellation ACK), so
the ledger errs towards too many key-ups, which a game ignores. When the helper
process ends before the run closed it, or had to be terminated, the run opens
an Interception connection of its own and sends those key-ups: Interception
writes at the device level, below UIPI, so an unelevated process can release a
key an elevated game holds. A failure is returned by the driver's Close. What
remains: without a usable Interception device in the run's process (the driver
removed, the device unplugged), nothing can release the keys.

`InputText` supports CAPTCHA text consisting of Latin letters, digits and
spaces (1–200 bytes). It translates the whole string with the target thread's
keyboard layout before sending any key, accounts for Caps Lock, and sends
finite Shift/character strokes through Interception. An active modifier, an
unsupported character or a layout requiring Ctrl/Alt is rejected before text
input. Cancellation and focus loss release the exact scan codes already sent;
the helper retries uncertain releases before acknowledging cancellation.
This is not general Unicode input. The clipboard and keyboard layout are not
changed; an IME can still transform the result. Real game text fields and IME
behavior remain unverified.

Capture remains PrintWindow/BitBlt. Installing an input driver does not repair
an empty capture or guarantee that a particular application accepts input.
If Windows refuses foreground activation, focus the target and retry.

## Checked on real Windows

On 2026-11-02, Windows 11 build 26300 with one 1920×1080 monitor (details in
[verification.md](verification.md)):

- `aliceloop runtime install` downloaded and verified the release and installed
  after UAC approval; after a restart `doctor` reports the driver OK and every
  keyboard and mouse device still works.
- In a disposable window, messages and raw input matched what was sent: letters,
  digits, ENTER, SPACE, F5, cursor keys with the E0 prefix, a finite hold,
  left/right/middle buttons, absolute clicks to the exact pixel, a drag, relative
  movement and wheel direction (positive notches scroll down).
- Cancelling a hold or drag, and losing focus during either, released at once.
  Closing with an explicit key and the left button down released both.
- Through the elevated helper, Aion 2 (Steam JP client, NCGuard) accepted a key
  tap, a key hold, a drag, relative movement and the wheel, where SendInput had
  been ignored. Staying in the game says nothing about what its anti-cheat logs.

## Still to check

- Launch the console without the driver. Verify download, checksum validation,
  UAC approval/decline and the pending restart gate. Relaunch before reboot: no
  repeated download or UAC. Verify `doctor` reports RESTART before reboot, and an
  unusable device after reboot is not treated as another installation or restart
  request.
- Check mixed-case CAPTCHA text, leading zeros, Caps Lock and IME behavior in a real game field.
- Check coordinates on a second monitor with negative origin.
- Through the elevated helper: Stop during permission, and closing the owning
  process during a held input.
- The input-safety changes of 2026-11-11, so far checked only by tests on macOS
  (fakes of the helper's driver and of the pipe): end the helper with Task
  Manager during a `key_down` W and check that W comes up (the run's own
  Interception release); press Pause during a long capture with W held by
  `key_down`; check that a sent Pause arrives as Pause (raw input VKey 0x13,
  E1), not Left Ctrl; check that Pause stops a run while the recipe holds
  Shift, and that Ctrl+Pause (VK_CANCEL) does; tap Pause as briefly as possible
  during an elevated run; press Pause right after approving the permission
  prompt, before the helper is up. If an elevated run stops at once with
  "stopped by the Pause hotkey" without a press, the helper's first read of
  `GetAsyncKeyState`'s "pressed since the last read" bit was stale: report it.
- A device already in enforcement of the Windows Driver Policy.
- Genshin Impact and Zenless Zone Zero. Their live results predate this path, and
  previous SendInput game results are not evidence for it.

The packet layouts and control codes follow upstream's
[driver interface implementation](https://github.com/oblitum/Interception/blob/master/library/interception.c).
Automated tests check literal kernel packets, extended-key flags, button and
wheel encoding, and release retry behavior without injecting system input.

## The stop key and an elevated game

On 2026-11-03, with Aion 2 (elevated) in the foreground, an unelevated
process received neither a registered hotkey (Pause) nor the key's state
through `GetAsyncKeyState`; an elevated one received both. A run therefore
passes its stop key (`stop_hotkey`, Pause by default) to the elevated
helper as a fifth argument. The helper polls the key every 10 ms and latches it:
the key down, or `GetAsyncKeyState`'s "pressed since the last read" bit
set, stops, so a tap shorter than the poll counts, and so does a key held
or pressed while the helper was starting (the run reads the key once just
before it starts the helper, to begin that bit's window there; Windows does
not promise whose read clears it). A press cancels the operation in
progress, refuses every further input and flags each response; held input
is released at once when nothing runs, or as soon as the operation in
flight returns, whatever its outcome: a capture ignores its context and
succeeds, and a `key_down` crossed by the stop is released and answered as
stopped. The run is told by the first response, the ready handshake
included, and ends with "stopped by the Pause hotkey". A press on the
permission prompt's secure desktop reaches no process; decline the prompt
to stop there.

The run's own process still registers the hotkey for an unelevated game. A
registered hotkey matches only its exact modifiers, so the key is
registered with every set of further modifiers as well (Pause also fires
while a recipe holds Shift, Ctrl or Alt; a chord such as Ctrl+Alt+End still
needs Ctrl and Alt), and Pause with Ctrl down, which the keyboard sends as
Break (VK_CANCEL), is registered too. A combination another program or
Windows holds (Win+Pause) is left out; the key itself must register. The
helper's poll checks the same keys and accepts further modifiers.

Live, 2026-11-03 21:32 JST: during a run of `examples/aion2_main_quest`
with Aion 2 in the foreground, Pause ended the run within about a second
("stopped by the Pause hotkey"); the last input the helper took was before
the press.
