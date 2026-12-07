//go:build debug
// +build debug

package debug

import (
	"bytes"
	"log"
	"strings"
	"testing"
)

func TestEnabledDebug(t *testing.T) {
	if !Enabled {
		t.Fatal("debug.Enabled = false in debug build, want true")
	}
	var buf bytes.Buffer
	origOut := log.Writer()
	log.SetOutput(&buf)
	defer log.SetOutput(origOut)

	Log("hello")
	Logf("value=%d", 42)
	got := buf.String()
	if !strings.Contains(got, "hello") || !strings.Contains(got, "value=42") {
		t.Fatalf("unexpected debug log output: %q", got)
	}
}
