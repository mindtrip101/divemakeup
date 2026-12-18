//go:build windows

package takeover

import (
	"context"
	"fmt"
	"runtime"
	"structs"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/web-casa/divemakeup/internal/domain"
)

const (
	whKeyboardLL = 13
	whMouseLL    = 14

	wmKeyDown     = 0x0100
	wmKeyUp       = 0x0101
	wmSysKeyDown  = 0x0104
	wmSysKeyUp    = 0x0105
	wmMouseMove   = 0x0200
	wmLButtonDown = 0x0201
	wmRButtonDown = 0x0204
	wmMButtonDown = 0x0207
	wmMouseWheel  = 0x020A
	wmTimer       = 0x0113
	wmQuit        = 0x0012
	pmNoRemove    = 0x0000

	vkEscape = 0x1B

	// If a single low-level hook callback exceeds 25ms, Windows LowLevelHooksTimeout silent removal
	// becomes a live hazard -> latch fail-closed fault immediately.
	maxSafeHookCallbackDur = 25 * time.Millisecond
)

var (
	modUser32               = windows.NewLazySystemDLL("user32.dll")
	procSetWindowsHookExW   = modUser32.NewProc("SetWindowsHookExW")
	procUnhookWindowsHookEx = modUser32.NewProc("UnhookWindowsHookEx")
	procCallNextHookEx      = modUser32.NewProc("CallNextHookEx")
	procPeekMessageW        = modUser32.NewProc("PeekMessageW")
	procGetMessageW         = modUser32.NewProc("GetMessageW")
	procPostThreadMessageW  = modUser32.NewProc("PostThreadMessageW")
	procSetTimer            = modUser32.NewProc("SetTimer")
	procKillTimer           = modUser32.NewProc("KillTimer")
)

type kbdLLHookStruct struct {
	_         structs.HostLayout
	VKCode    uint32
	ScanCode  uint32
	Flags     uint32
	Time      uint32
	ExtraInfo uintptr
}

type msLLPoint struct {
	_ structs.HostLayout
	X int32
	Y int32
}

type msLLHookStruct struct {
	_         structs.HostLayout
	Pt        msLLPoint
	MouseData uint32
	Flags     uint32
	Time      uint32
	ExtraInfo uintptr
}

type winMsg struct {
	_       structs.HostLayout
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      msLLPoint
	Private uint32 // Explicit Win32 MSG.lPrivate trailing field on 64-bit Windows
}

// Compile-time 64-bit Windows WH_LL/MSG ABI size & offset assertions across windows/amd64 & windows/arm64.
var (
	_ [24 - unsafe.Sizeof(kbdLLHookStruct{})]byte
	_ [unsafe.Sizeof(kbdLLHookStruct{}) - 24]byte
	_ [16 - unsafe.Offsetof(kbdLLHookStruct{}.ExtraInfo)]byte
	_ [unsafe.Offsetof(kbdLLHookStruct{}.ExtraInfo) - 16]byte

	_ [32 - unsafe.Sizeof(msLLHookStruct{})]byte
	_ [unsafe.Sizeof(msLLHookStruct{}) - 32]byte
	_ [24 - unsafe.Offsetof(msLLHookStruct{}.ExtraInfo)]byte
	_ [unsafe.Offsetof(msLLHookStruct{}.ExtraInfo) - 24]byte

	_ [48 - unsafe.Sizeof(winMsg{})]byte
	_ [unsafe.Sizeof(winMsg{}) - 48]byte
	_ [16 - unsafe.Offsetof(winMsg{}.WParam)]byte
	_ [unsafe.Offsetof(winMsg{}.WParam) - 16]byte
	_ [24 - unsafe.Offsetof(winMsg{}.LParam)]byte
	_ [unsafe.Offsetof(winMsg{}.LParam) - 24]byte
	_ [36 - unsafe.Offsetof(winMsg{}.Pt)]byte
	_ [unsafe.Offsetof(winMsg{}.Pt) - 36]byte
)

