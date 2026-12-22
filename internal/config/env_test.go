package config

import (
	"reflect"
	"testing"
)

func TestGetListItemOrDefault(t *testing.T) {
	def := []string{"Cache", "Codecs", "Crash Reports"}

	tests := []struct {
		name    string
		value   string
		want    []string
		wantErr bool
	}{
		{name: "unset uses default", value: "", want: def},
		{name: "simple list", value: "Cache,Codecs", want: []string{"Cache", "Codecs"}},
		{name: "spaces are trimmed", value: "Cache, Codecs , Crash Reports", want: []string{"Cache", "Codecs", "Crash Reports"}},
		{name: "empty items are dropped", value: "Cache,,Codecs,", want: []string{"Cache", "Codecs"}},
		{name: "only separators is an error", value: " , ,", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("TEST_LIST", tt.value)
			got, err := getListItemOrDefault("TEST_LIST", def)
			if (err != nil) != tt.wantErr {
				t.Fatalf("error = %v, wantErr %v", err, tt.wantErr)
			}
			if !tt.wantErr && !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}
