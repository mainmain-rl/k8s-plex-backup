#!/usr/bin/env bash
# End-to-end test of a published (or locally built) k8s-plex-backup image.
#
# Creates a kind cluster with a fake Plex StatefulSet (busybox writing a
# Plex-like data directory on a hostPath), applies the RBAC from manifest/,
# runs the image as a Job and checks that:
#   - the Job succeeds (and logs the expected version),
#   - the StatefulSet is back to 1 replica with a Ready pod,
#   - exactly one plex_backup_*.tar.gz was written, containing the Plex data
#     but not the excluded Cache directory.
#
# Used by the Tests workflow on every PR and by the Release workflow on each
# release candidate, for every platform, before it can be promoted.
#
# Requires docker and kind. kubectl is not needed: the one inside the kind
# node is used.
#
# Usage: test/e2e/run.sh <image> [platform] [expected-version]
#   e.g. test/e2e/run.sh ghcr.io/mainmain-rl/k8s-plex-backup@sha256:... linux/arm64 1.3.0
set -euo pipefail

IMAGE="$1"
PLATFORM="${2:-linux/amd64}"
EXPECTED_VERSION="${3:-}"

ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
CLUSTER="${KIND_CLUSTER_NAME:-k8s-plex-backup-e2e}"
NODE="${CLUSTER}-control-plane"
LOCAL_IMAGE="k8s-plex-backup:e2e"
ARCHIVE="$(mktemp)"
NS="plex"
STS="plex"
DATA_DIR="/var/e2e/plex-data"
BACKUP_DIR="/var/e2e/plex-backup"
PLEX_DIR="Library/Application Support/Plex Media Server"
FAILURES=0

fail() { echo "❌ $*"; FAILURES=$((FAILURES + 1)); }
pass() { echo "✅ $*"; }
# kubectl from inside the kind node
k() { docker exec -i "$NODE" kubectl --kubeconfig /etc/kubernetes/admin.conf "$@"; }

dump() {
  echo "----- diagnostics -----"
  k -n "$NS" get statefulset,pods,jobs -o wide || true
  k -n "$NS" describe job backup || true
  k -n "$NS" logs job/backup || true
}

cleanup() {
  rm -f "$ARCHIVE"
  if [[ "${KEEP_CLUSTER:-}" != "1" ]]; then
    kind delete cluster --name "$CLUSTER" >/dev/null 2>&1 || true
  fi
}
trap cleanup EXIT

echo "▶ Preparing image $IMAGE ($PLATFORM)"
if ! docker image inspect "$IMAGE" >/dev/null 2>&1; then
  docker pull --platform "$PLATFORM" "$IMAGE"
fi
docker tag "$IMAGE" "$LOCAL_IMAGE"

echo "▶ Creating kind cluster $CLUSTER"
kind create cluster --name "$CLUSTER" --wait 180s
# Not "kind load docker-image": it imports every platform of a multi-platform
# image, but only $PLATFORM was pulled.
docker save --platform "$PLATFORM" -o "$ARCHIVE" "$LOCAL_IMAGE"
kind load image-archive "$ARCHIVE" --name "$CLUSTER"

echo "▶ Deploying a fake Plex StatefulSet"
k create namespace "$NS"
k apply -f - <<YAML
apiVersion: apps/v1
kind: StatefulSet
metadata:
  name: ${STS}
  namespace: ${NS}
spec:
  replicas: 1
  serviceName: ${STS}
  selector:
    matchLabels: {app: plex}
  template:
    metadata:
      labels: {app: plex}
    spec:
      terminationGracePeriodSeconds: 2
      containers:
        - name: plex
          image: busybox:1.37
          command:
            - sh
            - -c
            - |
              mkdir -p "/data/${PLEX_DIR}/Cache"
              echo "<Preferences e2e=\"1\"/>" > "/data/${PLEX_DIR}/Preferences.xml"
              echo "regenerable" > "/data/${PLEX_DIR}/Cache/thumb.bin"
              touch /tmp/ready
              exec sleep 3600
          readinessProbe:
            exec: {command: [cat, /tmp/ready]}
            periodSeconds: 1
          volumeMounts:
            - {name: data, mountPath: /data}
      volumes:
        - name: data
          hostPath: {path: ${DATA_DIR}, type: DirectoryOrCreate}