// Package-level static low-level hook callbacks (permanently consume exactly 2 Win32 callback slots
// regardless of how many Watcher instances are started/stopped over process lifetime).
type winHookState struct {
	emit   func(rawInputEvent)
	report func(monitorStatus)
}

var (
	winHookRegMu   sync.RWMutex
	winHookByTID   = make(map[uint32]*winHookState)
	winKbdHookProc = syscall.NewCallback(winKbdHookThunk)
	winMsHookProc  = syscall.NewCallback(winMouseHookThunk)
)

func winKbdHookThunk(nCode int32, wParam uintptr, lParam uintptr) uintptr {
	start := time.Now()
	if nCode >= 0 && lParam != 0 {
		tid := windows.GetCurrentThreadId()
		winHookRegMu.RLock()
		st := winHookByTID[tid]
		winHookRegMu.RUnlock()
		if st != nil {
			kb := (*kbdLLHookStruct)(unsafe.Pointer(lParam))
			switch wParam {
			case wmKeyDown, wmSysKeyDown:
				if kb.VKCode == vkEscape {
					st.emit(rawInputEvent{kind: rawEscapeDown, sourceTag: uint64(kb.ExtraInfo), detail: "windows Esc key"})
				} else {
					st.emit(rawInputEvent{kind: rawKeyDown, sourceTag: uint64(kb.ExtraInfo), detail: "windows physical key"})
				}
			case wmKeyUp, wmSysKeyUp:
				if kb.VKCode == vkEscape {
					st.emit(rawInputEvent{kind: rawEscapeUp})
				}
			}
			if time.Since(start) > maxSafeHookCallbackDur {
				st.report(monitorStatus{FaultReason: "windows keyboard hook latency exceeded safe threshold"})
			}
		}
	}
	ret, _, _ := procCallNextHookEx.Call(0, uintptr(nCode), wParam, lParam)
	return ret
}

func winMouseHookThunk(nCode int32, wParam uintptr, lParam uintptr) uintptr {
	start := time.Now()
	if nCode >= 0 && lParam != 0 {
		tid := windows.GetCurrentThreadId()
		winHookRegMu.RLock()
		st := winHookByTID[tid]
		winHookRegMu.RUnlock()
		if st != nil {
			ms := (*msLLHookStruct)(unsafe.Pointer(lParam))
			switch wParam {
			case wmLButtonDown, wmRButtonDown, wmMButtonDown:
				st.emit(rawInputEvent{
					kind:      rawMouseClick,
					sourceTag: uint64(ms.ExtraInfo),
					hasPoint:  true,
					point:     domain.Point{X: float64(ms.Pt.X), Y: float64(ms.Pt.Y)},
					detail:    "windows physical mouse click",
				})
			case wmMouseWheel:
				st.emit(rawInputEvent{kind: rawMouseWheel, sourceTag: uint64(ms.ExtraInfo), detail: "windows physical scroll wheel"})
			case wmMouseMove:
				st.emit(rawInputEvent{
					kind:      rawPointerMove,
					sourceTag: uint64(ms.ExtraInfo),
					hasPoint:  true,
					point:     domain.Point{X: float64(ms.Pt.X), Y: float64(ms.Pt.Y)},
					detail:    "windows physical pointer movement",
				})
			}
			if time.Since(start) > maxSafeHookCallbackDur {
				st.report(monitorStatus{FaultReason: "windows mouse hook latency exceeded safe threshold"})
			}
		}
	}
	ret, _, _ := procCallNextHookEx.Call(0, uintptr(nCode), wParam, lParam)
	return ret
}

type windowsRunner struct {
	mu sync.Mutex
}

func newNativeRunner(Options) nativeRunner {
	return &windowsRunner{}
}

