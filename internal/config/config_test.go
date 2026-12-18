package config

import "testing"

func TestValidateRetentionDays(t *testing.T) {
	tests := []struct {
		days    int
		wantErr bool
	}{
		{days: -1, wantErr: true},
		{days: 0, wantErr: true},
		{days: 1, wantErr: false},
		{days: 14, wantErr: false},
	}
	for _, tt := range tests {
		err := validateRetentionDays(tt.days)
		if (err != nil) != tt.wantErr {
			t.Errorf("validateRetentionDays(%d) error = %v, wantErr %v", tt.days, err, tt.wantErr)
		}
	}
}