YAML
k -n "$NS" rollout status statefulset/"$STS" --timeout=180s

echo "▶ Applying the RBAC from manifest/"
for f in "$ROOT"/manifest/service-account.yaml "$ROOT"/manifest/role*.yaml; do
  k apply -f - < "$f"
done

echo "▶ Running the backup Job"
k apply -f - <<YAML
apiVersion: batch/v1
kind: Job
metadata:
  name: backup
  namespace: ${NS}
spec:
  backoffLimit: 0
  template:
    spec:
      serviceAccountName: kube-plex-backup
      restartPolicy: Never
      securityContext: {runAsUser: 0, runAsGroup: 0}
      containers:
        - name: backup
          image: ${LOCAL_IMAGE}
          imagePullPolicy: Never
          env:
            - {name: PLEX_NAMESPACE, value: "${NS}"}
            - {name: PLEX_STATEFULSET_NAME, value: "${STS}"}
            - {name: SOURCE_DIRECTORY, value: /data}
            - {name: DESTINATION_DIRECTORY, value: /backup}
            - {name: SCALE_DOWN_TIMEOUT, value: 2m}
            - {name: SCALE_UP_TIMEOUT, value: 3m}
          volumeMounts:
            - {name: data, mountPath: /data, readOnly: true}
            - {name: backup, mountPath: /backup}
      volumes:
        - name: data
          hostPath: {path: ${DATA_DIR}, type: Directory}
        - name: backup
          hostPath: {path: ${BACKUP_DIR}, type: DirectoryOrCreate}
YAML

# Emulation-free but CI runners can be slow: give the whole run 8 minutes.
status=""
for _ in $(seq 1 240); do
  succeeded="$(k -n "$NS" get job backup -o jsonpath='{.status.succeeded}' 2>/dev/null || true)"
  failed="$(k -n "$NS" get job backup -o jsonpath='{.status.failed}' 2>/dev/null || true)"
  if [[ "$succeeded" == "1" ]]; then status=succeeded; break; fi
  if [[ -n "$failed" && "$failed" != "0" ]]; then status=failed; break; fi
  sleep 2
done
logs="$(k -n "$NS" logs job/backup 2>/dev/null || true)"
echo "$logs" | sed 's/^/  │ /'

if [[ "$status" == "succeeded" ]]; then
  pass "backup Job succeeded"
else
  dump
  echo "❌ backup Job did not succeed (status: ${status:-timeout})"
  exit 1
fi

if [[ -n "$EXPECTED_VERSION" ]]; then
  if grep -q "version ${EXPECTED_VERSION}\$" <<<"$logs"; then
    pass "binary reports version ${EXPECTED_VERSION}"
  else
    fail "expected version ${EXPECTED_VERSION} in the logs"
  fi
fi

replicas="$(k -n "$NS" get statefulset "$STS" -o jsonpath='{.spec.replicas}')"
if [[ "$replicas" == "1" ]]; then
  pass "StatefulSet scaled back to 1 replica"
else
  fail "StatefulSet has ${replicas} replica(s) after the backup, expected 1"
fi
if k -n "$NS" wait --for=condition=Ready pod/"${STS}-0" --timeout=120s >/dev/null; then
  pass "Plex pod is Ready again"
else
  fail "Plex pod is not Ready after the backup"
fi

archives="$(docker exec "$NODE" sh -c "ls ${BACKUP_DIR}/plex_backup_*.tar.gz 2>/dev/null" || true)"
count="$(grep -c . <<<"$archives" || true)"
if [[ "$count" == "1" ]]; then
  pass "one archive written: $(basename "$archives")"
  content="$(docker exec "$NODE" tar -tzf "$archives")"
  if grep -q "${PLEX_DIR}/Preferences.xml\$" <<<"$content"; then
    pass "archive contains Preferences.xml"
  else
    fail "Preferences.xml missing from the archive"
  fi
  if grep -q "${PLEX_DIR}/Cache" <<<"$content"; then
    fail "excluded Cache directory found in the archive"
  else
    pass "Cache directory excluded"
  fi
else
  fail "expected exactly one archive in ${BACKUP_DIR}, found ${count}: ${archives}"
fi

if [[ "$FAILURES" -gt 0 ]]; then
  dump
  echo "❌ ${FAILURES} check(s) failed"
  exit 1
fi
echo "🎉 end-to-end test passed"
