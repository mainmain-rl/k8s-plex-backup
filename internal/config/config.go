package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"k8s-plex-backup/internal/k8s"

	"k8s.io/client-go/kubernetes"
)

// Config holds the configuration for the backup process.
type Config struct {
	Namespace            string
	StatefulSetName      string
	SourceDirectory      string
	DestinationDirectory string
	ScaleDownTimeout     time.Duration
	ScaleUpTimeout       time.Duration
	KubernetesClient     kubernetes.Interface
	RetentionDays        int
	PlexExcludedDirs     []string
	FluxCDOption         bool
	ArgoCDOption         bool
}

// LoadConfig loads the configuration from environment variables and returns a Config struct.
func LoadConfig() (Config, error) {
	cfg := Config{}
	var err error

	cfg.ScaleDownTimeout, err = getDurationOrDefault("SCALE_DOWN_TIMEOUT", 5*time.Minute)
	if err != nil {
		return cfg, err
	}

	cfg.ScaleUpTimeout, err = getDurationOrDefault("SCALE_UP_TIMEOUT", 10*time.Minute)
	if err != nil {
		return cfg, err
	}

	cfg.RetentionDays, err = getIntOrDefault("RETENTION_DAYS", 14)
	if err != nil {
		return cfg, err
	}
	if err := validateRetentionDays(cfg.RetentionDays); err != nil {
		return cfg, err
	}

	if cfg.SourceDirectory, err = requireEnv("SOURCE_DIRECTORY"); err != nil {
		return cfg, err
	}

	if cfg.DestinationDirectory, err = requireEnv("DESTINATION_DIRECTORY"); err != nil {
		return cfg, err
	}

	if cfg.Namespace, err = requireEnv("PLEX_NAMESPACE"); err != nil {
		return cfg, err
	}

	if cfg.StatefulSetName, err = requireEnv("PLEX_STATEFULSET_NAME"); err != nil {
		return cfg, err
	}

	cfg.PlexExcludedDirs, err = getListItemOrDefault("PLEX_EXCLUDED_DIRS", []string{"Cache", "Codecs", "Crash Reports"})
	if err != nil {
		return cfg, err
	}

	cfg.FluxCDOption, err = getBoolOrDefault("FLUXCD_OPTION", false)
	if err != nil {
		return cfg, err
	}

	cfg.ArgoCDOption, err = getBoolOrDefault("ARGOCD_OPTION", false)
	if err != nil {
		return cfg, err
	}

	// Build the client last, so that an invalid or missing variable is
	// reported as such rather than hidden behind a kubeconfig error.
	cfg.KubernetesClient, err = k8s.BuildClientset()
	if err != nil {
		return cfg, err
	}

	return cfg, nil
}

// validateRetentionDays rejects values that would delete every backup,
// including the one that was just created.
func validateRetentionDays(days int) error {
	if days < 1 {
		return fmt.Errorf("invalid RETENTION_DAYS %d: must be at least 1", days)
	}
	return nil
}

func getBoolOrDefault(key string, def bool) (bool, error) {
	v := os.Getenv(key)
	if v == "" {
		return def, nil
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		return false, fmt.Errorf("invalid boolean for %s: %w", key, err)
	}
	return b, nil
}

// requireEnv retrieves the value of an environment variable and returns an error if it is not set.
// key: The name of the environment variable to retrieve.
// Returns the value of the environment variable or an error if it is not set.
func requireEnv(key string) (string, error) {
	v := os.Getenv(key)
	if v == "" {
		return "", fmt.Errorf("required environment variable %s is not set", key)
	}
	return v, nil
}

// getDurationOrDefault retrieves a duration from an environment variable, or returns a default value if the variable is not set.
// It returns an error if the value is set but cannot be parsed as a duration.
// key: The name of the environment variable to retrieve.
// def: The default duration to return if the environment variable is not set.
// Returns the parsed duration or the default value, and an error if parsing fails.
func getDurationOrDefault(key string, def time.Duration) (time.Duration, error) {
	v := os.Getenv(key)
	if v == "" {
		return def, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return 0, fmt.Errorf("invalid duration for %s: %w", key, err)
	}
	return d, nil
}

// getIntOrDefault retrieves an integer from an environment variable, or returns a default value if the variable is not set.
// It returns an error if the value is set but cannot be parsed as an integer.
// key: The name of the environment variable to retrieve.
// def: The default integer to return if the environment variable is not set.
// Returns the parsed integer or the default value, and an error if parsing fails.
func getIntOrDefault(key string, def int) (int, error) {
	v := os.Getenv(key)
	if v == "" {
		return def, nil
	}
	// strconv.Atoi rejects trailing garbage such as "14abc", which
	// fmt.Sscanf would silently accept as 14.
	i, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil {
		return 0, fmt.Errorf("invalid integer for %s: %w", key, err)
	}
	return i, nil
}

// getListItemOrDefault retrieves a list of strings from an environment variable, or returns a default list if the variable is not set.
// The environment variable should contain a comma-separated list of values.
// Spaces around each item are trimmed and empty items are dropped, so
// "Cache, Codecs ,,Crash Reports" gives ["Cache", "Codecs", "Crash Reports"].
// key: The name of the environment variable to retrieve.
// def: The default list of strings to return if the environment variable is not set.
// Returns the parsed list of strings or the default list, and an error if parsing fails.
func getListItemOrDefault(key string, def []string) ([]string, error) {
	v := os.Getenv(key)
	if v == "" {
		return def, nil
	}
	var items []string
	for _, item := range strings.Split(v, ",") {
		if item = strings.TrimSpace(item); item != "" {
			items = append(items, item)
		}
	}
	if len(items) == 0 {
		return nil, fmt.Errorf("invalid list for %s: no item found in %q", key, v)
	}
	return items, nil
}
