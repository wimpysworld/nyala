//go:build linux

package engine

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAudioAvailableLinux(t *testing.T) {
	cases := []struct {
		name   string
		xdg    bool
		socket string
		want   bool
	}{
		{name: "no XDG_RUNTIME_DIR"},
		{name: "pulse socket", xdg: true, socket: filepath.Join("pulse", "native"), want: true},
		{name: "pipewire socket", xdg: true, socket: "pipewire-0", want: true},
		{name: "no sink", xdg: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("PULSE_SERVER", "")
			var xdg string
			if tc.xdg {
				xdg = t.TempDir()
				if tc.socket != "" {
					path := filepath.Join(xdg, tc.socket)
					if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
						t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
					}
					if err := os.WriteFile(path, nil, 0o600); err != nil {
						t.Fatalf("write %s: %v", tc.socket, err)
					}
				}
			}
			t.Setenv("XDG_RUNTIME_DIR", xdg)
			if got := audioAvailable(); got != tc.want {
				t.Errorf("audioAvailable() = %v, want %v", got, tc.want)
			}
		})
	}
}
