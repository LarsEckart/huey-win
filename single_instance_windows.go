package main

import (
	"errors"
	"fmt"
	"os"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32                   = windows.NewLazySystemDLL("user32.dll")
	allowSetForegroundWindow = user32.NewProc("AllowSetForegroundWindow")
	enumWindows              = user32.NewProc("EnumWindows")
	getWindowThreadProcessID = user32.NewProc("GetWindowThreadProcessId")
	isWindowVisible          = user32.NewProc("IsWindowVisible")
	isIconic                 = user32.NewProc("IsIconic")
	showWindow               = user32.NewProc("ShowWindow")
	setForegroundWindow      = user32.NewProc("SetForegroundWindow")
)

type singleInstance struct {
	mutex, activate, stop windows.Handle
	watcher               sync.WaitGroup
}

func acquireSingleInstance() (*singleInstance, bool, error) {
	return acquireNamedInstance(`Local\LarsEckart.HueyWin`)
}

func acquireNamedInstance(name string) (*singleInstance, bool, error) {
	s := &singleInstance{}
	// Create the auto-reset event first: a second launch can signal it even
	// before the first instance has created its window or started listening.
	var err error
	s.activate, err = windows.CreateEvent(nil, 0, 0, windows.StringToUTF16Ptr(name+".activate"))
	if err != nil && !errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		return nil, false, fmt.Errorf("create activation event: %w", err)
	}
	s.mutex, err = windows.CreateMutex(nil, false, windows.StringToUTF16Ptr(name+".mutex"))
	if err != nil && !errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		windows.CloseHandle(s.activate)
		return nil, false, fmt.Errorf("create instance mutex: %w", err)
	}
	primary := err == nil
	s.stop, err = windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		s.Close()
		return nil, false, fmt.Errorf("create shutdown event: %w", err)
	}
	return s, primary, nil
}

func (s *singleInstance) Activate() error {
	// The process launched by the shortcut has foreground permission. Transfer
	// that permission before waking the original instance (including during
	// startup, when it does not have a native window yet).
	allowSetForegroundWindow.Call(0xffffffff) // ASFW_ANY
	return windows.SetEvent(s.activate)
}

func (s *singleInstance) Listen(activate func()) {
	s.watcher.Add(1)
	go func() {
		defer s.watcher.Done()
		for {
			result, err := windows.WaitForMultipleObjects([]windows.Handle{s.stop, s.activate}, false, windows.INFINITE)
			if err != nil || result != windows.WAIT_OBJECT_0+1 {
				return
			}
			activate()
		}
	}()
}

func (s *singleInstance) Close() {
	if s.stop != 0 {
		windows.SetEvent(s.stop)
		s.watcher.Wait()
		windows.CloseHandle(s.stop)
	}
	if s.mutex != 0 {
		windows.CloseHandle(s.mutex)
	}
	if s.activate != 0 {
		windows.CloseHandle(s.activate)
	}
}

// Fyne's RequestFocus alone does not restore an iconified GLFW window.
func restoreWindow() {
	enumWindows.Call(restoreWindowCallback, 0)
}

// Windows callbacks cannot be freed, so allocate one for the process lifetime.
var restoreWindowCallback = syscall.NewCallback(func(hwnd, _ uintptr) uintptr {
	var windowPID uint32
	getWindowThreadProcessID.Call(hwnd, uintptr(unsafe.Pointer(&windowPID)))
	visible, _, _ := isWindowVisible.Call(hwnd)
	if windowPID != uint32(os.Getpid()) || visible == 0 {
		return 1
	}
	minimized, _, _ := isIconic.Call(hwnd)
	if minimized != 0 {
		showWindow.Call(hwnd, 9) // SW_RESTORE
	}
	setForegroundWindow.Call(hwnd)
	return 0
})
