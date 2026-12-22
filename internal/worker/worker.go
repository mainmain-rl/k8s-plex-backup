package worker

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"k8s-plex-backup/internal/k8s"
	"k8s-plex-backup/internal/targz"

	"k8s.io/client-go/kubernetes"
)

// RunScaleDown scales down the StatefulSet and waits for the pod to be terminated.
// ctx: cancelled when the job receives SIGTERM/SIGINT
// kubernetesClient: Kubernetes clientset
// plexNamespace: Namespace of the StatefulSet
// plexStatefulsetName: Name of the StatefulSet
// replicas: Replica count to restore after the backup
// timeout: Timeout for waiting for the pod to be terminated
func RunScaleDown(ctx context.Context, kubernetesClient kubernetes.Interface, plexNamespace string, plexStatefulsetName string, replicas int32, timeout time.Duration, options k8s.GitOpsOptions) error {
	log.Printf("Starting scale down for StatefulSet %s/%s", plexNamespace, plexStatefulsetName)
	if err := k8s.ScaleDown(ctx, kubernetesClient, plexNamespace, plexStatefulsetName, replicas, options); err != nil {
		return fmt.Errorf("error when scaling down the StatefulSet: %w", err)
	}
	if err := k8s.WaitForStatefulSetReplicas(ctx, kubernetesClient, plexNamespace, plexStatefulsetName, 0, 2*time.Second, timeout); err != nil {
		return fmt.Errorf("timeout waiting for the StatefulSet to scale down: %w", err)
	}
	// ReadyReplicas == 0 does not mean the pod is gone: it is usually still
	// terminating and its process may keep writing to the volume. Wait for
	// the pod to be fully deleted before the backup can start safely.
	if err := k8s.WaitForStatefulSetPodTerminated(ctx, kubernetesClient, plexNamespace, plexStatefulsetName, 0, 2*time.Second, timeout); err != nil {
		return fmt.Errorf("timeout waiting for the StatefulSet pod to be terminated: %w", err)
	}
	log.Printf("StatefulSet %s/%s scaled down", plexNamespace, plexStatefulsetName)
	return nil
}

// RunScaleUp restores the StatefulSet to its original replica count and waits for the pod to become ready.
// ctx: should not be cancelled by the shutdown signal, so Plex is always restored
// kubernetesClient: Kubernetes clientset
// plexNamespace: Namespace of the StatefulSet
// plexStatefulsetName: Name of the StatefulSet
// replicas: Replica count read before the scale down. With 0 (Plex was already
// stopped), only the GitOps annotations are restored and Plex is left stopped.
// timeout: Overall timeout for the scale up, covering both the replicas and the pod readiness waits (SCALE_UP_TIMEOUT)
func RunScaleUp(ctx context.Context, kubernetesClient kubernetes.Interface, plexNamespace string, plexStatefulsetName string, replicas int32, timeout time.Duration, options k8s.GitOpsOptions) error {
	// A single deadline bounds the whole scale up, so SCALE_UP_TIMEOUT is
	// the maximum time spent waiting for Plex to come back.
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	log.Printf("Starting scale up for StatefulSet %s/%s", plexNamespace, plexStatefulsetName)
	if err := k8s.ScaleUp(ctx, kubernetesClient, plexNamespace, plexStatefulsetName, replicas, options); err != nil {
		return fmt.Errorf("error when scaling up the StatefulSet: %w", err)
	}
	if replicas == 0 {
		log.Printf("StatefulSet %s/%s was stopped before the backup, leaving it at 0 replicas", plexNamespace, plexStatefulsetName)
		return nil
	}
	if err := k8s.WaitForStatefulSetReplicas(ctx, kubernetesClient, plexNamespace, plexStatefulsetName, replicas, 2*time.Second, timeout); err != nil {
		return fmt.Errorf("timeout waiting for the StatefulSet to scale up: %w", err)
	}
	if err := k8s.WaitForStatefulSetPodReady(ctx, kubernetesClient, plexNamespace, plexStatefulsetName, 0, 2*time.Second, timeout); err != nil {
		return fmt.Errorf("timeout waiting for the StatefulSet pod to become ready: %w", err)
	}
	log.Printf("StatefulSet %s/%s resource scaled up and ready", plexNamespace, plexStatefulsetName)
	return nil
}

