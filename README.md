![banner](.github/banner.png)

Linux has an OOM killer. When memory runs low, it picks a victim and ends it before the whole system goes down. Windows takes a different approach: it happily hands out memory it doesn't have, slows to a crawl, pages everything to disk and eventually just freezes or crashes; all while assuring every process that yes, there is plenty of memory available.

## What does goom do?

goom runs in the background and watches system commit memory. If Windows gets too close to its commit limit for 4 consecutive samples, goom picks one of your heaviest processes and kills it. A process that's rapidly eating up memory gets bumped up the list, but as long as there's plenty of headroom, goom leaves it alone.

*goom only targets processes owned by the current user in the monitored session.*

## Behavior

- Sampling interval: 200 ms
- Kill threshold: 4 consecutive samples with less than 5% of the commit limit or 2 GiB left, whichever is larger. On smaller systems, the 2 GiB part is capped at 10% of the commit limit.
- Minimum process size to be eligible: 500 MiB of private commit
- Rogue threshold: private commit above 60% of the machine's physical RAM size and sustained growth of at least 16 MiB/s. This measures how much memory the process has committed, not how much is currently in RAM.
- Logs to `goom.log` in the user's home directory
- Processes can be excluded from termination via `goom.yml` (see [Configuration](#configuration))

goom scans processes about once a second normally and every 200 ms under pressure. Invalid samples or incomplete scans reset the count. Before killing a process, goom checks memory pressure again and verifies the process's creation time, owner, session, critical status and full executable name on the same handle it uses to terminate it.

After asking Windows to kill a process, goom gives it 3 seconds to free up memory before counting fresh pressure samples. If the request fails, goom skips that process for 30 seconds. The log tells you whether Windows confirmed the process actually exited.

The last thing you want when you're running out of memory is for your OOM killer to ask for more. goom reuses a 4 MiB snapshot buffer and two sets of up to 4,096 candidates each. If a snapshot won't fit, goom skips the decision rather than allocating a bigger buffer. Configuration and logging run on separate workers. If the 64-event log queue fills up, goom drops events and reports the count on a subsequent write.

## Configuration

On first run goom creates a `goom.yml` in the user's home directory (the same directory as `goom.log`). When running as a service, this is the home directory of the active logged-in console user.

Use it to whitelist processes that goom should never kill:

```yaml
exclude:
  - "gopls.exe"
  - "dontkillme"
```

- Matching is **case-insensitive**.
- Each entry is matched as a **substring** of the process name, so `"chrome"` excludes `chrome.exe` and any process whose name contains `chrome`.
- goom checks for edits about once a second, so changes take effect without a restart. Unknown keys, invalid settings or an unreadable config pause monitoring until corrected. The file must contain one YAML document of at most 64 KiB.

See [default.yml](default.yml) for all settings. Set `dry_run: true` to see what goom would kill without actually killing anything. `--dry-run` always overrides `dry_run: false`. Set `rogue_percent: 0` to disable the extra warning and priority for rogue processes.

By default, goom keeps one previous log as `goom.log.1` once `goom.log` reaches 5 MiB. You can change that limit with `log_size_mib`. In console mode, goom also prints the log to your terminal.

## Installation

Download the AMD64 or ARM64 binary from [Releases](https://github.com/coalaura/goom/releases), rename it to `goom.exe`, and try it in PowerShell first:

```powershell
.\goom.exe --dry-run
```

Check the log and add any exclusions to `%USERPROFILE%\goom.yml` before running `goom.exe` without arguments. Killing a process can cost you unsaved work. Press Ctrl+C to stop goom. Use `--version` to print the build version.

### Running as a Windows Service

goom can run as a background Windows Service. This is the recommended approach as it starts automatically with Windows and runs in the background without keeping a terminal window open.

Only one instance of goom can run at a time, so stop the console monitor first. To manage the service, open an elevated Command Prompt or PowerShell and run the downloaded executable:

```powershell
.\goom.exe --install    # Install or upgrade and start
.\goom.exe --restart    # Stop and start
.\goom.exe --uninstall  # Stop and remove the service and installed copy
```

`--install` copies goom to a protected `GOOM` directory under Program Files and configures `GoomService` to start automatically as LocalSystem. Use it to migrate older installations that ran directly from the download location. Uninstall leaves user settings and logs in place.

The service monitors the active local console session. It pauses if it cannot verify the user and resets its history when sessions change. It accesses each user's settings and logs with that user's token. To try the service without terminating processes, set `dry_run: true` in the relevant user's configuration before installing.

## Building

On Windows with Go 1.26.3 or later:

```powershell
go test ./...
go build -o goom.exe .
```
