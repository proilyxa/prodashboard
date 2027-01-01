<h1 align="center">
  <img src="static/icon.svg" width="72" alt=""><br>
  ProDashboard
</h1>

<p align="center">See what your home server is doing, how much power it uses and what that costs.</p>

![Overview](docs/images/overview.png)

- CPU, memory, disks, network and processes, live. Load, temperatures, watts and network with history
- **Watts of the CPU, graphics cards and disks**, turned into kWh and money
- Disk health, RAID, ZFS and LVM, with a list of what needs attention
- Graphics cards of the server and of its virtual machines
- One small program, no database to set up. Optional password

| Processes | Energy |
|---|---|
| ![Processes](docs/images/processes.png) | ![Energy](docs/images/energy.png) |
| **Health** | **Login** |
| ![Health](docs/images/health.png) | ![Login](docs/images/login.png) |

## Install natively

Debian 12+, Ubuntu 22.04+ or Proxmox 8+:

```bash
wget -qO- https://github.com/proilyxa/prodashboard/releases/latest/download/install.sh | sudo sh
```

or

```bash
curl -fsSL https://github.com/proilyxa/prodashboard/releases/latest/download/install.sh | sudo sh
```

On Proxmox, or anywhere you are already root, leave out `sudo`.

Open `http://<server address>:3011`. ProDashboard starts with the system and updates itself with a
button in **Settings → About**.

| I want to | Command |
|---|---|
| Start, stop, check | `sudo systemctl start prodashboard` (or `stop`, `status`) |
| Remove, keep settings and history | `sudo /opt/prodashboard/prodashboard uninstall` |
| **Remove completely** | `sudo /opt/prodashboard/prodashboard uninstall --purge` |

Without autostart, or on another port:

```bash
wget -qO- https://github.com/proilyxa/prodashboard/releases/latest/download/install.sh | sudo sh -s -- --no-autostart
wget -qO- https://github.com/proilyxa/prodashboard/releases/latest/download/install.sh | sudo sh -s -- --addr :8080
```

Disk health and memory speed need two common tools:

```bash
sudo apt install smartmontools dmidecode && sudo systemctl restart prodashboard
```

**Just try it**, without installing (on ARM take `prodashboard-linux-arm64`):

```bash
wget -O prodashboard https://github.com/proilyxa/prodashboard/releases/latest/download/prodashboard-linux-amd64
chmod +x prodashboard
sudo ./prodashboard
```

## Install with Docker Compose

Save this as `docker-compose.yml` and run `docker compose up -d`:

```yaml
services:
  prodashboard:
    image: ghcr.io/proilyxa/prodashboard:latest
    container_name: prodashboard
    restart: unless-stopped
    network_mode: host      # all interfaces of the host, not of the container
    pid: host               # ZFS, NVIDIA and LVM tools of the host, process names
    privileged: true        # SMART and power counters
    environment:
      ADDR: ":3011"         # address and port of the page
      HOST_PROC: /host/proc
      HOST_SYS: /host/sys
      SYS_PATH: /host/sys
      HOST_ROOT: /host/root
    volumes:
      - /proc:/host/proc:ro
      - /sys:/host/sys:ro
      - /dev:/dev
      - /:/host/root:ro
      - ./data:/data        # settings and history
```

Open `http://<server address>:3011`.

| I want to | Command |
|---|---|
| Update | `docker compose pull && docker compose up -d` |
| **Remove completely** | `docker compose down --rmi all && sudo rm -f ./data/metrics.db* && sudo rmdir ./data` |

## GPU agents

Cards that the server uses itself are found automatically. You need an agent only for a card that is
**passed through to a virtual machine**: the server cannot see it any more, so a small program inside
the VM reads its load, temperature and watts and hands them to the dashboard.

1. Download the program for the VM from [Releases](https://github.com/proilyxa/prodashboard/releases).
2. Start it in the VM:
   - **Windows**: run `prodashboard-windows-amd64.exe`. It sits in the tray, where you can turn on
     **Run at startup**.
   - **Linux**: `chmod +x prodashboard-linux-amd64 && sudo ./prodashboard-linux-amd64 gpu-agent install`
3. Allow TCP port 9101 in the VM's firewall.
4. In the dashboard, open **Settings → GPUs → Add agent** and enter `http://<VM address>:9101`.

Later, when a new version is out, there is an **Update** button next to the agent on the same page
(agents v1.1.0 or later, older ones are updated by hand). Update the dashboard first.

More: [GPU agent guide](docs/gpu-agent.md).

## Password

There is no password at first, so anyone on your network can open the page. Set one in
**Settings → General → Access**, where you also choose how long a login lasts, up to forever.

Do not open the port to the internet directly: use a VPN or an [HTTPS reverse proxy](docs/reference.md#reverse-proxy).

Forgot it? `sudo /opt/prodashboard/prodashboard reset-password`, or in Docker
`docker exec prodashboard prodashboard reset-password && docker restart prodashboard`.

## Supported systems

| System | Native | Docker |
|---|---|---|
| Debian 12+, Ubuntu 22.04+, Proxmox 8+ | yes | yes |
| Other Linux with systemd | should work | should work |
| Synology DSM 7 | no | yes, [CPU watts need one step](docs/reference.md#synology-dsm) |

CPU watts need an Intel or AMD x86-64 processor. On ARM64 everything else works. Disk watts are
estimates, and the total is not a wall-socket measurement.

## More

[Reference](docs/reference.md) · [Architecture](docs/architecture.md) · [Design decisions](docs/decisions.md) · [MIT license](LICENSE)
