//go:build debug
// +build debug

package debug

import "log"

// Enabled reports whether debug logging is enabled via the "debug" build tag.
const Enabled = true

// Log only logs when the debug build flag is present.
func Log(data string) {
	log.Println(data)
}

// Logf only logs with a formatted string when the debug build flag is present.
func Logf(format string, args ...any) {
	log.Printf(format, args...)
}
