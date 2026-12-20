package buildinfo_test

import (
	"testing"

	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/buildinfo"
)

func TestResolveVersion(t *testing.T) {
	tests := []struct {
		name        string
		mainVersion string
		fallback    string
		want        string
	}{
		{
			name:        "strips v prefix",
			mainVersion: "v0.2.0",
			fallback:    "0.1.0",
			want:        "0.2.0",
		},
		{
			name:        "keeps version without prefix",
			mainVersion: "0.2.0",
			fallback:    "0.1.0",
			want:        "0.2.0",
		},
		{
			name:        "strips v prefix from pseudo-version",
			mainVersion: "v0.0.0-20261220120000-abcdef123456",
			fallback:    "0.1.0",
			want:        "0.0.0-20261220120000-abcdef123456",
		},
		{
			name:        "falls back when empty",
			mainVersion: "",
			fallback:    "0.1.0",
			want:        "0.1.0",
		},
		{
			name:        "falls back for devel",
			mainVersion: "(devel)",
			fallback:    "0.1.0",
			want:        "0.1.0",
		},
		{
			name:        "falls back when only v prefix",
			mainVersion: "v",
			fallback:    "0.1.0",
			want:        "0.1.0",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := buildinfo.ResolveVersion(tt.mainVersion, tt.fallback); got != tt.want {
				t.Errorf("ResolveVersion(%q, %q) = %q, want %q", tt.mainVersion, tt.fallback, got, tt.want)
			}
		})
	}
}
