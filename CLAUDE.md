# CLAUDE.md

ProDashboard: a home server dashboard. One Go binary, SQLite, vanilla JS, no build step for the frontend.

## Rules

- **No comments.** Good code does not need them: rename, split or simplify instead. The only exception is a
  truly tricky spot where a reader would break something without the explanation. Then write why, in one or
  two lines of English. No doc comments that repeat a name, no section headers, no history.
- Everything in the repository is in English: UI, logs, docs, commit messages.
- UI copy is short and plain. Finite choices are lists or switches, not free text.
- README stays short. Details go to `docs/reference.md`, reasons to `docs/decisions.md`.
- No personal data: no real names, and no addresses or host names of a real installation. Examples use `192.168.122.x`, `10.0.0.x` or `*.example`.
- Builds are `CGO_ENABLED=0`. A new dependency needs a strong reason; then run `python3 scripts/third-party-licenses.py`.

## Check

```bash
test -z "$(gofmt -l .)" && go vet ./... && go test ./... && GOOS=linux go vet ./... && GOOS=windows go vet ./... \
 && for f in static/app.js static/system.js static/login.js; do node --check $f; done && node --test tests/*.cjs
go test -race ./internal/auth ./internal/collector ./internal/energy ./internal/settings ./internal/store ./internal/update
```

Watts, temperatures and disks exist only on Linux; on macOS those blocks are empty.

## Map

| Path | What |
|---|---|
| `main.go`, `cli.go` | server start, commands |
| `internal/metrics` | reads the host: CPU, RAPL, disks, SMART, GPUs, processes, VMs |
| `internal/collector` | the tick, GPU agents, streams |
| `internal/store` | SQLite: history, energy, sessions |
| `internal/energy`, `internal/settings`, `internal/health` | kWh and tariffs, settings, problems |
| `internal/auth` | password, sessions, the guard around every request |
| `internal/update` | releases from GitHub, swap and rollback |
| `internal/installer` | systemd service of the dashboard |
| `internal/gpu`, `internal/gpuagent`, `internal/agentsvc`, `internal/traywin` | GPU cards, the agent, its Linux service and Windows tray |
| `internal/webhandlers`, `templates`, `static` | API and page |

## Do not break

- Every source is optional: missing hardware gives `null` and a hidden block, never an error.
- Schema changes only add (`schema`, `migrations`): after a rollback the previous version opens the same database.
- One-time data fixes: a new entry at the end of `repairs`, never an edit of an old one.
- `/gpu` of the agent only gains fields: agents are updated separately. Changed the agent? Raise `gpu.AgentVersion`.
- The old binary runs `prodashboard version` on the new one and compares the output with the tag. Keep that command.
- New changing endpoints require the `X-Requested-With` header. `PUT /api/settings` relies on the CORS preflight instead.
- New routes are behind the password by default; `isPublic` in `internal/auth` is the only list of exceptions.
- Data goes into `innerHTML` only through `escapeHTML`.
- `settings.Manager.ApplyTariff` holds the settings mutex: no `Get` or `Update` inside.

## Release

Push a tag `vX.Y.Z` without leading zeros. GitHub Actions tests it, builds the binaries and the image, and publishes the release.

`.forgejo/workflows/build.yml` is for a private Forgejo copy: every push to `main` builds an image there, without tests. It needs
the secret `REGISTRY_TOKEN`, and the variable `REGISTRY` if the registry is not at the address of Forgejo itself.
