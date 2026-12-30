<h1 align="center">
  <img src="./assets/images/logo_without_background.png" alt="logo" width="50" valign="middle">
  k8s-plex-backup
</h1>

![logo](./assets/images/logo.jpeg)

[![Tests](https://github.com/mainmain-rl/k8s-plex-backup/actions/workflows/tests.yaml/badge.svg?branch=main)](https://github.com/mainmain-rl/k8s-plex-backup/actions/workflows/tests.yaml)
[![Release](https://github.com/mainmain-rl/k8s-plex-backup/actions/workflows/release.yaml/badge.svg)](https://github.com/mainmain-rl/k8s-plex-backup/actions/workflows/release.yaml)
[![Pre-commit Checks](https://github.com/mainmain-rl/k8s-plex-backup/actions/workflows/pre-commit.yaml/badge.svg?branch=main)](https://github.com/mainmain-rl/k8s-plex-backup/actions/workflows/pre-commit.yaml)
[![Dependabot Updates](https://github.com/mainmain-rl/k8s-plex-backup/actions/workflows/dependabot/dependabot-updates/badge.svg?branch=main)](https://github.com/mainmain-rl/k8s-plex-backup/actions/workflows/dependabot/dependabot-updates)

A Kubernetes-native backup tool for Plex media server StatefulSets, works perfectly with the official [Plex helm chart](https://github.com/plexinc/pms-docker).

## Overview

This tool performs a zero-downtime backup of a Plex StatefulSet by:

1. [Scaling down](/internal/worker/worker.go#RunScaleDown) the StatefulSet to 0 replicas
2. Creating a compressed [tar.gz archive](/internal/worker/worker.go#RunBackup) of the Plex data directory
3. [Cleanup the backups](/internal/worker/worker.go#CleanupBackupsByAge) older than the RETENTION_DAYS env variable
4. [Scaling back up](/internal/worker/worker.go#RunScaleUp) to the replica count it had before the backup (def func to avoid service restart issues). A StatefulSet that was already stopped stays stopped

## Requirements

- Kubernetes cluster access (in-cluster or via kubeconfig)
- Go 1.27+
- mise 2025.10.21+

## Configuration

Set these environment variables:

| Variable | Description | Default |
| -------- | ----------- | ------- |
| `PLEX_NAMESPACE` | Namespace containing the Plex StatefulSet | Required |
| `PLEX_STATEFULSET_NAME` | Name of the Plex StatefulSet | Required |
| `SOURCE_DIRECTORY` | Path to the Plex data directory to backup | Required |
| `DESTINATION_DIRECTORY` | Directory where backup archives will be stored | Required |
| `SCALE_DOWN_TIMEOUT` | Timeout for scaling down StatefulSet | 5m |
| `SCALE_UP_TIMEOUT` | Timeout for scaling up StatefulSet, including the wait for the Plex pod to be Ready | 10m |
| `RETENTION_DAYS` | Number of days for Cleanup Backup (at least 1, the most recent backup is always kept) | 14 |
| `PLEX_EXCLUDED_DIRS` | Comma-separated names of directories or files to exclude from the backup (matched at any depth, spaces around commas are ignored) | `Cache,Codecs,Crash Reports` |
| `FLUXCD_OPTION` | Set the Flux reconciliation annotation while Plex is scaled down | false |
| `ARGOCD_OPTION` | Set the Argo CD skip-reconcile annotation while Plex is scaled down | false |

## Usage

```bash
# Build the binary
go build -o k8s-plex-backup ./cmd/k8s-plex-backup

# Run with environment variables
export PLEX_NAMESPACE=media
export PLEX_STATEFULSET_NAME=plex
export SOURCE_DIRECTORY=/data/plex
export DESTINATION_DIRECTORY=/backups
./k8s-plex-backup
```

## How It Works

1. **Scale Down**: The StatefulSet is scaled to 0 replicas, stopping the Plex service
2. **Backup**: A compressed tar.gz archive is created of the source directory with timestamp naming (e.g., `plex_backup_20240101_150405.tar.gz`)
3. **Scale Up**: The StatefulSet is restored to its original replica count, resuming the Plex service (it stays at 0 if Plex was stopped before the backup)

## Restore

See [docs/restore.md](docs/restore.md) for a step-by-step restore procedure.

## Architecture

### Package-Level Interconnection Diagram

```mermaid
graph TD
    A["cmd/k8s-plex-backup/main.go"] --> B["internal/config"]
    A --> C["internal/worker"]
    A --> D["internal/k8s"]

    B --> D

    C --> D
    C --> E["internal/targz"]

    subgraph "Internal Packages"
        B["config<br/>LoadConfig()"]
        C["worker<br/>RunScaleDown, RunScaleUp,<br/>RunBackup, CleanupBackupsByAge"]
        D["k8s<br/>BuildClientset, ScaleDown,<br/>ScaleUp, WaitForStatefulSet*"]
        E["targz<br/>TarGzDirectory"]
    end

    D --> F["k8s.io/client-go<br/>kubernetes.Interface"]
```

### Process Flow Diagram

```mermaid
sequenceDiagram
    participant CronJob as K8s CronJob
    participant Main as main.run()
    participant Config as config.LoadConfig()
    participant K8s as k8s.Client
    participant Worker as worker
    participant TarGz as targz

    CronJob->>Main: Trigger
    Main->>Config: LoadConfig()
    Config->>K8s: BuildClientset()
    K8s-->>Config: *kubernetes.Clientset
    Config-->>Main: Config struct
    Main->>Worker: RunScaleDown()
    Worker->>K8s: ScaleDown()
    Worker->>K8s: WaitForStatefulSetReplicas(0)
    K8s-->>Worker: Scale down confirmed

    Main->>Worker: RunBackup()
    Worker->>TarGz: TarGzDirectory()
    TarGz-->>Worker: Archive created
    Worker-->>Main: Backup complete

    Main->>Worker: CleanupBackupsByAge()
    Worker-->>Main: Old backups removed

    Note over Main: defer RunScaleUp()
    Worker->>K8s: ScaleUp()
    Worker->>K8s: WaitForStatefulSetReplicas(1)
    Worker->>K8s: WaitForStatefulSetPodReady()
    K8s-->>Worker: Pod ready
```

### Key Interconnections

| Source | Targets | Purpose |
|--------|---------|---------|
| `main.go` | `config`, `worker`, `k8s` | Orchestrates the entire backup flow |
| `config.go` | `k8s` | Builds the Kubernetes client |
| `worker.go` | `k8s`, `targz` | Coordinates scaling and archiving |
| `k8s/client.go` | *(none internal)* | Loads in-cluster or kubeconfig |
| `k8s/statefulset.go` | *(none internal)* | StatefulSet scaling logic |
| `targz/targz.go` | *(none internal)* | Standalone archiving logic |

### Design Observations

- **Clean layering**: `targz` and `k8s/client` are leaf packages with no internal dependencies.
- **Worker as hub**: `worker.go` is the central orchestrator that bridges Kubernetes operations and file archiving.
- **Config dependency**: `config.go` depends on `k8s.go` only for `BuildClientset()`, keeping configuration loading separate from Kubernetes business logic.

## Releases

Releases are automated with [Release Please](https://github.com/googleapis/release-please) from [Conventional Commits](https://www.conventionalcommits.org/):

1. Every push to `main` updates a release PR (next version + `CHANGELOG.md`).
2. Merging that PR starts the [Release workflow](.github/workflows/release.yaml): unit tests, a release candidate image `X.Y.Z-rc.N` (Trivy scan, SBOM, provenance), an end-to-end backup on a kind cluster for amd64 and arm64, and a GitHub pre-release. An issue labelled `release-candidate`, assigned to the repository owner, then asks to test the candidate and links to the workflow run to approve. It closes by itself when the run ends.
3. After a manual approval on the `production` environment, the **same image digest** is tagged `X.Y.Z`, `X.Y` and `latest`, and the `vX.Y.Z` GitHub Release is created.

Images: `ghcr.io/mainmain-rl/k8s-plex-backup`. Pushing a `dev-*` or `dev/*` branch publishes a test image tagged with the branch name.

## Contributing

Contributions are welcome! See [CONTRIBUTING.md](CONTRIBUTING.md). AI coding agents should also read [AGENTS.md](AGENTS.md).

## Notes

- Files that can't be read due to permission errors are skipped with a warning but you have to managed the [container rights](/manifest/cronjob.yaml) (`securityContext` of the pod template)
- The tool uses the in-cluster Kubernetes config when running inside a pod, or falls back to `~/.kube/config`
- Timeout values can be adjusted via environment variables for different cluster sizes
- Backup retention days can be adapt with the env variable
