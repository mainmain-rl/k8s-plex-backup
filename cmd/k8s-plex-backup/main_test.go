package main

import (
	"errors"
	"testing"
)

func TestRestoreAfter(t *testing.T) {
	backupErr := errors.New("backup failed")
	scaleUpErr := errors.New("scale-up failed")

	tests := []struct {
		name       string
		initial    error
		scaleUp    error
		wantNil    bool
		wantErrors []error
	}{
		{name: "both succeed", wantNil: true},
		{name: "scale-up fails after successful backup", scaleUp: scaleUpErr, wantErrors: []error{scaleUpErr}},
		{name: "backup fails, scale-up succeeds", initial: backupErr, wantErrors: []error{backupErr}},
		{name: "both fail", initial: backupErr, scaleUp: scaleUpErr, wantErrors: []error{backupErr, scaleUpErr}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.initial
			called := false
			restoreAfter(&err, func() error {
				called = true
				return tt.scaleUp
			})
			if !called {
				t.Fatal("scale-up function was not called")
			}
			if tt.wantNil {
				if err != nil {
					t.Fatalf("expected nil error, got %v", err)
				}
				return
			}
			for _, want := range tt.wantErrors {
				if !errors.Is(err, want) {
					t.Errorf("expected error to wrap %q, got %v", want, err)
				}
			}
		})
	}
}