// RunBackup creates a tar.gz archive of the sourceDirectory and saves it to destinationArchive.
// The archive is aborted as soon as ctx is cancelled.
// Subdirectories listed in plexExcludedDirs (Cache, Codecs, Crash Reports)
// are left out of the archive since they're regenerable/transient data.
// plexNamespace: Namespace of the StatefulSet
// plexStatefulsetName: Name of the StatefulSet
// sourceDirectory: Directory to be archived
// destinationDirectory: Destination directory for the archive
func RunBackup(ctx context.Context, plexNamespace string, plexStatefulsetName string, sourceDirectory string, destinationDirectory string, plexExcludedDirs []string) error {
	plexBackupFileName := fmt.Sprintf("plex_backup_%s.tar.gz", time.Now().Format("20060102_150405"))
	log.Printf(
		"Starting backup %s for StafulSet %s/%s",
		plexBackupFileName, plexNamespace, plexStatefulsetName,
	)

	PathAndFullFileName := filepath.Join(destinationDirectory, plexBackupFileName)

	// A killed run leaves its incomplete archive behind. Remove it before the
	// backup, so that it can't fill the volume.
	leftovers, err := filepath.Glob(filepath.Join(destinationDirectory, "plex_backup_*.tar.gz"+targz.TempSuffix))
	if err != nil {
		return fmt.Errorf("error when looking for incomplete archives: %w", err)
	}
	for _, leftover := range leftovers {
		if err := os.Remove(leftover); err != nil {
			log.Printf("WARNING: could not remove incomplete archive %s: %v", leftover, err)
		}
	}

	skipped, err := targz.TarGzDirectory(ctx, sourceDirectory, PathAndFullFileName, plexExcludedDirs...)
	if err != nil {
		return fmt.Errorf("error when creating the archive: %w", err) //nolint:errcheck
	}
	if len(skipped) > 0 {
		log.Printf("WARNING: backup completed but %d file(s) were skipped due to permission errors:", len(skipped))
		for _, path := range skipped {
			log.Printf("  - %s", path)
		}
	}
	log.Printf("Backup completed: %s\n", PathAndFullFileName)
	return nil
}

// CleanupBackupsByAge deletes backup files in the destinationDirectory that are older than retentionDays.
// The most recent backup is always kept, whatever its age, so the cleanup can
// never leave the destination without any backup.
// destinationDirectory: Directory where backups are stored
// retentionDays: Number of days to retain backups (must be at least 1)
// Deletion failures are returned (joined) so the job fails visibly instead of
// letting the backup volume fill up. Files whose date can't be parsed are only
// logged and kept.
func CleanupBackupsByAge(destinationDirectory string, retentionDays int) error {
	log.Printf(
		"Starting cleaning backups by Age for retention %d", retentionDays,
	)
	if retentionDays < 1 {
		return fmt.Errorf("invalid retention of %d day(s): must be at least 1", retentionDays)
	}
	entries, err := os.ReadDir(destinationDirectory)
	if err != nil {
		return fmt.Errorf("failed to read backup directory: %w", err) //nolint:errcheck
	}

	// Calculate the cutoff date (e.g., 14 days ago)
	cutoffTime := time.Now().AddDate(0, 0, -retentionDays)

	// Define the time format that matches your filename
	timeFormat := "20060102_150405"

	type backup struct {
		name string
		time time.Time
	}
	var backups []backup
	var newest time.Time

	var deleteErrs []error

	for _, entry := range entries {
		fileName := entry.Name()

		// 1. Only process files that match your backup naming pattern
		if !entry.IsDir() && strings.HasPrefix(fileName, "plex_backup_") && strings.HasSuffix(fileName, ".tar.gz") {

			// 2. Extract the date string from the filename
			// Removes "plex_backup_" and ".tar.gz" to leave just "20231025_150405"
			dateStr := strings.TrimPrefix(fileName, "plex_backup_")
			dateStr = strings.TrimSuffix(dateStr, ".tar.gz")

			// 3. Parse the extracted string back into a Go time object.
			// RunBackup names files with the local time, so they must be
			// parsed in the same location (time.Parse would assume UTC and
			// shift the age by the UTC offset when TZ is set).
			fileTime, err := time.ParseInLocation(timeFormat, dateStr, time.Local)
			if err != nil {
				log.Printf("Warning: could not parse date from filename %s: %v\n", fileName, err)
				continue
			}

			backups = append(backups, backup{name: fileName, time: fileTime})
			if fileTime.After(newest) {
				newest = fileTime
			}
		}
	}

	for _, b := range backups {
		// 4. Never delete the most recent backup.
		if b.time.Equal(newest) {
			continue
		}
		// 5. Compare the file's time to your cutoff time
		if b.time.Before(cutoffTime) {
			fileToDelete := filepath.Join(destinationDirectory, b.name)

			err := os.Remove(fileToDelete)
			if err != nil {
				log.Printf("Error deleting old backup %s: %v\n", fileToDelete, err)
				deleteErrs = append(deleteErrs, fmt.Errorf("failed to delete old backup %s: %w", fileToDelete, err))
			} else {
				log.Printf("Deleted old backup: %s (Age: older than %d days)\n", fileToDelete, retentionDays)
			}
		}
	}

	if len(deleteErrs) > 0 {
		return errors.Join(deleteErrs...)
	}

	log.Printf(
		"Cleaning backups by Age done",
	)
	return nil
}
