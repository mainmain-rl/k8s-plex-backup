package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"

	"k8s-plex-backup/internal/config"
	"k8s-plex-backup/internal/k8s"
	"k8s-plex-backup/internal/worker"
)

// Version is set at build time (-ldflags "-X main.Version=1.2.3").
var Version = "dev"

func main() {
	if err := run(); err != nil {
		log.Printf("CronJob has failed: %s", err)
		os.Exit(1)
	}

	log.Printf(
		"k8s-plex-backup job is done",
	)
}

func run() (err error) {
	config, err := config.LoadConfig()
	if err != nil {
		return fmt.Errorf("Error when loading configuration : %w", err) //nolint:all
	}
	log.Printf("Starting k8s-plex-backup version %s", Version)

	log.Printf(
		"Configuration:\nNamespace=%s\nStatefulSetName=%s\nSourceDirectory=%s\nDestinationDirectory=%s\nScaleDownTimeout=%s\nScaleUpTimeout=%s\nRetentionDays=%d\nFluxCDOption=%t\nArgoCDOption=%t",
		config.Namespace,
		config.StatefulSetName,
		config.SourceDirectory,
		config.DestinationDirectory,
		config.ScaleDownTimeout,
		config.ScaleUpTimeout,
		config.RetentionDays,
		config.FluxCDOption,
		config.ArgoCDOption,
	)

	// ctx is cancelled on SIGTERM (Job deleted, node drained, deadline
	// reached) or SIGINT. Catching the signal keeps the process alive long
	// enough for the deferred scale-up to run.
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	// Remember the replica count so that it is restored as is after the
	// backup (and Plex is not started if it was intentionally stopped).
	originalReplicas, err := k8s.GetReplicas(ctx, config.KubernetesClient, config.Namespace, config.StatefulSetName)
	if err != nil {
		return fmt.Errorf("Error when reading the StatefulSet : %w", err) //nolint:all
	}
	log.Printf("StatefulSet %s/%s has %d replica(s) before the backup", config.Namespace, config.StatefulSetName, originalReplicas)
	// Remember the GitOps annotations the user may have set before the
	// backup, so that scale-up restores them instead of removing them.
	gitOpsOptions, err := k8s.CaptureGitOpsAnnotations(
		ctx,
		config.KubernetesClient,
		config.Namespace,
		config.StatefulSetName,
		k8s.GitOpsOptions{FluxCD: config.FluxCDOption, ArgoCD: config.ArgoCDOption},
	)
	if err != nil {
		return fmt.Errorf("Error when reading the StatefulSet annotations : %w", err) //nolint:all
	}

	// The scale-up must run even after a shutdown signal, so it gets a
	// context that is not cancelled with ctx. Its waits are still bounded
	// by ScaleUpTimeout.
	defer restoreAfter(&err, func() error {
		return worker.RunScaleUp(
			context.WithoutCancel(ctx),
			config.KubernetesClient,
			config.Namespace,
			config.StatefulSetName,
			originalReplicas,
			config.ScaleUpTimeout,
			gitOpsOptions,
		)
	})

	if err := worker.RunScaleDown(
		ctx,
		config.KubernetesClient,
		config.Namespace,
		config.StatefulSetName,
		originalReplicas,
		config.ScaleDownTimeout,
		gitOpsOptions,
	); err != nil {
		return fmt.Errorf("Error during scale-down : %w", err) //nolint:all
	}

	if err := worker.RunBackup(
		ctx,
		config.Namespace,
		config.StatefulSetName,
		config.SourceDirectory,
		config.DestinationDirectory,
		config.PlexExcludedDirs,
	); err != nil {
		return fmt.Errorf("Error during backup : %w", err) //nolint:all
	}

	if err := worker.CleanupBackupsByAge(config.DestinationDirectory, config.RetentionDays); err != nil {
		return fmt.Errorf("Error during backup cleanup : %w", err) //nolint:all
	}

	return nil
}

// restoreAfter runs scaleUp and joins its error into *err, so that a failed
// scale-up always makes the job fail (Plex would otherwise stay down while
// the CronJob reports success), without hiding an earlier backup error.
func restoreAfter(err *error, scaleUp func() error) {
	if scaleUpErr := scaleUp(); scaleUpErr != nil {
		log.Printf("Error during scale-up : %s", scaleUpErr)
		*err = errors.Join(*err, fmt.Errorf("error during scale-up: %w", scaleUpErr))
	}
}
