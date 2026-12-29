//go:build windows

package flow

import (
	"os"
	"sync"
	"syscall"
	"unsafe"
)

// enableVirtualTerminal turns on ANSI escape processing for the Windows
// console (PowerShell / cmd.exe on Windows 10+). Windows Terminal has it
// on already; the legacy console host needs this opt-in, otherwise the
// colour codes would print as literal text.
var vtOnce sync.Once

func enableVirtualTerminal(f *os.File) {
	vtOnce.Do(func() {
		const enableVirtualTerminalProcessing = 0x0004
		kernel32 := syscall.NewLazyDLL("kernel32.dll")
		getMode := kernel32.NewProc("GetConsoleMode")
		setMode := kernel32.NewProc("SetConsoleMode")
		var mode uint32
		handle := f.Fd()
		if r, _, _ := getMode.Call(handle, uintptr(unsafe.Pointer(&mode))); r == 0 {
			return
		}
		setMode.Call(handle, uintptr(mode|enableVirtualTerminalProcessing))
	})
}