// Run installs WH_KEYBOARD_LL and WH_MOUSE_LL on a dedicated locked OS thread with an explicitly
// initialized message queue, mandatory heartbeat timer, strict GetMessageW error classification,
// and synchronized shutdown preventing PostThreadMessageW races against thread exit.
func (r *windowsRunner) Run(ctx context.Context, emit func(rawInputEvent), report func(monitorStatus)) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	threadID := windows.GetCurrentThreadId()

	// Explicitly force Windows to create this thread's message queue BEFORE any goroutine may
	// call PostThreadMessageW(threadID, WM_QUIT, ...).
	var initMsg winMsg
	_, _, _ = procPeekMessageW.Call(uintptr(unsafe.Pointer(&initMsg)), 0, 0, 0, pmNoRemove)

	st := &winHookState{emit: emit, report: report}
	winHookRegMu.Lock()
	winHookByTID[threadID] = st
	winHookRegMu.Unlock()
	defer func() {
		winHookRegMu.Lock()
		delete(winHookByTID, threadID)
		winHookRegMu.Unlock()
	}()

	hKbd, _, errKbd := procSetWindowsHookExW.Call(whKeyboardLL, winKbdHookProc, 0, 0)
	if hKbd == 0 {
		return fmt.Errorf("%w: WH_KEYBOARD_LL: %v", ErrTapPermissionDenied, errKbd)
	}
	defer procUnhookWindowsHookEx.Call(hKbd)

	hMouse, _, errMouse := procSetWindowsHookExW.Call(whMouseLL, winMsHookProc, 0, 0)
	if hMouse == 0 {
		return fmt.Errorf("%w: WH_MOUSE_LL: %v", ErrTapPermissionDenied, errMouse)
	}
	defer procUnhookWindowsHookEx.Call(hMouse)

	// Heartbeat timer is MANDATORY; fail closed immediately if SetTimer fails.
	timerID, _, errTimer := procSetTimer.Call(0, 0, 200, 0)
	if timerID == 0 {
		return fmt.Errorf("windows takeover: SetTimer failed: %w", errTimer)
	}
	defer procKillTimer.Call(0, timerID)

	stopSignal := make(chan struct{})
	stopGoroDone := make(chan struct{})
	go func() {
		defer close(stopGoroDone)
		select {
		case <-ctx.Done():
			_, _, _ = procPostThreadMessageW.Call(uintptr(threadID), wmQuit, 0, 0)
		case <-stopSignal:
		}
	}()
	// Synchronize cancel goroutine exit BEFORE unlocking OS thread so threadID cannot be recycled
	// while PostThreadMessageW is still pending.
	defer func() {
		close(stopSignal)
		<-stopGoroDone
	}()

	report(monitorStatus{LoopAlive: true, KeyboardMonitorValid: true, PointerMonitorValid: true})
	lastTick := time.Now()

	var msg winMsg
	for ctx.Err() == nil {
		r1, _, msgErr := procGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		ret := int32(r1)
		if ret == -1 {
			report(monitorStatus{FaultReason: fmt.Sprintf("GetMessageW failed: %v", msgErr)})
			return fmt.Errorf("windows takeover: GetMessageW failed: %w", msgErr)
		}
		if ret == 0 {
			// WM_QUIT received cleanly.
			break
		}
		if msg.Message == wmTimer && msg.WParam == timerID {
			now := time.Now()
			// Detect severe message-pump stalls (> 1s between 200ms ticks) that could cause
			// Windows LowLevelHooksTimeout silent hook removal.
			if now.Sub(lastTick) > 1000*time.Millisecond {
				report(monitorStatus{FaultReason: "windows message loop stall risked silent hook removal"})
				return fmt.Errorf("windows takeover: message loop stalled for %v", now.Sub(lastTick))
			}
			lastTick = now
			report(monitorStatus{LoopAlive: true, KeyboardMonitorValid: true, PointerMonitorValid: true})
		}
	}
	return ctx.Err()
}
