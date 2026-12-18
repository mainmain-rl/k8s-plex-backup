# Contributing to k8s-plex-backup

Thanks for your interest in improving k8s-plex-backup! Bug reports, ideas, documentation and code are all welcome.

## Reporting a bug or suggesting an idea

Open an [issue](https://github.com/mainmain-rl/k8s-plex-backup/issues/new/choose) and pick the matching template. For a bug, the job logs and your CronJob manifest (without secrets) are usually what helps most.

Issues labelled [`good first issue`](https://github.com/mainmain-rl/k8s-plex-backup/labels/good%20first%20issue) are a good place to start.

## Development setup

The toolchain is pinned with [mise](https://mise.jdx.dev/) in `mise.toml` (Go, pre-commit, golangci-lint, gofumpt, kubeconform when present).

```bash
mise install          # install the pinned tools
pre-commit install    # run the checks before each commit
```

## Checks

The same checks run locally and in CI (`.github/workflows/pre-commit.yaml`):

```bash
pre-commit run --all-files     # everything below at once
go test ./...                  # unit tests
golangci-lint run --tests=false ./...
gofumpt -l .                   # must print nothing
```

Tests use the client-go fake clientset (`k8s.io/client-go/kubernetes/fake`), so no cluster is needed. Please add or update tests with every behaviour change.

## Trying it against a cluster

```bash
go build -o k8s-plex-backup ./cmd/k8s-plex-backup
export PLEX_NAMESPACE=plex PLEX_STATEFULSET_NAME=plex-plex-media-server
export SOURCE_DIRECTORY=/path/to/plex/data DESTINATION_DIRECTORY=/tmp/backups
./k8s-plex-backup     # uses ~/.kube/config or $KUBECONFIG
```

This really scales your Plex StatefulSet down and up: use a test cluster or a moment when nobody is watching. Example manifests are in [`manifest/`](manifest/).

## Pull requests

1. Fork the repository and create a branch from `main`.
2. Keep one topic per pull request, and link the issue it closes (`Closes #123`).
3. Use [Conventional Commits](https://www.conventionalcommits.org/) for commit messages and PR titles, as in the history: `fix(worker): ...`, `feat(k8s): ...`, `docs: ...`, `ci: ...`.
4. Make sure `pre-commit run --all-files` passes.
5. Update the README when you add or change an environment variable or a behaviour users can see.

## Checks on pull requests

Besides pre-commit, the [Tests workflow](.github/workflows/tests.yaml) runs the unit tests with `-race`, `govulncheck`, and an end-to-end backup on a kind cluster. You can run the end-to-end test locally (needs Docker and [kind](https://kind.sigs.k8s.io/)):

```bash
docker build -t k8s-plex-backup:dev .
test/e2e/run.sh k8s-plex-backup:dev
```

## Releases

Releases are automated with Release Please: commit messages decide the next version (`fix` → patch, `feat` → minor, `!` or `BREAKING CHANGE` → major) and the changelog, so please follow Conventional Commits. Maintainers merge the release PR, then approve the promotion of the tested image. See the "Releases" section of the README.

Pushing a `dev-*` or `dev/*` branch publishes a test image tagged with the branch name.
