# Design decisions

Why things are the way they are. Data flow and boundaries are in [architecture.md](architecture.md).

## ADR 1. Two history tiers

**Decided:** every tick is kept for 7 days (detailed), and one row per minute with average and peak for 183 days; both periods are configurable. Rollup runs every minute, is idempotent and catches up at startup. The data source is chosen by what the tables actually hold, not by the configured retention.
**Why:** six months of raw samples would be about 1 GB (estimate) with slow queries, while a chart shows at most 600 points.
**Rejected:** keeping all samples; storing averages only (Peak mode needs peaks); choosing the tier from the retention setting.
**Consequences:** detail older than the detailed retention cannot be recovered. A group of minutes has the max of maxima as its peak and an average of averages.

## ADR 2. Settings live in the database

**Decided:** settings are one record, validated as a whole and applied atomically. Env provides initial values only; address, system paths and database path stay in env.
**Why:** changing env means editing compose and recreating the container.
**Rejected:** env as the only source; env overriding the database (two sources of truth); one column or row per setting.
**Consequences:** after the first save in the UI, env changes to those values have no effect. Renaming or redefining a field needs a migration. Shortening retention deletes data at the next prune, irreversibly.

## ADR 3. The server computes energy, by the hour

**Decided:** on each tick, power × elapsed time is added to an hourly table (hour in the configured time zone). Gaps longer than three intervals are not integrated. Partial edge hours count proportionally. Hourly data is kept at least 62 days and at least as long as per-minute history.
**Why:** months must survive history pruning and a closed browser tab.
**Rejected:** computing in the browser; integrating history at query time; exact sums at arbitrary period edges.
**Consequences:** server downtime is not counted, so energy is understated. The one-time backfill covers CPU only. Changing the time zone does not recalculate the past.

## ADR 4. Cost is fixed when recorded

**Decided:** each row stores Wh, cost and currency at the tariff in force then. Sums in different currencies are shown side by side. Without a tariff the currency is empty and no cost is counted. A past month is written to the journal once, not before 00:05 on the 1st, and never pruned.
**Why:** a price or currency change must not rewrite the past.
**Rejected:** computing money at display time; currency conversion; treating a missing tariff as price 0.
**Consequences:** closed months can only be corrected by hand in the database (open months: see ADR 8). Hours recorded without a tariff cannot be priced later. A month may show two currencies and no single total.

## ADR 5. GPU card key (superseded by ADR 15)

**Decided:** a card is keyed by agent host plus its index in the agent's reply, assigned by the dashboard. GPU history is one row per answering card per tick, so a silent agent leaves a gap, not zeros.
**Why:** the reply had no stable identifier, and agents are updated separately.
**Rejected:** a column per card; a "host + name" key; adding an ID to the agent (at the time).
**Consequences:** the place key is still the fallback for cards without a UUID; if card order changes, histories get mixed, with no detector.

## ADR 6. Disk power is an estimate

**Decided:** watts depend on disk type (HDD, SATA SSD, NVMe) and state (active, idle, standby), editable in settings; a constant "other" wattage (default 0) is added. Physical disks are counted, arrays are not.
**Why:** disks are a noticeable share of a NAS's draw and have no power sensors.
**Rejected:** ignoring disks; measuring at the socket or UPS (deferred); a separate state probe that could wake a disk; counting an array as a disk.
**Consequences:** the estimate ends up in energy and cost permanently. Standby is seen with a delay of about 30 s. Default watts are not measured. The UI must keep the "≈" mark.

## ADR 7. Tariff history on top of settings

**Decided:** a `tariffs` table records an entry whenever a tariff field changes. `Settings.Energy` remains the current tariff. An entry applies from the moment it is entered; entries are deleted, never edited, and the only one cannot be deleted. The first entry, `initial`, is dated at the earliest recorded energy hour.
**Why:** to see past prices and undo a wrong one.
**Rejected:** history as the sole tariff source; an "effective from" field; editing entries.
**Consequences:** the tariff is stored twice, kept in one transaction. A price change entered late cannot be backdated.

## ADR 8. Deleting a tariff reprices open months only

**Decided:** hours in the deleted entry's window are repriced at the previous tariff (for the oldest entry, the next one), only from the first month not yet in the journal. The counter's money is adjusted too, in the same transaction.
**Why:** a mistyped price should be fixable, while the month journal stays immutable.
**Rejected:** repricing closed months; only removing the entry from the list; forbidding deletion of the oldest entry.
**Consequences:** closed months keep the wrong price. Entering the tariff again does not restore earlier costs.

## ADR 9. The boundary hour is split by recorded power

**Decided:** for an hour where a tariff window starts or ends, the share to reprice is the share of recorded power inside the window (`samples`, `samples_1m`), falling back to time when there is no power history.
**Why:** data may begin mid-hour, and a time split then left about 90% of the old cost.
**Rejected:** splitting by time only; splitting by power with no fallback.
**Consequences:** the result depends on how old the hour is, since pruned history falls back to the time split.

## ADR 10. The dashboard reads host GPUs and subtracts iGPU watts from CPU

**Decided:** host cards are read directly (`Source = "host"`) and then treated like agent cards. Cards passed to a VM are skipped. Intel load comes from the i915 PMU, else 100% minus RC6/gtidle; AMD from `gpu_busy_percent`. Intel integrated watts (RAPL uncore) are part of the package, so they are subtracted from CPU. Integrated temperature comes from Intel PMT (offsets keyed by GUID; unknown GUID means package temperature, labelled so); memory from DRM fdinfo; frequency is the average over GT awake time.
**Why:** the host's graphics were invisible; CPU and GPU layers must not exceed the total.
**Rejected:** running an agent on the host; subtracting only in the power chart; reading amdgpu watts on the host (on an APU they are the whole socket).
**Consequences:** CPU watts exclude graphics where uncore exists; older history keeps the whole package. Performance counters need a privileged container. Passing a card to a VM gives it a new key only if it has no UUID. Host NVIDIA support was added by ADR 12.

