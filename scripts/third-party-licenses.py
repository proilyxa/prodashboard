#!/usr/bin/env python3
"""Writes THIRD_PARTY_LICENSES.md for every module linked into the release binaries."""
import os
import pathlib
import subprocess

ROOT = pathlib.Path(__file__).resolve().parent.parent
PREFIXES = ("LICENSE", "LICENCE", "COPYING", "NOTICE")


def go(*args, **env):
    return subprocess.run(["go", *args], cwd=ROOT, env={**os.environ, "CGO_ENABLED": "0", **env},
                          capture_output=True, text=True, check=True).stdout


def block(path):
    text = pathlib.Path(path).read_text(errors="replace").strip()
    return "```\n" + text.replace("```", "'''") + "\n```\n"


modules = {}
fmt = "{{with .Module}}{{if not .Main}}{{.Path}}|{{.Version}}|{{.Dir}}{{end}}{{end}}"
for goos in ("linux", "windows"):
    for line in go("list", "-deps", "-f", fmt, ".", GOOS=goos).splitlines():
        path, version, folder = line.split("|")
        modules[path] = (version, folder)

out = ["# Third-party licenses\n", "ProDashboard includes the software below.\n"]
for path, (version, folder) in sorted(modules.items()):
    files = [f for f in sorted(os.listdir(folder)) if f.upper().startswith(PREFIXES)]
    assert files, f"no license in {path}"
    out.append(f"## {path} {version}\n")
    out += [block(os.path.join(folder, f)) for f in files]

goroot = pathlib.Path(go("env", "GOROOT").strip())
out.append("## Go standard library\n")
out.append(block(next(p for p in (goroot / "LICENSE", goroot.parent / "LICENSE") if p.exists())))
out.append("## uPlot 1.6.31\n")
out.append(block(ROOT / "static" / "uplot.LICENSE"))
out.append("## pci.ids\n")
out.append("`internal/metrics/intel_gpu_ids.txt` is derived from https://pci-ids.ucw.cz and used under the 3-clause BSD license.\n")
out.append(block(ROOT / "scripts" / "pci-ids.LICENSE"))
(ROOT / "THIRD_PARTY_LICENSES.md").write_text("\n".join(out))
