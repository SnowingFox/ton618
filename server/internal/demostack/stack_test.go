package demostack

import "testing"

func TestLayerDescribe(t *testing.T) {
	tests := []struct {
		name  string
		layer string
		want  string
	}{
		{name: "named layer", layer: "api", want: "layer: api"},
		{name: "empty name", layer: "", want: "layer: "},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := New(tt.layer).Describe(); got != tt.want {
				t.Fatalf("New(%q).Describe() = %q, want %q", tt.layer, got, tt.want)
			}
		})
	}
}
