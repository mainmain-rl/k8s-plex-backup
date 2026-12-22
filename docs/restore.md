# Restoring a backup

This guide restores a `plex_backup_YYYYMMDD_HHMMSS.tar.gz` archive into the Plex data volume. The examples use the names from [`manifest/cronjob.yaml`](../manifest/cronjob.yaml): namespace `plex`, StatefulSet `plex-plex-media-server`, data on `/data`, backups on `/backup`. Adapt them to your setup.

## How archives are laid out

The archive root is the **last element of `SOURCE_DIRECTORY`**. With `SOURCE_DIRECTORY=/data`, entries look like:

```text
data/
data/Library/Application Support/Plex Media Server/Preferences.xml
...
```

So you extract with `--strip-components=1` into the root of the Plex data volume. The directories listed in `PLEX_EXCLUDED_DIRS` (by default `Cache`, `Codecs`, `Crash Reports`) are not in the archive: Plex recreates them on start.

## 1. Pause GitOps reconciliation (if any)

If Flux or Argo CD manages Plex, pause it first so it does not scale Plex back up during the restore:

```bash
# Flux
kubectl -n plex annotate statefulset plex-plex-media-server kustomize.toolkit.fluxcd.io/reconcile=disabled --overwrite
# Argo CD
kubectl -n plex annotate statefulset plex-plex-media-server argocd.argoproj.io/skip-reconcile=true --overwrite
```

Also suspend the backup CronJob so it does not run in the middle of the restore:

```bash
kubectl -n plex patch cronjob kube-plex-backup -p '{"spec":{"suspend":true}}'
```

## 2. Stop Plex

```bash
kubectl -n plex scale statefulset plex-plex-media-server --replicas=0
kubectl -n plex wait --for=delete pod/plex-plex-media-server-0 --timeout=5m
```

## 3. Start a restore pod

The pod mounts the Plex data volume (read-write) and the backup volume (read-only). Use the same volume definitions as your CronJob or Plex StatefulSet; with a PVC, replace the `nfs` blocks by `persistentVolumeClaim: {claimName: <name>}`.

```yaml
apiVersion: v1
kind: Pod
metadata:
  name: plex-restore
  namespace: plex
spec:
  restartPolicy: Never
  securityContext:
    runAsUser: 0   # same UID as the Plex container, or root to restore ownership
    runAsGroup: 0
  containers:
    - name: restore
      image: busybox:1.37
      command: ["sleep", "infinity"]
      volumeMounts:
        - name: plex-data
          mountPath: /data
        - name: plex-backup
          mountPath: /backup
          readOnly: true
  volumes:
    - name: plex-data
      nfs:
        server: "x.x.x.x"
        path: "/path/to/plex/data"
    - name: plex-backup
      nfs:
        server: "x.x.x.x"
        path: "/path/to/plex/backup"
```

```bash
kubectl apply -f plex-restore.yaml
kubectl -n plex wait --for=condition=Ready pod/plex-restore --timeout=2m
```

## 4. Restore the data

Pick the archive, check it is readable, then replace the current data:

```bash
kubectl -n plex exec -it plex-restore -- sh

ls -lh /backup/                                   # pick an archive
ARCHIVE=/backup/plex_backup_20240101_030000.tar.gz
gzip -t "$ARCHIVE" && echo "archive OK"           # integrity check

# Keep the current data aside until Plex is confirmed working
mkdir -p /data/.before-restore
find /data -mindepth 1 -maxdepth 1 ! -name .before-restore -exec mv {} /data/.before-restore/ \;

tar -xzf "$ARCHIVE" -C /data --strip-components=1
ls /data
exit
```

`tar` running as root restores the original owners and permissions stored in the archive. If you ran the pod as another user, fix ownership to the Plex UID/GID, for example `chown -R 1000:1000 /data`.

## 5. Start Plex and check

```bash
kubectl -n plex delete pod plex-restore
kubectl -n plex scale statefulset plex-plex-media-server --replicas=1
kubectl -n plex wait --for=condition=Ready pod/plex-plex-media-server-0 --timeout=10m
```

Open Plex and check that your libraries, watch history and settings are back.

## 6. Clean up

Once Plex works, remove the old data kept aside (from a temporary pod as above, `rm -rf /data/.before-restore`), resume the CronJob and GitOps reconciliation:

```bash
kubectl -n plex patch cronjob kube-plex-backup -p '{"spec":{"suspend":false}}'
kubectl -n plex annotate statefulset plex-plex-media-server kustomize.toolkit.fluxcd.io/reconcile-   # Flux
kubectl -n plex annotate statefulset plex-plex-media-server argocd.argoproj.io/skip-reconcile-       # Argo CD
```

If something went wrong, stop Plex again (step 2), start the restore pod (step 3), then remove the restored files and put the old data back:

```bash
# Do nothing if there is no old data to go back to
[ -d /data/.before-restore ] && \
  find /data -mindepth 1 -maxdepth 1 ! -name .before-restore -exec rm -rf {} \; && \
  find /data/.before-restore -mindepth 1 -maxdepth 1 -exec mv {} /data/ \; && \
  rmdir /data/.before-restore
```
