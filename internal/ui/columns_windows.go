package ui

import (
	"os"
	"syscall"
	"unsafe"
)

var consoleInfo = syscall.NewLazyDLL("kernel32.dll").NewProc("GetConsoleScreenBufferInfo")

func terminalColumns(f *os.File) int {
	// CONSOLE_SCREEN_BUFFER_INFO uses 16-bit coordinates. Use the visible
	// window, which may be narrower than the backing screen buffer.
	var info struct {
		size, cursor             [2]int16
		attributes               uint16
		left, top, right, bottom int16
		maxSize                  [2]int16
	}
	ok, _, _ := consoleInfo.Call(f.Fd(), uintptr(unsafe.Pointer(&info)))
	if ok == 0 {
		return 0
	}
	return int(info.right) - int(info.left) + 1
}
