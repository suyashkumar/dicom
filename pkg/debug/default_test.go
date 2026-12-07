//go:build !debug
// +build !debug

package debug

import "testing"

func TestEnabledDefault(t *testing.T) {
	if Enabled {
		t.Fatal("debug.Enabled = true in !debug build, want false")
	}
	Log("noop")
	Logf("noop %d", 1)
}
