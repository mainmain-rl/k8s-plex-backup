package main

import (
	"context"
	"fmt"
	"log"
	"os"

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

func run() error {
	config, err := config.LoadConfig()
	if err != nil {
		log.Fatalf("Error when loading configuration: %s", err)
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

	// Remember the replica count so that it is restored as is after the
	// backup (and Plex is not started if it was intentionally stopped).
	originalReplicas, err := k8s.GetReplicas(context.Background(), config.KubernetesClient, config.Namespace, config.StatefulSetName)
	if err != nil {
		return fmt.Errorf("Error when reading the StatefulSet : %w", err) //nolint:all
	}
	log.Printf("StatefulSet %s/%s has %d replica(s) before the backup", config.Namespace, config.StatefulSetName, originalReplicas)

	defer func() {
		if err := worker.RunScaleUp(
			config.KubernetesClient,
			config.Namespace,
			config.StatefulSetName,
			originalReplicas,
			config.ScaleUpTimeout,
			k8s.GitOpsOptions{FluxCD: config.FluxCDOption, ArgoCD: config.ArgoCDOption},
		); err != nil {
			log.Printf("Error during scale-up : %s", err)
		}
	}()

	if err := worker.RunScaleDown(
		config.KubernetesClient,
		config.Namespace,
		config.StatefulSetName,
		config.ScaleDownTimeout,
		k8s.GitOpsOptions{FluxCD: config.FluxCDOption, ArgoCD: config.ArgoCDOption},
	); err != nil {
		return fmt.Errorf("Error during scale-down : %w", err) //nolint:all
	}

	if err := worker.RunBackup(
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
