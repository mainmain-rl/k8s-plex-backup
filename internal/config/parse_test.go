package config

import (
	"strings"
	"testing"
)

func TestGetIntOrDefault(t *testing.T) {
	tests := []struct {
		value   string
		want    int
		wantErr bool
	}{
		{value: "", want: 14},
		{value: "7", want: 7},
		{value: " 30 ", want: 30},
		{value: "14abc", wantErr: true},
		{value: "abc", wantErr: true},
		{value: "1.5", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.value, func(t *testing.T) {
			t.Setenv("TEST_INT", tt.value)
			got, err := getIntOrDefault("TEST_INT", 14)
			if (err != nil) != tt.wantErr {
				t.Fatalf("error = %v, wantErr %v", err, tt.wantErr)
			}
			if !tt.wantErr && got != tt.want {
				t.Errorf("got %d, want %d", got, tt.want)
			}
		})
	}
}

func TestLoadConfig_ReportsMissingVariableBeforeKubeconfig(t *testing.T) {
	// No cluster and no kubeconfig: the missing variable must still be the
	// reported error, not a kubeconfig one.
	t.Setenv("KUBERNETES_SERVICE_HOST", "")
	t.Setenv("KUBECONFIG", "/does/not/exist")
	t.Setenv("SOURCE_DIRECTORY", "")

	_, err := LoadConfig()
	if err == nil || !strings.Contains(err.Error(), "SOURCE_DIRECTORY") {
		t.Fatalf("expected an error about SOURCE_DIRECTORY, got %v", err)
	}
}
