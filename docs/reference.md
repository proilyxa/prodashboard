# Reference

Everything you can change while the dashboard runs is on the **Settings** page. This file covers the rest.

## Environment variables

Native: `/opt/prodashboard/.env`, then `sudo systemctl restart prodashboard`. Docker: `environment:` in the compose file.

| Variable | Default | Purpose |
|---|---|---|
| `ADDR` | `:3011` | Address and port of the page |
| `DB_PATH` | `metrics.db` next to the program, `/data/metrics.db` in Docker | Settings and history |
| `TRUSTED_PROXIES` | only this machine | Reverse proxies, see below. Addresses or networks, comma-separated |
| `HOST_PROC`, `HOST_SYS`, `SYS_PATH`, `HOST_ROOT` | the host's own paths | Where Docker mounts the host |

These are read only on the very first start, afterwards the Settings page wins:
`SAMPLE_INTERVAL` (`2s`), `PROCESS_INTERVAL` (`3s`), `PROCESS_COUNT` (`20`), `RETENTION` (`168h`),
`GPU_AGENTS` (comma-separated addresses), `ENERGY_PRICE` (`0`), `TZ` (the host's zone).

A relative `DB_PATH` in `.env` is counted from the folder of that file.

## Reverse proxy

- It must set `X-Forwarded-Proto: https`, so that the login cookie is never sent unencrypted. Caddy, Traefik and
  Nginx Proxy Manager do.
- Ten wrong passwords block an address for five minutes. If the proxy runs in a container or on another machine, name
  it in `TRUSTED_PROXIES`, for example `172.16.0.0/12`. Otherwise all visitors count as one address.
- Without a password the dashboard answers under any host name. Set one if the page is reachable by a public name.

## Updates

- Once a day the server asks GitHub for the latest release. Turn it off in **Settings → About**.
- **Update** downloads the release file, compares it with `checksums.txt`, checks that it starts, replaces
  the program and restarts it. The previous version stays next to it as `prodashboard.old`. The page shows
  the progress of an update started from any browser, also after a reload.
- If the new version does not start, the previous one comes back by itself. Without a service, start the
  program once more for that.
- The same from a terminal: `sudo /opt/prodashboard/prodashboard update`.
- Release files carry a build attestation: `gh attestation verify <file> -R proilyxa/prodashboard`.

## Where the numbers come from

| Value | Source |
|---|---|
| CPU watts | RAPL counters of the first processor package. Integrated graphics are shown separately where the processor reports them |
| GPU of the host | Intel `i915`/`xe`, AMD `amdgpu`, NVIDIA through `nvidia-smi` |
| GPU in a VM | [GPU agent](gpu-agent.md) |
| Disk watts | An estimate by disk type and state, adjustable in **Settings → Power estimate** |
| Disk health | `smartctl`, asked not to wake sleeping disks. Some disks and USB adapters ignore that |
| ZFS, LVM thin pools | `zpool`, `lvs` and `pvs` of the host |

AMD cards of the host show no watts: on processors with graphics that number covers the whole socket,
which is already counted as CPU.

A graphics card that cannot be read is still listed, with the reason:

| Label | Meaning |
|---|---|
| No driver | No kernel driver is attached to the card |
| Limited driver | The driver (`nouveau`, `radeon`, …) reports no load or memory |
| No nvidia-smi | The NVIDIA driver is there, but `nvidia-smi` does not answer |

In Docker, a disk mounted after the container has started appears after `docker compose restart`. To see it at
once, use `/:/host/root:ro,rslave`; it needs a system where `/` is a shared mount, as on Debian and Ubuntu.

## Energy

- kWh and money are counted on the server, so nothing is lost while the page is closed.
- The price in force at that moment is used. A new price does not change the past.
- Deleting an entry of the tariff history recalculates its hours, except in finished months.
- Finished months are kept forever, regardless of how long the history is stored.

## Synology DSM

DSM has no power driver, so CPU watts are read from the processor registers. Load the module at every
boot, for example with a Task Scheduler task run as root:

```bash
insmod /lib/modules/msr.ko
```

Memory of integrated graphics shows `—` while something uses it: the DSM kernel has no such statistics.

## API

`GET /api/metrics/current` returns the current state as JSON, `GET /healthz` answers when the server is up.
With a password set, everything needs a login except `/healthz`, `/static/` and the login itself.
