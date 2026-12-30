#!/usr/bin/env python3
"""Generates internal/metrics/intel_gpu_ids.txt, names of Intel graphics from pci.ids.

Used where the system has no pci.ids (Synology DSM, Alpine).
pci.ids: https://pci-ids.ucw.cz, GPL-2.0-or-later or BSD-3-Clause.

    curl -so /tmp/pci.ids https://pci-ids.ucw.cz/v2.2/pci.ids
    python3 scripts/gen-intel-gpu-ids.py /tmp/pci.ids > internal/metrics/intel_gpu_ids.txt
"""
import re
import sys

GRAPHICS = re.compile(r"graphics|\bArc\b|Iris|\bGT[1-4]", re.I)


def main(path: str) -> None:
    version = ""
    in_intel = False
    rows = []
    with open(path, encoding="utf-8", errors="replace") as f:
        for line in f:
            line = line.rstrip("\n")
            if line.startswith("#\tVersion:"):
                version = line.split(":", 1)[1].strip()
            if not line or line[0] == "#":
                continue
            if line[0] != "\t":
                in_intel = line.startswith("8086  ")
                continue
            if in_intel and not line.startswith("\t\t"):
                dev, name = line[1:5], line[7:].strip()
                if GRAPHICS.search(name):
                    rows.append((dev, name))
    print(f"# Intel graphics from pci.ids {version} (GPL-2.0-or-later or BSD-3-Clause);")
    print("# regenerate: scripts/gen-intel-gpu-ids.py. Format: <device id>\\t<name>")
    for dev, name in rows:
        print(f"{dev}\t{name}")


if __name__ == "__main__":
    main(sys.argv[1])
