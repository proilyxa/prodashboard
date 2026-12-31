# Architecture

How data flows and where the module boundaries are. The reasons are in [decisions.md](decisions.md); "ADR N" refers to a section there.

One binary has two roles (`main.go`): the dashboard server (default) and the GPU agent (`gpu-agent` argument, see [gpu-agent.md](gpu-agent.md)). Builds are `CGO_ENABLED=0`; SQLite is `modernc.org/sqlite`.

## Terms

- **Detailed history**: one sample per tick, short retention (default 7 days).
- **Per-minute history**: average and peak of each metric per minute, long retention (default 183 days).
- **Power breakdown**: power per component at one moment: CPU, each GPU, disks, other. CPU means the package without integrated graphics.
- **Estimated (≈)**: disk and "other" watts are assumptions, not measurements.
- **Tariff**: price per kWh, flat or two-zone (day/night). Without a price only kWh are shown.
- **Counter**: kWh and money accumulated since the last manual reset.
- **Month journal**: fixed totals of past months; never pruned or recalculated. A month not in it is **open**.
- **Card key**: identifies a GPU, its UUID where available, otherwise its **place** (`<source>#<n>`, `host#<PCI address>`).
- **Env-only settings**: what the server needs to start (address, system paths, database path).

## Data flow

1. `Collector.tick` (`internal/collector`) gathers host, CPU, RAM, RAPL power, network, disks and GPUs. Slow sources (`smartctl`, GPU agents, `nvidia-smi`, DRM memory) have their own pollers and caches, so they never block a tick.
2. `fillPowerBreakdown` builds `Snapshot.PowerBreakdown`: CPU + GPU per card + disks + other.
3. `health.Evaluate` fills `Snapshot.Health`.
4. `energy.Meter.Add` accumulates energy; `store.Insert` writes `samples` and `gpu_samples`.
5. Subscribers get the snapshot over SSE (`/api/stream`).

`/api/stream/cpu` and `/api/stream/processes` are polled only while someone is subscribed. Process threads (`/api/process/threads`) and VMs (`/api/vms`) are measured over one second inside the request, with no background state; a cancelled request cancels the measurement. With the `vm_tab` setting off, `/api/vms` returns 404 without reading `/proc`.

Every source is optional: missing data is `nil`/`null` and the UI hides the block.

Maintenance (`runMaintenance` in `main.go`) runs `Rollup` every minute, then `Meter.CloseMonths`; `PruneTiers` runs hourly. All also run at startup. The order matters: roll up before pruning, close months before pruning `energy_hourly`. If closing fails, hourly energy is not pruned in that cycle.

## History tiers

- `samples` is rolled into `samples_1m` (`*_avg`, `*_max`, `n`); `gpu_samples` into `gpu_samples_1m`, keyed by `(ts, card_key)`. Rollup is idempotent and catches up at startup.
- `store.History` reads raw samples for short ranges. Once a chart point spans a minute or more it uses the per-minute rows, keeping partial edge minutes and the last rolled minute raw. `GPUHistory` does the same per card.
- `weights` in the minute tables stores the count of non-empty values per metric and the mean sample offset, so averages stay correct when a sensor drops out. Old rows without it keep the old semantics.
- A zero prune cutoff keeps that tier. `energy_monthly` is never pruned.
- `GET /api/metrics/days` (at most 92 days per request) lists local dates that have data, for the calendar.
- The schema only grows: `CREATE TABLE IF NOT EXISTS` in `schema`, `ADD COLUMN` in `migrations` (`internal/store/store.go`). One-off data fixes go into `repairs` (`repair.go`); each runs once per database, so never edit old ones.

## Energy accounting

- `Meter.Add` integrates W × dt per component into `energy_hourly(hour, component, currency, wh, cost)`. An interval crossing an hour is split proportionally; a gap longer than three sample intervals is not counted.
- Price and currency are fixed when energy is recorded (ADR 4). Hours without a price have currency `""`.
- The counter (`energy_counter`) accumulates in parallel; reset with `POST /api/energy/counter/reset`.
- `CloseMonths` moves past months into `energy_monthly` in one transaction, not before 00:05 on the 1st. A month whose data starts more than a day late is marked partial.
- `Backfill` builds hours from `samples.cpu_watts` once, when `energy_hourly` is empty. `SeedTariff` then creates the first tariff history entry.
- Tariff history is the `tariffs` table. The current tariff also lives in `Settings.Energy`; both are written in one transaction.
- `DeleteTariff` removes an entry and reprices the hours of open months (ADR 7-9). `Meter.writeMu` serializes `Add`, `CloseMonths` and deletion.
- Component keys are `cpu`, `gpu:<key>`, `disks`, `other`. Tariff logic lives only in `internal/energy`.

## Settings

