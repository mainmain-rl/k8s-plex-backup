package k8s

import (
	"fmt"
	"os"
	"path/filepath"

	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	"k8s.io/client-go/util/homedir"
)

// Build the Kubernetes ClientSet.
// If the Environment variable 'KUBERNETES_SERVICE_HOST' is found, it's mean that the system is in a Kubernetes Cluster as pod.
// If not, load the kubeconfig file
func BuildClientset() (*kubernetes.Clientset, error) {
	_, isInCluster := os.LookupEnv("KUBERNETES_SERVICE_HOST")

	if isInCluster {
		config, err := rest.InClusterConfig()
		if err != nil {
			return nil, fmt.Errorf("Error when loading in-cluster config: %w", err) //nolint:all
		}
		return kubernetes.NewForConfig(config)
	} else {
		var kubeconfig string
		if home := homedir.HomeDir(); home != "" {
			kubeconfig = filepath.Join(home, ".kube", "config")
		}
		// Check if KUBECONFIG environment variable is set
		if kubeconfigEnv := os.Getenv("KUBECONFIG"); kubeconfigEnv != "" {
			kubeconfig = kubeconfigEnv
		}
		config, err := clientcmd.BuildConfigFromFlags("", kubeconfig)
		if err != nil {
			return nil, fmt.Errorf("Error when reading kubeconfig: %w", err) //nolint:all
		}
		return kubernetes.NewForConfig(config)
	}
}
