//go:build windows

package index

import (
	"runtime"
	"syscall"
)

var (
	kernel32DLL          = syscall.NewLazyDLL("kernel32.dll")
	procGetCurrentThread = kernel32DLL.NewProc("GetCurrentThread")
	procSetThreadPrio    = kernel32DLL.NewProc("SetThreadPriority")
)

const (
	threadPriorityNormal = 0
	threadPriorityLowest = ^uintptr(1) // -2 (THREAD_PRIORITY_LOWEST)
)

// withLowPriorityThread pins the goroutine to an OS thread and lowers its Windows
// scheduling priority so background embedding math never starves DWM or UI threads.
func withLowPriorityThread(fn func()) {
	runtime.LockOSThread()
	hThread, _, _ := procGetCurrentThread.Call()
	_, _, _ = procSetThreadPrio.Call(hThread, threadPriorityLowest)
	defer func() {
		_, _, _ = procSetThreadPrio.Call(hThread, uintptr(threadPriorityNormal))
		runtime.UnlockOSThread()
	}()
	fn()
}