- `settings.Manager` holds the current `Settings` under an RWMutex; they are stored as one JSON row through `Persister` (implemented by `*store.Store`).
- On first start the defaults come from env; after that the database wins (ADR 2). `ADDR`, `SYS_PATH`, `HOST_PROC`, `HOST_SYS`, `HOST_ROOT` and `DB_PATH` stay env-only.
- `Update` validates, saves, then swaps; `Get` returns a copy. Read settings with `Get` on every cycle, never cache them.
- Inside `Manager.ApplyTariff` do not call `Get` or `Update`: the mutex is already held.

## GPUs

- An agent serves `GET /gpu` with a JSON array of cards. Fields are only ever added, so old agents and old dashboards keep working. Bump `gpu.AgentVersion` when an agent change is worth an update.
- The dashboard polls agents in parallel and assigns the place key; `identifyCards` swaps it for the card UUID and migrates the old records (ADR 15).
- Host cards are found in `/sys/class/drm` and on the PCI bus, and go before agent cards. `status` (`no_driver`, `limited`, `no_tool`) says why metrics are missing (ADR 12). The `host_gpu` setting turns this off.
- Intel integrated graphics watts come from RAPL uncore and are subtracted from CPU (ADR 10).
- The `gpu_cards` table remembers every card seen; only the user removes one. Aliases and hiding are in `Settings.GPUCards`; a hidden card still counts in power and energy.

- An agent also answers `POST /update`: `internal/gpuagent` finds the latest release itself and installs it with `internal/update`. The state goes to the dashboard in the `X-GPU-Agent-Update` header of `/gpu` (ADR 18).

## Access

- `auth.Guard` wraps the whole mux. Without a password it passes everything. With one, only the login page, `/static/`, `/healthz` and the login endpoint are open; `/` answers with the login page, the API with 401.
- The session cookie holds a random token; the database keeps its hash and creation time. The lifetime is the `session_days` setting, applied at check time, so shortening it ends older sessions too, and extending it does not revive ended ones. 0 means forever (ADR 16).
- Setting, changing or removing the password ends all other sessions. Open streams are closed within seconds after their session ends; when the password is removed, they simply go on.

## Installing and updating

- `internal/installer` copies the binary to `/opt/prodashboard`, writes `.env` and a systemd unit. A second run replaces the binary and keeps `.env` and the database.
- `internal/update` finds the latest GitHub release, downloads the file for this platform, checks it against `checksums.txt`, runs its `version` command, swaps the files by rename and restarts in place with the same PID (ADR 17).
- `prodashboard.update.json` next to the binary records an unconfirmed update. `update.Recover` runs first in `main`: a version that started once and was not confirmed (10 seconds of work or a clean stop) is replaced by `prodashboard.old`. A busy port does not count as a failed start.
- A lock on the folder keeps the page, the command line and the installer from replacing files at the same time. An update is refused while the previous one is unconfirmed, so `.old` is always a version that worked.
- A reinstall that does not come up puts the previous program, `.env` and unit back.
- The Windows tray agent cannot use `exec`, and nobody restarts it after a crash. `update.RelaunchUpdated` starts the new version and stays until it is confirmed; otherwise it puts the previous file back and starts it.
- In Docker the page only reports a new version and shows the command.

## Disks

- Physical disks come from `/sys/block`; md members are resolved to their disk through sysfs, not by name. Virtual devices and system-only arrays are skipped.
- SMART is cached about 30 s; a disk in standby is asked not to wake, which some disks ignore. Each physical disk is counted once in the power estimate (ADR 6).
- ZFS pools and LVM thin pools are read with the host's `zpool`, `lvs` and `pvs`.

## Module boundaries

- `settings` does not know the store (narrow `Persister`, `TariffPersister`; `store` imports `settings` only for types). `energy` knows nothing about HTTP. `metrics` does not import `energy`: snapshot types such as `CounterView` live in `metrics`.
- `webhandlers` depends on narrow interfaces only, wired by `Set…` methods in `main.go`. Add new dependencies that way so `NewAPI` and test fakes keep working.
- `collector.New` accepts a `nil` meter (tests).
- `agentsvc` installs the agent as a systemd service; `traywin` is the Windows tray app.

## Conventions

- Binary units (÷1024) labelled KB/MB/GB; power in W; energy stored in Wh, shown in kWh.
- Mutating endpoints for the counter, tariffs and GPU cards require the `X-Requested-With` header (cross-site form protection).
- `main.go` imports `time/tzdata` because alpine has no zoneinfo.
- Frontend: no bundler, no `alert/confirm/prompt`; data put into `innerHTML` goes through `escapeHTML`; `localStorage` only via `prefGet`/`prefSet`.
- A new page tab goes in three places: the inline script in `<head>`, `TABS` in `app.js`, the `html[data-tab]` rules in `app.css`. New charts go in `CHART_IDS`.
- The server embeds initial data in `index.html` (`webhandlers.Boot`); anything new above the fold should be included, or the layout jumps on load.
- All times in the UI use the configured time zone, through the helpers in `app.js`.
- Tests use `testify/require` next to the code; frontend tests are `tests/*.cjs` (`node --test`).
