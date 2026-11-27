//go:build windows

package telemetry

import (
	"syscall"
	"unsafe"
)

type processMemoryCounters struct {
	cb                         uint32
	pageFaultCount             uint32
	peakWorkingSetSize         uintptr
	workingSetSize             uintptr
	quotaPeakPagedPoolUsage    uintptr
	quotaPagedPoolUsage        uintptr
	quotaPeakNonPagedPoolUsage uintptr
	quotaNonPagedPoolUsage     uintptr
	pagefileUsage              uintptr
	peakPagefileUsage          uintptr
}

var (
	modPsapi              = syscall.NewLazyDLL("psapi.dll")
	procGetProcessMemInfo = modPsapi.NewProc("GetProcessMemoryInfo")
	modKernel32           = syscall.NewLazyDLL("kernel32.dll")
	procGetCurrentProcess = modKernel32.NewProc("GetCurrentProcess")
)

func readProcessRSSBytes() uint64 {
	handle, _, _ := procGetCurrentProcess.Call()
	var pmc processMemoryCounters
	pmc.cb = uint32(unsafe.Sizeof(pmc))
	ret, _, _ := procGetProcessMemInfo.Call(
		handle,
		uintptr(unsafe.Pointer(&pmc)),
		uintptr(pmc.cb),
	)
	if ret == 0 {
		return 0
	}
	return uint64(pmc.workingSetSize)
}
