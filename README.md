![goom](.github/banner.png)

Linux has an OOM killer. When memory runs low, it picks a victim and ends it before the whole system goes down. Windows takes a different approach: it happily hands out memory it doesn't have, slows to a crawl, pages everything to disk and eventually just freezes or crashes; all while assuring every process that yes, there is plenty of memory available.

## What does goom do?

goom runs in the background and watches system commit memory. If Windows gets too close to its commit limit for 4 consecutive samples, goom picks one of your heaviest processes and kills it. A process that's rapidly eating up memory gets bumped up the list, but as long as there's plenty of headroom, goom leaves it alone.

*goom only targets processes owned by the current user in the monitored session.*

## Quick start

Download the self-contained binary for your system from [Releases](https://github.com/coalaura/goom/releases):

| Windows | Architecture | Download |
| --- | --- | --- |
| 10 (including the first release), 11 | Intel or AMD 64-bit | `goom-amd64.exe` |
| 10, 11 on Arm | ARM64 | `goom-arm64.exe` |
| 7 SP1, 8, 8.1 | Intel or AMD 64-bit | `goom-legacy-amd64.exe` |

Use the legacy build only on fully updated systems. It uses [XTLS/go-win7](https://github.com/XTLS/go-win7) (see its required updates); Windows 8 is best effort. Older systems may use system DPI and mouse input instead of per-monitor scaling and touch. On Windows 7, a parent job can prevent the tray from starting. The monitor skips any process it cannot verify.

Rename the download to `goom.exe` and try it in PowerShell:

```powershell
.\goom.exe --dry-run
```

**Start with a dry run.** Terminating an application can cost you unsaved work. Check `%USERPROFILE%\goom.log` and [exclude important processes](#configuration) before enabling termination.

Press Ctrl+C to stop. Use `.\goom.exe --console` to monitor from the console, or install the service to start automatically with Windows. Only one monitor can run at a time.

Double-click `goom.exe` to open the dashboard. It shows the service status, system commit usage and the latest 200 log entries as they arrive. You can install, start, pause, resume or uninstall the service, open the log and mute notifications. Closing the dashboard leaves the service running.

| Light mode | Dark mode |
| --- | --- |
| ![goom dashboard in light mode showing 54% commit usage and recent activity](.github/dashboard-light.png) | ![The same dashboard in dark mode](.github/dashboard-dark.png) |

## Windows service

Stop the console monitor, then select **Install** in the dashboard or run the downloaded executable in PowerShell **as administrator**:

```powershell
.\goom.exe --install    # Install or upgrade and start
.\goom.exe --restart    # Stop and start
.\goom.exe --uninstall  # Stop and remove the service and installed copy
```

`--install` copies goom to a protected `GOOM` directory under Program Files and registers `GoomService` as LocalSystem. It also migrates older installations that ran from the download location. To upgrade, close the dashboard and run `--install` from the new download. To test the service in dry-run mode, set `dry_run: true` in `goom.yml` before installing.

The service monitors the active local console session and uses that user's account to access settings and logs. It resets its history when sessions change and suspends monitoring if it cannot verify the user.

## System tray

Hover over the icon for the current status. A green **G** means monitoring, gray bars mean paused or waiting, and an amber **!** means low commit headroom or an incomplete sample.

Click the icon to open the dashboard. Right-click for these shortcuts:

| Action | What it does |
| --- | --- |
| Open Logs | Opens `goom.log` in your default app for `.log` files. |
| Mute / Enable Notifications | Toggles Windows popups for rapid memory growth, dry-run decisions and termination attempts. This setting is saved per user. Logging continues. |
| Pause / Resume Service | Suspends monitoring while keeping the tray available, or resumes with fresh samples. |
| Uninstall & Quit | Asks for confirmation, then stops and removes the service. Your settings and logs are kept. |

Service controls appear in the tray only in service mode. You can pause and resume from the tray or dashboard without administrator approval. Installing, starting and uninstalling require it.

The tray runs as the signed-in user. The service starts it automatically, restarts it if it exits unexpectedly and closes it on sign-out or service stop. In console mode, the tray closes with the monitor.

## Configuration

On first run, goom creates `%USERPROFILE%\goom.yml`. For example, to protect your editor and language server:

```yaml
exclude:
  - "code.exe"
  - "gopls.exe"
```

Exclusions match **case-insensitive substrings** of the executable name. For example, `chrome` matches `chrome.exe` and any other name containing `chrome`.

goom checks for edits about once a second. Unknown keys, invalid settings or an unreadable file pause monitoring until corrected. The file must contain one YAML document of at most 64 KiB.

See [default.yml](default.yml) for all settings. A few useful options:

- `dry_run: true` logs what goom would terminate. The `--dry-run` flag always takes precedence.
- `rogue_percent: 0` disables rapid-growth warnings and the extra priority for growing processes.
- `log_size_mib: 5` rotates `goom.log` at 5 MiB, keeping one previous log as `goom.log.1`. Console mode also prints to the terminal.

## How goom decides

By default, goom samples memory every 200 ms. It acts only after **four consecutive low-headroom samples**. An invalid sample or incomplete scan resets the count.

| Default | Rule |
| --- | --- |
| Low headroom | Less than 5% of the commit limit or 2 GiB remaining, whichever is larger. The 2 GiB threshold is capped at 10% of the limit. |
| Eligible process | At least 500 MiB of private commit. |
| Higher priority | Private commit above 60% of physical RAM and sustained growth of at least 16 MiB/s. Growth alone never triggers termination. |

Private commit measures memory committed to a process, including memory outside physical RAM. goom scans processes about once a second normally and every 200 ms under pressure. Before acting, it rechecks pressure and verifies the process's creation time, owner, session, critical status and full executable name on the same handle used for termination.

Processes terminated by goom exit with code `0x474F4F4D` (`GOOM` in ASCII, `1196379981` in decimal). The log records whether Windows confirmed the exit.

After a termination request, goom waits 3 seconds before counting fresh samples. If the request fails, it skips that process for 30 seconds.

The last thing you want when you're running out of memory is for your OOM killer to ask for more. goom reuses a 4 MiB snapshot buffer and two sets of up to 4,096 candidates each. If a snapshot won't fit, goom skips the decision rather than allocating a bigger buffer.

Configuration, logging and the tray run separately from sampling. If the 64-event log queue fills, goom reports dropped events on a subsequent write.

## Building

On Windows with Go 1.26.3 or later and Git, prepare Gio's Windows DPI and input fallbacks before testing or building:

```powershell
$env:CGO_ENABLED = '0'
go mod vendor
git apply assets/gio-windows.patch
go test ./...
go build -ldflags="-H=windowsgui -X gioui.org/app.ID=GoomDashboard" -o goom.exe .
.\goom.exe --version
```

For the legacy binary, use the [pinned and checksum-verified XTLS toolchain](.github/workflows/release.yml) with `GOTOOLCHAIN=local`, `GOARCH=amd64` and `-tags=legacy` after the same Gio preparation. The build tag alone cannot make the official Go runtime run on older Windows.
