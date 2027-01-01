# GPU agent — install / start / stop

A passed-through GPU is invisible to the host, so GPU watts/temperature are read
**inside each VM** by a small agent — the same `prodashboard` binary run with
the `gpu-agent` argument. It serves JSON on **TCP 9101** and the dashboard polls
it. Vendor-generic: NVIDIA via the driver's NVML library on Windows and `nvidia-smi` on
Linux, AMD/Intel via Linux sysfs.

AMD integrated graphics (an APU such as the Radeon 780M passed into a VM) is
detected by its `gpu_metrics` format (v2+). Its hwmon watts (`PPT`) are the
power of the whole CPU socket, so the agent flags them `socket_power` and the
dashboard shows the card without watts: temperature, load, clock and memory only
([ADR 11](decisions.md)). Its memory is the reserved part plus the system RAM the driver can use
(VRAM + GTT).

## Get the binary

Download the binary for the VM from the
[GitHub releases page](https://github.com/proilyxa/prodashboard/releases):

- `prodashboard-windows-amd64.exe` — Windows
- `prodashboard-linux-amd64` — Linux x86
- `prodashboard-linux-arm64` — Linux ARM

---

## Windows — tray app

1. Put the `.exe` somewhere stable, e.g. `C:\gpu-agent\`.
2. Start it with a normal double-click, **not** as Administrator. The agent keeps the
   NVIDIA driver loaded by itself, so an idle card stays at its low power without
   admin rights. From an elevated agent Windows 11 may refuse to open the config and
   the log.
3. A **tray icon** (graphics card) appears and the agent starts on `:9101`.
   Right-click it:
   - **Check for updates** — looks for a new release on GitHub. Open the menu again to see the
     answer: when there is one, the same item installs it and restarts the agent. The agent never
     checks by itself.
   - **Run at startup** — checkbox; autostart on login (a Scheduled Task named
     `ProDashboardGPUAgent`). Windows asks for admin rights (UAC) only to remove an
     old task that was created by an elevated agent; the checkbox shows what is
     actually registered. If it does not change, the reason is in the log. The task keeps the
     path of the exe: if you move the exe, untick and tick again.
   - **Open config** — opens `gpu-agent.json` (next to the exe) in the default editor.
   - **Open log** — opens `gpu-agent.log` (next to the exe).
   - **Quit** — stops the agent.
4. Allow the port through the firewall (once, admin PowerShell):
   ```powershell
   New-NetFirewallRule -DisplayName "gpu-agent" -Direction Inbound -Protocol TCP -LocalPort 9101 -Action Allow
   ```

The NVIDIA driver installs everything the agent needs. If NVML is unavailable, the agent
falls back to `nvidia-smi.exe`, which must then be on PATH.

> Headless Windows (no desktop, no tray)? Run it as a console process instead:
> `prodashboard-windows-amd64.exe gpu-agent` (keep alive with Task Scheduler
> / NSSM).

---

## Linux — one-command install (systemd)

```bash
chmod +x prodashboard-linux-amd64                  # or -linux-arm64
sudo ./prodashboard-linux-amd64 gpu-agent install   # copies itself to /opt/prodashboard-agent and starts
```

The downloaded file is not needed after that. Control the agent with:

```bash
sudo systemctl status gpu-agent                     # or start, stop, restart
journalctl -u gpu-agent -f                          # live log
sudo /opt/prodashboard-agent/prodashboard gpu-agent uninstall   # remove completely
```

`install` enables autostart on boot and runs as root (so persistence mode works).
To run once in the foreground without a service:
`./prodashboard-linux-amd64 gpu-agent`. Firewall: `sudo ufw allow 9101/tcp`.

---

## Config — `gpu-agent.json` (next to the binary)

Created automatically on first run. Edit it (tray → **Open config**, or any text
editor) and **restart the agent** to apply:

```json
{
  "addr": ":9101",
  "poll_interval_seconds": 10
}
```

A file with a mistake stops the agent with a message instead of being ignored.

- `addr` — listen address/port.
- `poll_interval_seconds` — how often the GPU is actually queried (default 10).
  Larger = lighter on the card (idles closer to ~8 W, but the number updates less
  often); smaller = more live but the card stays awake and draws more.

The dashboard requests the agent every couple of seconds but gets a cached value;
the real query of the card happens at most once per `poll_interval_seconds`.

## When the driver stops answering

- A slow `nvidia-smi` (a full-screen game) does not delay the reply: the agent sends
  the previous reading.
- A reading older than 30 s (or three poll intervals) is never sent. The card stays on
  the dashboard without numbers and with a warning, so its watts are not counted.
- On Windows the agent reopens NVML by itself after a driver update or crash.
- On Linux an NVIDIA card without a working driver is shown with a warning, too.

## Agent version

The agent reports its version in the `X-GPU-Agent` header. The dashboard marks an older
one in Settings → GPUs and warns about it on the Health tab. Older agents keep working.

An outdated agent of version 5 or later gets an **Update** button there. **Check for updates** on the
same page asks GitHub for the latest release and offers it to every agent that lacks it (dashboard
v1.2.0 or later: update the dashboard first). The agent downloads the latest
release from GitHub, checks it against the checksums, replaces its own file and restarts; settings and
autostart stay. If the new version does not start, the previous one comes back (an agent started by hand
on Linux does it on its next start). The VM needs internet access, and the agent needs write access to
its own folder.

To update by hand (versions 1 to 4, a VM without internet, an agent started as
`prodashboard-windows-amd64.exe gpu-agent`): on Linux, download the new binary and run its
`gpu-agent install` again; on Windows, quit the tray app, replace the `.exe` and start it again.

The agent has no password: anyone who can reach its port can read the card and start an update, but only
to the latest official release. Keep the port inside your network.

Since version 3 the agent also reports the card's own UUID (NVIDIA, and AMD since Vega).
A card passed from one VM to another is then a single card with one history and one
energy total. Update the agent in every VM that gets the card: the records of each VM
join the card the first time the card is seen there with the new agent.

---

## Point the dashboard at the agents

Open **Settings → GPUs → Add agent**, enter `http://<VM address>:9101` and save. The card appears within seconds.

Find a libvirt VM's address with `virsh domifaddr <vm-name>`. Cards of an unreachable agent stay on the dashboard
without numbers.

`GPU_AGENTS` in the environment (comma-separated addresses) does the same, but only on the very first start.
