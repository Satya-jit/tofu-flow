//go:build !windows

package flow

import "os"

// enableVirtualTerminal is a no-op outside Windows: Linux and macOS
// terminals process ANSI escapes natively.
func enableVirtualTerminal(_ *os.File) {}
