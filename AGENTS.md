# AGENTS.md

Guidance for AI coding agents (and humans) working on this repository. See [CONTRIBUTING.md](CONTRIBUTING.md) for the general workflow.

## What the tool does

A one-shot Go binary run by a Kubernetes CronJob: it scales the Plex StatefulSet down, archives the Plex data directory to `plex_backup_YYYYMMDD_HHMMSS.tar.gz`, deletes archives older than `RETENTION_DAYS`, then scales Plex back up. Configuration comes only from environment variables (see the README table).

## Layout

| Path | Role |
| ---- | ---- |
| `cmd/k8s-plex-backup/main.go` | Orchestration: load config, scale down, backup, cleanup; scale-up is deferred |
| `internal/config` | Environment variables to `Config` (parsing and validation) |
| `internal/k8s` | Client creation, StatefulSet scale/patch, wait helpers |
| `internal/worker` | Steps called by `main` (`RunScaleDown`, `RunBackup`, `CleanupBackupsByAge`, `RunScaleUp`) |
| `internal/targz` | Standalone tar.gz archiving with exclusions |
| `manifest/` | Example CronJob and RBAC |

`targz` and `k8s` must not import other internal packages.

## Invariants (do not break)

1. **Plex is always restored.** Whatever fails after the scale-down (backup, cleanup, signal), the StatefulSet must be scaled back up, and a failed scale-up must make the process exit non-zero.
2. **The backup only starts once Plex has stopped writing** to the volume.
3. **Only complete archives carry the final `plex_backup_*.tar.gz` name.** The retention only ever considers files matching that exact pattern.
4. **Retention never deletes every backup.**
5. **Errors are returned, not swallowed.** Wrap with `fmt.Errorf("...: %w", err)` and return them; never call `panic` or `log.Fatal` outside `main`, and never leave a `fmt.Errorf(...)` result unused.
6. **The RBAC stays minimal**: `get`/`patch` on StatefulSets and `get` on Pods. Any new API call must be reflected in `manifest/role.yaml` and justified.

## Conventions

- Go version and tools are pinned in `mise.toml`. Format with `gofumpt`, lint with `golangci-lint run --tests=false ./...`.
- Kubernetes calls take a `context.Context` and are tested with `k8s.io/client-go/kubernetes/fake`; no test may need a real cluster or network.
- New environment variables: parse them in `internal/config` with a default, validate them there, and document them in the README table.
- Commits and PR titles follow Conventional Commits (`fix(worker): ...`). One issue per PR.
- Existing test comments are partly in French; new code, comments and docs are in English.

## Commands

```bash
go test ./...
golangci-lint run --tests=false ./...
gofumpt -l .            # must print nothing
pre-commit run --all-files
test/e2e/run.sh <image>   # end-to-end backup on kind (Docker + kind required)
```

## CI and releases

- `.github/workflows/tests.yaml`: unit tests (`-race`), `govulncheck`, Docker build + e2e on kind. `pre-commit.yaml`: format, lint, kubeconform.
- `release-please.yaml` + `release.yaml`: releases come from Conventional Commits; never bump versions or edit `CHANGELOG.md` / `.release-please-manifest.json` by hand.
- Actions in workflows that can write packages are pinned by commit SHA.
