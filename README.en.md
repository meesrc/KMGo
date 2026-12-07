# KMGo

[中文](README.md) | English

Control several computers on a local network with one keyboard and mouse: move the pointer to a screen edge and it jumps to the neighboring computer, with keyboard input, copied text and copied files following along.

Written in Go with [Wails v3](https://v3.wails.io). Supports Windows, Linux (X11 and Wayland) and macOS. Current version: 1.0.1.

![KMGo main window](docs/screenshot-en.png)

## Platform support

| Platform | Implementation |
| --- | --- |
| Windows | Low-level hooks + `SendInput` |
| Linux X11 | Pure-Go X11 protocol (grab + XTEST) |
| Linux Wayland | InputCapture / RemoteDesktop portal + libei |
| macOS | CGEventTap + CGEventPost (cgo) |

## Download

Get the file for your platform from the [Releases](https://github.com/meesrc/KMGo/releases) page:

| Platform | Architecture | File |
| --- | --- | --- |
| Windows | x64, ARM64 | installer such as `KMGo-<version>-windows-x64-setup.exe`, or a portable `.zip` |
| Windows | x86 (32-bit) | `KMGo-<version>-windows-x86.zip` (portable) |
| Linux | x64, ARM64 | `KMGo-<version>-linux-x64.tar.gz` etc. |
| macOS | Intel (x64), Apple silicon (ARM64) | `KMGo-<version>-macos-x64.dmg`, `KMGo-<version>-macos-arm64.dmg` |

The macOS builds are not signed with a developer certificate. On first launch, right-click KMGo in Finder and choose "Open", or run `xattr -cr /Applications/KMGo.app`.

## Features

- Touch a screen edge to switch to the neighboring computer; move back across the edge to return
- Forwards keyboard, mouse buttons and the scroll wheel
- Text copy & paste: copied text travels both ways when switching screens
- File copy & paste: copy files or folders on one computer, switch to the other and paste
- Hotkeys (customizable): lock to the current device, back to this PC
- Start at boot: already running at the login screen before anyone logs in (so you can type the login password from another computer), then starts automatically after login
- Tray icon; closing the window can leave it running in the tray
- TLS 1.3 encryption, pairing password verified in both directions
- No switching while dragging; held keys are released automatically on switch or disconnect
- When a client disconnects, the server takes control back within about 6 seconds
- UI follows the system light / dark theme
- Languages: Chinese, Japanese, Korean, English, French, German, Russian for the window, the tray menu and the log (selector in the top-right corner; follows the system language until you pick one, and the choice is saved in the settings)
- All data is kept in the `data` folder next to the program

## Building

Wails does not support cross-compiling desktop apps, so **each platform must be built on a machine running that platform**.

### Common requirements

- Go 1.26 or later
- Node.js and npm
- Wails v3 CLI (keep the version in step with `wails/v3` in `go.mod`):

  ```sh
  go install github.com/wailsapp/wails/v3/cmd/wails3@v3.1.0
  ```

After installing, run `wails3 doctor` to see what is missing. The project uses the standard Wails v3 layout: `Taskfile.yml`, `build/config.yml` and the per-platform task files under `build/`. `wails3 build` generates the frontend bindings (`frontend/bindings`), builds the frontend and compiles the program; `wails3 package` additionally produces an installer / package.

### Windows

Requires the WebView2 runtime (bundled with Windows 11, and normally already installed on Windows 10).

```sh
wails3 build      # output: bin\KMGo.exe
wails3 package    # also builds the installer: bin\KMGo-amd64-installer.exe
```

Building the installer requires [NSIS](https://nsis.sourceforge.io) (`makensis` must be on PATH). The installer puts the program in `Program Files\KMGo`; the `data` folder holding the settings is there too, so only administrators can change it. Installing over an existing copy first stops the running KMGo and its system service, then points the service at the new location and restarts it. Uninstalling removes the service, the program and the settings. The installer script is `build/windows/nsis/project.nsi`.

The program manifest (`build/windows/wails.exe.manifest`) requires administrator rights, so a UAC prompt appears at launch; see [Windows notes](#windows-1) for why. For the same reason `wails3 dev` must be run in a terminal started with "Run as administrator". The manifest and icon are turned into a `.syso` resource file only for the duration of the build and deleted afterwards: if it stayed in the directory, programs built by `go test` and `go run` would also ask for elevation. Regenerating the build assets with `wails3 task common:update:build-assets` resets the manifest's privilege level to the default; change it back to `requireAdministrator` by hand (a test in `go test .` checks exactly this).

### Linux

Requires a C compiler plus the GTK4 and WebKitGTK 6.0 development packages (the default for Wails v3 windows).

Debian / Ubuntu:

```sh
sudo apt install build-essential pkg-config libgtk-4-dev libwebkitgtk-6.0-dev
wails3 build
```

Fedora:

```sh
sudo dnf install gcc pkgconf-pkg-config gtk4-devel webkitgtk6.0-devel
wails3 build
```

On older distributions that only have GTK3 / WebKit2GTK 4.1, install `libgtk-3-dev libwebkit2gtk-4.1-dev` and build with `wails3 build EXTRA_TAGS=gtk3`.

Output: `bin/KMGo`. The program keeps its data in a `data` folder next to itself, so there are no deb / rpm / AppImage packages (which install into system directories or read-only images); distribute the executable directly.

The X11 and Wayland backends are both compiled into the same program and chosen at run time. Since the move to Wails v3 it has not been built or run on Linux, and the package names above have not been verified on those distributions; if they don't install, go by what `wails3 doctor` says.

### macOS

Requires the Xcode command line tools:

```sh
xcode-select --install
wails3 package
```

Output: `bin/KMGo.app` (`wails3 build` only produces the executable inside it, `bin/KMGo`). Not yet verified on a Mac since the move to Wails v3.

## Usage

1. Run KMGo on every computer, all on the same local network. Server and clients must run the same version.
2. On the computer that has the keyboard and mouse, choose **Server** and click **Start**. The window shows this computer's addresses and the pairing password (generated on first run); click an address or the **Copy** button to copy it.
3. On each other computer choose **Client**, enter the server address and the same pairing password, and click **Start**.
4. Once a client is connected, place it on the left, right, top or bottom of this computer in the server's **Screen layout**.
5. Move the pointer to that edge of the screen to switch to the client; move it back to return.

The default port is TCP `24801`; allow it through the server's firewall. On the client, enter the same port under **Server port**; if the address is written as `IP:port`, the port in the address wins.

The status pill in the top-right corner shows what is going on: stopped, waiting for clients, controlling a device, locked, and so on. The language selector sits just to its left.

### Copy & paste

The server window has two switches. Changes take effect immediately and apply to all clients in both directions:

- **Copy & paste text**: carries copied text to the other computer when switching screens.
- **Copy & paste files**: copy files or folders on one computer; the transfer starts when the pointer moves to the other one, and once the log says the files have been received you can paste.

File transfer limits:

- At most 1 GB and 20,000 files per copy; anything larger is not sent and a note appears in the log.
- Files are sent in full at the moment of switching, not fetched on paste; wait for the log to report completion for large files.
- Files are first received into the system temp directory (`%TEMP%\KMGo\file` on Windows), and pasting copies them from there. The previous batch is deleted the next time files arrive or when the program exits: paste anything you want to keep somewhere else, and anything not pasted before exit is gone.
- Symbolic links and special files are skipped, as are files whose path is deeper than 32 levels or longer than 1024 bytes.
- If a transfer fails halfway (e.g. the connection drops), it is resent on the next switch.
- If a file inside a folder changes but the folder itself does not, switching again does not resend it; copy it again.
- Large transfers share one connection with keyboard and mouse, so if the receiver's disk stalls, input forwarding stalls with it.

### Hotkeys

Set in the hotkey section of the server window; changes take effect immediately. Click the key combination on the right and press the new shortcut; `Esc` cancels, × disables it.

| Action | Default | Description |
| --- | --- | --- |
| Lock to current device | `Ctrl+Alt+L` | While locked, screen edges no longer switch and input stays on the current device; press again to unlock |
| Back to this PC | `Ctrl+Alt+Shift+Backspace` | Bring the keyboard and mouse back to the server at any time |

Rules:

- Keys that type characters (letters, digits, symbols) must be combined with Ctrl, Alt or Win; F1–F12, ScrollLock, Pause and PrintScreen can be used alone. The two actions cannot share a combination.
- A pressed hotkey is not passed on to programs on this computer or to clients.
- "Back to this PC" still works while locked, and **the lock stays on** after returning; press the lock hotkey again to re-enable switching.
- If the client you are locked to disconnects, the lock is released. The lock is not saved; after a restart it is off.
- On a Windows server hotkeys work at all times. On Linux and macOS servers they only work while controlling a client (key presses aren't seen while on the local machine).

### Start at boot and tray

The window has two switches:

- **Start at boot**: KMGo runs as soon as the machine reaches the login screen, so the login password can be typed from another computer; after login KMGo starts automatically and resumes in the last mode with the last settings, no need to click **Start**. The window does not pop up on auto-start: it stays in the tray if the tray option is on, otherwise it is minimized to the taskbar. See [Running at the login screen](#running-at-the-login-screen).
- **Close to tray** (on by default): clicking close closes the window and the program keeps running in the tray; minimizing behaves like any other program and stays on the taskbar. Click the tray icon or choose "Show main window" in its right-click menu to reopen the window (takes about a second); "Quit" actually ends the program. With this option off, closing the window quits. Windows puts new tray icons in the overflow area (the `^` arrow) by default; drag it out to keep it visible. If you can't find the icon, launching KMGo again also brings up the window. The icon reappears automatically after Explorer restarts.

Only one instance can run; launching it again brings up the window of the one already running.

### Processes and memory

KMGo runs as two parts:

- **Background process** (`KMGo.exe`): input forwarding, settings and the tray icon, about 20 MB.
- **Window process** (`KMGo.exe --ui`, plus the few `msedgewebview2.exe` it starts): exists only while the window is open, about 340 MB, nearly all of it the WebView2 UI engine. Closing the window ends all of these.

So with "Close to tray" on and the window closed, the whole program uses about 20 MB; when started at boot with this option on, the window process is never started. These numbers were measured on Windows 10. macOS has no tray, so the window always exists and both parts live in one process.

| Platform | Start after login | Tray |
| --- | --- | --- |
| Windows | System service `KMGoPreLogin`, which starts KMGo with administrator rights at login without a UAC prompt. Scheduled tasks and registry Run entries from older versions are replaced by the service automatically at startup | Supported |
| Linux | `~/.config/autostart/kmgo.desktop` | Supported; needs a StatusNotifier tray on the desktop (GNOME needs the AppIndicator extension). Without a tray, turn off "Close to tray" |
| macOS | `~/Library/LaunchAgents/com.kmgo.app.plist` | Not supported, no tray option |

- Turning the switch on or off requires administrator rights: on Windows KMGo already runs as administrator; Linux / macOS show the system password prompt. If you cancel that prompt, start-after-login still works but running at the login screen is not installed, and the window says so.
- The program's current path is what gets registered; after moving the program, turn the switch off and on again. Turn it off before deleting the program, or the registration stays behind in the system.
- On Windows the service only starts KMGo when a user logs on at the console session (the local screen); Remote Desktop logins don't trigger it. The user must be an administrator, otherwise it cannot be started without a prompt, and the service log records this. The switch applies to every administrator who logs on to this computer.

### Running at the login screen

This is part of "Start at boot" and has no separate switch. **On all three platforms this code has only been compiled (on macOS not even that); it has never actually run at a login screen.**

- The system starts a windowless KMGo with the highest privileges (SYSTEM on Windows, root on Linux / macOS), running with the mode and settings in `data/config.json`.
- It stops as soon as a user logs in, and the after-login auto-start takes over; the connection drops and reconnects once during the handover. It runs again after logging out back to the login screen.
- At the login screen only keyboard and mouse are forwarded; clipboard and files are not synced.
- There is no window; the log is written to `data/prelogin.log`, cleared on every start, at most 2000 lines.
- Security: this process runs with the highest privileges and accepts network connections, protected only by TLS and the pairing password. If ordinary users can write to the folder the program is in, anyone who can overwrite the program file can gain the highest system privileges. Keep the program in a directory only administrators can write to.

| Platform | Implementation | Limitations |
| --- | --- | --- |
| Windows | The system service above starts the worker process on the login screen's desktop. After a user logs in, the service also starts an injection helper (`--inject`) as SYSTEM in that session; it follows the "input desktop" live, so **UAC prompts and the lock screen** (both on the secure desktop) can be controlled too, see below. The service's own log is `data/prelogin-service.log` | Controlling the secure desktop requires "Start at boot" to be on (i.e. the service installed); when run manually as administrator without the service, injection falls back to local and only the normal desktop can be controlled. KMGo must already have been allowed through the firewall; no prompt appears at the login screen |
| Linux | systemd service `/etc/systemd/system/kmgo-prelogin.service`, injecting through the kernel's `/dev/uinput`, independent of the display manager (GDM, SDDM, LightDM) | **Client mode only** (being controlled). Screen size is taken from the resolution of the first connected display; if wrong, set `KMGO_SCREEN=WIDTHxHEIGHT` in the service. With multiple monitors the cursor position may be off. Requires `pkexec`. Distributions with SELinux enabled (Fedora) don't let systemd run programs in home directories; put KMGo somewhere like `/opt` |
| macOS | LaunchAgent limited to the login-window session, `/Library/LaunchAgents/com.kmgo.prelogin.plist`; takes effect the next time the login window appears | Not verified whether sending and capturing events as root at the login window needs extra authorization. With FileVault on, the first password screen after boot comes before the OS starts and cannot be controlled by any software |

### Log

The log in the main window records connections, screen switches, file transfers and various notices. It is kept only in memory (the last 300 lines), never written to a file, and cleared when the program exits. When the window is brought back from the tray, earlier entries are still there. The only log written to a file is the one from running at the login screen, see the previous section.

Log lines follow the selected language; switching languages also translates the lines already shown. The log files of the login screen and the injection helper are written in the language that was selected when they started.

## Where data is stored

Data worth keeping lives in **the `data` directory inside the program's folder**; throwaway data (received files, the UI engine's working directory) goes in the system temp directory:

| Content | Location | Notes |
| --- | --- | --- |
| Settings | `data/config.json` | Contains the pairing password in plain text; created only after a setting is changed |
| Received files | `%TEMP%\KMGo\file` (on Linux/macOS, `KMGo-<uid>/file` in the system temp directory) | Only the latest batch is kept; deleted on the next receive, on exit, or on the next start |
| UI engine working directory (Windows) | `%TEMP%\KMGo\webview` | Required by the WebView2 runtime, about 5 MB; deleted on normal exit |
| Single-instance local socket | `%TEMP%\KMGo\kmgo.sock` (on Linux/macOS, inside `KMGo-<uid>` in the system temp directory) | Only used by a second launch to tell the running instance to show its window; deleted on exit |
| Wayland authorization token (Linux) | in `data/` | Avoids the authorization dialog on every start |
| Login-screen logs | `data/prelogin.log`, `data/prelogin-service.log` | Cleared on every start |
| Injection helper log (Windows) | `data/inject.log` | Cleared on every start; records whether the helper reached the client and which desktop it switched to (`Default` is the normal desktop, `Winlogon` is the lock screen and UAC). Check it first when the lock screen or UAC can't be controlled |

- Copying the program together with `data` takes all settings with it; deleting `data` restores the initial state.
- The program's folder must be writable.
- On macOS, `data` sits next to `KMGo.app`, not inside the app bundle.
- Settings stored in the user directory by older versions (`%AppData%\KMGo\config.json` on Windows) are moved into `data` automatically on first launch.
- If the program is killed or the machine is powered off, `%TEMP%\KMGo` isn't cleaned up: received files stay until the next start, and `webview` until the next normal exit.
- The "Start at boot" registration isn't in `data` either; it has to be stored by the system (locations in the two tables above) and is removed when the switch is turned off.

## Platform notes

### Windows

- KMGo always runs as administrator (UAC prompt at launch). Reason: a program without elevation cannot receive input over administrator windows or inject input into them; the symptom is that you can't switch to a client while the server's foreground window belongs to an elevated program (or becomes one after KMGo is minimized).
- A firewall prompt appears the first time the server starts; allow it.
- By default, UAC prompts and the lock screen on the controlled computer can't be operated with the mouse: they live on a separate "secure desktop" that programs in the normal user session (even elevated ones) cannot inject into. With "Start at boot" on, this limit goes away: the system service runs an injection helper as SYSTEM in the logged-in session, which follows the current "input desktop", switches over when the secure desktop appears and injects there, so mouse and keyboard work as usual. The login screen before anyone logs in can be controlled too, see [Running at the login screen](#running-at-the-login-screen).
- Note: the above concerns UAC/lock screens on the **controlled** computer (the client). If the **server** (the computer doing the controlling) itself brings up an administrator window or UAC prompt in the foreground, capture without elevation cannot see input over it and switching still fails. That is a separate issue.
- Minimizing the window, closing to tray or running in the background does not affect operation. If the input hooks stop working they are reinstalled automatically and the log says so.
- While a client is being controlled, the server's cursor stays in the center of the primary screen; it is not hidden.
- Input generated by mouse-driver utilities, key remappers and remote-control software is forwarded to clients as well.
- If you hold a key (e.g. Shift) while switching to a client, the client only sees it as pressed once the key starts auto-repeating (about half a second).

### Linux (X11)

- Text clipboard requires `xclip` or `xsel`; file copy & paste only supports `xclip`.
- Files are put on the clipboard as `text/uri-list`; some file managers may not accept it. **Not tested.**
- The X server must support the XTEST extension (used for injection on clients; normally on by default).
- If another program is holding the mouse or keyboard (e.g. an open menu), switching fails with a note in the log; just try again.

### Linux (Wayland)

- Requires GNOME 45+ or KDE Plasma 6.1+. wlroots-based compositors such as Sway and Hyprland generally don't provide the required portals and are reported as unsupported at startup.
- A system authorization dialog appears on first start and must be confirmed; startup waits for it, up to 3 minutes.
- Clipboard sync requires `wl-clipboard`.
- As a **client**, the screen size is read from XWayland. If it can't be read, or fractional scaling makes the cursor position wrong, set it manually:

  ```sh
  KMGO_SCREEN=1920x1080 ./KMGo
  ```

- As a client, the cursor briefly flashes at the top-left corner each time it enters the screen before reaching its target (the portal only offers relative motion).
- The no-switch-while-dragging protection does not work on a Wayland server.

### macOS

- On first launch, allow KMGo under System Settings > Privacy & Security > Accessibility, then restart the program.
- While a client is being controlled, the server's cursor stays in the center of the primary screen; it is not hidden.
- Closing the window quits the program (there is no tray).
- Horizontal scroll direction and Caps Lock sync have not been confirmed on real hardware.
- File copy & paste accesses the clipboard through `osascript`. **Not tested.**

## Environment variables (Linux only)

| Variable | Effect |
| --- | --- |
| `KMGO_SCREEN=WIDTHxHEIGHT` | Screen size (logical pixels) for a Wayland client |
| `KMGO_FORCE_X11=1` | Force the X11 backend in a Wayland session (only works for XWayland programs; for debugging) |

## Troubleshooting

Check the server's log first. Common entries:

| Log message | Meaning |
| --- | --- |
| `Switched to xxx` / `Switched back to this PC` | Normal switching |
| `Cannot take over keyboard and mouse, not switching: …` | Switch refused; the reason follows the colon |
| `Locked to xxx, screen edges no longer switch` | The lock hotkey was pressed; press it again to unlock |
| `Input hooks stopped receiving system input and were reinstalled` | Windows removed the hooks and they were restored; if a client was being controlled, control returns to this PC first |
| `Entered xxx and bounced back to this PC after N ms (…)` | Not normal; please report it along with the values in parentheses |
| `Rejected connection from x.x.x.x: password mismatch` | The client's pairing password is wrong |
| `Rejected x.x.x.x: protocol version mismatch` | Run the same version on both ends |
| `Copied files not sent: …` | The size or count limit was exceeded |

Other situations:

- **Nothing happens at the edge and nothing appears in the log**: make sure the client is connected and placed in the screen layout; check whether the top-right corner says "Locked"; make sure no mouse button is held.
- **Client stuck on "Connecting…"**: check the address, the port, the server's firewall, and that both computers are on the same subnet.
- **Stuck on the client and can't get back**: press the "Back to this PC" hotkey (default `Ctrl+Alt+Shift+Backspace`).

## Known limitations

- The clipboard only supports text and files, not images.
- Server and client must run the same version (connections with a different protocol version are rejected).
- Edges are computed from the bounding rectangle of all monitors; with monitors of different sizes, some edges don't trigger.
- Media keys are not forwarded.
- After a client changes resolution it must reconnect.
- There is no auto-discovery; the server address has to be entered by hand.
- If files sent from Linux or macOS have names containing characters Windows doesn't allow, the whole transfer fails with a note in the log.
- On keyboard layouts where AltGr types characters (e.g. Polish), AltGr equals Ctrl+Alt and may trigger the default lock hotkey; choose a different combination.

## Development

```sh
wails3 dev                   # dev mode: frontend changes apply instantly, Go changes rebuild and restart automatically (needs an administrator terminal on Windows)
wails3 build DEV=true        # debug build: developer tools can be opened in the window
wails3 task bindings         # after changing App methods in ui.go, regenerate frontend/bindings
go test . ./internal/...     # run the tests
```

The following tests touch the real system and are skipped by default; set the matching environment variable to run them (Windows only):

| Environment variable | Test | Effect |
| --- | --- | --- |
| `KMGO_HOOK_TEST=1` | `./internal/input/ -run GrabManual` | Drives the real hooks with synthetic input; moves the mouse |
| `KMGO_CLIP_TEST=1` | `./internal/clip/` | Reads and writes the real clipboard, restoring the original text or files afterwards |
| `KMGO_AUTOSTART_TEST=1` | `./internal/autostart/` | Installs and then removes the system service; needs an administrator terminal |
| `KMGO_PROBE=<window handle>` | `./internal/core/ -run TestProbe` | Runs the full switch, minimize and hotkey flow against a running server (port 24877, password `probe123`, left-side client named `probe`) |

Code layout:

| Path | Contents |
| --- | --- |
| `internal/proto` | Network protocol (platform-independent; keys use USB HID codes) |
| `internal/core` | Server and client logic, TLS and pairing, file transfer, hotkey actions |
| `internal/input` | Per-platform input capture and injection, hotkey parsing |
| `internal/clip` | Clipboard (text and files) |
| `internal/config` | Reading and writing settings |
| `internal/datadir` | Locating the `data` directory |
| `internal/autostart` | The start-at-boot switch: registers the after-login start and installs `internal/prelogin` |
| `internal/prelogin` | Per-platform implementation of running at the login screen; on Windows the system service also handles the after-login start |
| `main.go` | Dispatches on command-line arguments: background process, window process, system service, login-screen worker |
| `core.go`, `tray_*.go`, `instance.go` | Background process: engine start/stop, settings, tray (Wails native tray; the background process is a windowless Wails app), single instance |
| `ui.go`, `frontend/` | Window process: Wails bindings and the UI; every call is forwarded to the background process |
| `frontend/src/i18n.js` | Window text translations and language switching |
| `internal/i18n` | Translations of the log, error messages and tray menu: messages are written in Chinese in the code and translated by pattern where they are shown; `go test ./internal/i18n` fails when a Chinese message has no translation |
| `ipc.go` | Communication between the two (JSON lines over the window process's stdin/stdout) |
| `Taskfile.yml`, `build/config.yml`, `build/*/Taskfile.yml` | Wails v3 build configuration and per-platform build and packaging steps |
| `build/windows/nsis/` | Windows installer script |
| `headless.go` | Windowless worker process for the login screen |
| `build/appicon.png`, `build/windows/icon.ico` | Program icons |

Per-platform files in `internal/input`:

- Windows: `input_windows.go`
- Linux X11: `input_linux.go`
- Linux Wayland: `wayland_linux.go`, `wayland_portal_linux.go`, `ei_proto.go`
- Linux login screen: `uinput_linux.go`
- macOS: `input_darwin.go`, `input_darwin.c`, `input_darwin.h`
- Shared: `keys.go` (key mapping table), `hotkey.go` (hotkeys)