## ADR 11. AMD APU watts from a VM are not counted

**Decided:** the agent detects an APU by the `gpu_metrics` format (v2/v3; discrete cards use v1) and marks it `socket_power`; the dashboard drops its watts but keeps the other readings.
**Why:** the APU's `PPT` value is the power of the whole CPU socket, which RAPL on the host already counts.
**Rejected:** using `average_gfx_power` (the dashboard cannot know the VM is on the same host); a list of APU models.
**Consequences:** older agents still report socket power as GPU watts. An APU without `gpu_metrics` is treated as discrete. Such a card has no watt history.

## ADR 12. Host cards are found on the PCI bus

**Decided:** every PCI class 0x03 device is listed; a card without full metrics gets `no_driver`, `limited` or `no_tool`. Host NVIDIA is read with `nvidia-smi` every 10 s in its own goroutine (through `nsenter` from a container).
**Why:** a card without a bound driver did not show up at all, with no explanation.
**Rejected:** showing vfio cards (the agent shows them); calling `nvidia-smi` in the tick; enabling persistence mode (the dashboard only reads the host).
**Consequences:** cards without metrics are not stored or charted. An NVIDIA card already served by a loopback agent is not read twice. Installing a driver keeps the key and history.

## ADR 13. Health checks run on the server; muting is per problem kind

**Decided:** `health.Evaluate` is a pure function of the snapshot, sent over SSE. A problem can be muted by an ID made of object and kind (`health_muted`). An agent is unreachable after 30 s.
**Why:** problems were visible only to someone who looked at the right row.
**Rejected:** checking in the browser; muting a whole object (muting 91% disk usage would hide 97%).
**Consequences:** thresholds are looser than the card colours. Missing SMART data is not a problem (sleeping disks, USB bridges). A mute stays until removed.

## ADR 14. Agent sample expiry and version

**Decided:** agent sources are polled in the background; a request waits up to 1.5 s, then gets the previous reading. A reading older than 30 s (or three intervals) is replaced by the same cards with a status and no metrics; with no result yet the agent answers 503. The version is an integer in the `X-GPU-Agent` header (absent means 1).
**Why:** a dead driver used to be billed forever, slow polls made cards vanish, and positions could shift.
**Rejected:** dropping a failed card (shifts positions); version in the body (old dashboards expect an array); a build hash (every agent would look outdated).
**Consequences:** `gpu.AgentVersion` is bumped by hand. An NVIDIA card without a driver is now listed, which can shift an AMD card's index once.

## ADR 15. A card is identified by UUID

**Decided:** since version 3 agents send an optional `uuid` (NVIDIA; AMD `unique_id`), which replaces the place key, also for host cards. When a UUID is first seen at a place, everything stored under the place (history, energy, counter, alias, hiding, mutes) moves to the card, if the names match.
**Removing a card:** in Settings → GPUs, Remove is offered for a card that is offline. Merge joins it into a card with the same name. Delete erases its history, edits and registry row; its energy moves to `gpu:removed` ("Removed GPUs") so past totals do not change.
**Why:** one card passed between VMs showed up as several cards.
**Rejected:** merging by name (identical cards would collapse); manual merging only; a place-to-card mapping applied in every query.
**Consequences:** closed months change component keys, never sums. A different card of the same name that once sat in that place is absorbed too. Migration is irreversible and takes about a second once. After Delete the power chart loses that layer, not the total.

## ADR 16. One optional password, sessions on the server

**Decided:** there are no users, just one password, off by default. Sessions are stored as hashes with their creation time; the lifetime is a setting and may be unlimited. The password is hashed with PBKDF2-SHA256, 600,000 rounds. Ten wrong attempts in five minutes block an address for a while.
**Why:** on a trusted home network a login is a nuisance, elsewhere the page must not be open to everyone. PBKDF2 is in the Go standard library.
**Rejected:** user accounts (one household); signed tokens (cannot be ended early); HTTP basic auth (no logout, no "forever").
**Consequences:** without HTTPS the password crosses the network in the open, so a public address needs a VPN or an HTTPS proxy. A forgotten password is removed with `reset-password` on the server.

## ADR 17. The binary updates itself and can go back

**Decided:** the program replaces its own file and restarts with `exec` in the same process. The previous file stays; a version that does not survive its first start is rolled back on the next one.
**Why:** it works the same with and without systemd, and a broken release does not leave the server without a dashboard.
**Rejected:** a separate updater service (one more thing to install); apt packages (a repository to host and sign); updating the container from inside (needs the Docker socket, which is root on the host).
**Consequences:** the schema may only grow, because the previous version must open the same database. `prodashboard version` must keep printing exactly the tag. The checksum protects from a damaged download, not from a stolen GitHub account; release files also carry a build attestation.

## ADR 18. The dashboard asks, the agent updates itself

**Decided:** the Update button sends the agent a request without an address or a file. The agent finds the latest release of this project, checks it and installs it only if it is newer, with the same rollback as the dashboard.
**Why:** updating an agent meant logging in to every VM. The agent runs as root and has no password, so it must not run anything a stranger on the network sends.
**Rejected:** sending the binary from the dashboard (anyone could send another one); a shared secret (one more thing to set up in every VM); updating without a click (a card disappears for a moment).
**Consequences:** the VM needs internet access. Anyone on the network can start an update, but only to an official release. A dashboard built from `main` may expect a newer agent than the latest release has; the agent then says it is already the latest.
