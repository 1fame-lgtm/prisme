//go:build windows

package main

// Appels Windows communs (user32, kernel32, gdi32…) sans cgo : chaque fonction est chargée à la demande.

import (
	"errors"
	"fmt"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32   = windows.NewLazySystemDLL("user32.dll")
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")
	gdi32    = windows.NewLazySystemDLL("gdi32.dll")
	shell32  = windows.NewLazySystemDLL("shell32.dll")
	dwmapi   = windows.NewLazySystemDLL("dwmapi.dll")
	ole32    = windows.NewLazySystemDLL("ole32.dll")
	shlwapi  = windows.NewLazySystemDLL("shlwapi.dll")
	comdlg32 = windows.NewLazySystemDLL("comdlg32.dll")
	advapi32 = windows.NewLazySystemDLL("advapi32.dll")
	shcore   = windows.NewLazySystemDLL("shcore.dll")
)

var (
	pRegisterClassExW              = user32.NewProc("RegisterClassExW")
	pCreateWindowExW               = user32.NewProc("CreateWindowExW")
	pDestroyWindow                 = user32.NewProc("DestroyWindow")
	pBeginPaint                    = user32.NewProc("BeginPaint")
	pEndPaint                      = user32.NewProc("EndPaint")
	pInvalidateRect                = user32.NewProc("InvalidateRect")
	pSetDIBitsToDevice             = gdi32.NewProc("SetDIBitsToDevice")
	pDefWindowProcW                = user32.NewProc("DefWindowProcW")
	pGetMessageW                   = user32.NewProc("GetMessageW")
	pTranslateMessage              = user32.NewProc("TranslateMessage")
	pDispatchMessageW              = user32.NewProc("DispatchMessageW")
	pPostMessageW                  = user32.NewProc("PostMessageW")
	pSendMessageW                  = user32.NewProc("SendMessageW")
	pPostQuitMessage               = user32.NewProc("PostQuitMessage")
	pShowWindow                    = user32.NewProc("ShowWindow")
	pSetWindowPos                  = user32.NewProc("SetWindowPos")
	pGetWindowRect                 = user32.NewProc("GetWindowRect")
	pGetClientRect                 = user32.NewProc("GetClientRect")
	pSetForegroundWindow           = user32.NewProc("SetForegroundWindow")
	pIsWindowVisible               = user32.NewProc("IsWindowVisible")
	pIsZoomed                      = user32.NewProc("IsZoomed")
	pIsIconic                      = user32.NewProc("IsIconic")
	pSetTimer                      = user32.NewProc("SetTimer")
	pKillTimer                     = user32.NewProc("KillTimer")
	pLoadCursorW                   = user32.NewProc("LoadCursorW")
	pReleaseCapture                = user32.NewProc("ReleaseCapture")
	pGetForegroundWindow           = user32.NewProc("GetForegroundWindow")
	pGetWindowThreadProcessId      = user32.NewProc("GetWindowThreadProcessId")
	pEnumWindows                   = user32.NewProc("EnumWindows")
	pGetWindowTextLengthW          = user32.NewProc("GetWindowTextLengthW")
	pGetWindowTextW                = user32.NewProc("GetWindowTextW")
	pSHQueryUserNotificationState  = shell32.NewProc("SHQueryUserNotificationState")
	pGetAsyncKeyState              = user32.NewProc("GetAsyncKeyState")
	pSystemParametersInfoW         = user32.NewProc("SystemParametersInfoW")
	pMonitorFromWindow             = user32.NewProc("MonitorFromWindow")
	pMonitorFromPoint              = user32.NewProc("MonitorFromPoint")
	pGetMonitorInfoW               = user32.NewProc("GetMonitorInfoW")
	pEnumDisplayMonitors           = user32.NewProc("EnumDisplayMonitors")
	pGetDpiForWindow               = user32.NewProc("GetDpiForWindow")
	pSetProcessDpiAwarenessContext = user32.NewProc("SetProcessDpiAwarenessContext")
	pAdjustWindowRectExForDpi      = user32.NewProc("AdjustWindowRectExForDpi")
	pGetSystemMetricsForDpi        = user32.NewProc("GetSystemMetricsForDpi")
	pRegisterHotKey                = user32.NewProc("RegisterHotKey")
	pUnregisterHotKey              = user32.NewProc("UnregisterHotKey")
	pCreatePopupMenu               = user32.NewProc("CreatePopupMenu")
	pAppendMenuW                   = user32.NewProc("AppendMenuW")
	pTrackPopupMenu                = user32.NewProc("TrackPopupMenu")
	pDestroyMenu                   = user32.NewProc("DestroyMenu")
	pGetCursorPos                  = user32.NewProc("GetCursorPos")
	pCreateIconIndirect            = user32.NewProc("CreateIconIndirect")
	pDestroyIcon                   = user32.NewProc("DestroyIcon")
	pGetIconInfo                   = user32.NewProc("GetIconInfo")
	pUpdateLayeredWindow           = user32.NewProc("UpdateLayeredWindow")
	pGetDC                         = user32.NewProc("GetDC")
	pReleaseDC                     = user32.NewProc("ReleaseDC")
	pSetWindowLongPtrW             = user32.NewProc("SetWindowLongPtrW")
	pGetWindowLongPtrW             = user32.NewProc("GetWindowLongPtrW")
	pSetWindowDisplayAffinity      = user32.NewProc("SetWindowDisplayAffinity")
	pFindWindowW                   = user32.NewProc("FindWindowW")
	pSetCursor                     = user32.NewProc("SetCursor")
	pSetCapture                    = user32.NewProc("SetCapture")
	pMessageBoxW                   = user32.NewProc("MessageBoxW")
	pRegisterWindowMessageW        = user32.NewProc("RegisterWindowMessageW")
	pAllowSetForegroundWindow      = user32.NewProc("AllowSetForegroundWindow")
	pDrawIconEx                    = user32.NewProc("DrawIconEx")

	pGetModuleHandleW           = kernel32.NewProc("GetModuleHandleW")
	pCreateMutexW               = kernel32.NewProc("CreateMutexW")
	pGlobalMemoryStatusEx       = kernel32.NewProc("GlobalMemoryStatusEx")
	pK32EmptyWorkingSet         = kernel32.NewProc("K32EmptyWorkingSet")
	pK32GetProcessMemoryInfo    = kernel32.NewProc("K32GetProcessMemoryInfo")
	pQueryFullProcessImageNameW = kernel32.NewProc("QueryFullProcessImageNameW")
	pGetPriorityClass           = kernel32.NewProc("GetPriorityClass")
	pSetPriorityClass           = kernel32.NewProc("SetPriorityClass")
	pSetProcessWorkingSetSizeEx = kernel32.NewProc("SetProcessWorkingSetSizeEx")

	pCreateDCW              = gdi32.NewProc("CreateDCW")
	pDeleteDC               = gdi32.NewProc("DeleteDC")
	pGetDeviceGammaRamp     = gdi32.NewProc("GetDeviceGammaRamp")
	pSetDeviceGammaRamp     = gdi32.NewProc("SetDeviceGammaRamp")
	pCreateCompatibleDC     = gdi32.NewProc("CreateCompatibleDC")
	pCreateDIBSection       = gdi32.NewProc("CreateDIBSection")
	pCreateCompatibleBitmap = gdi32.NewProc("CreateCompatibleBitmap")
	pSelectObject           = gdi32.NewProc("SelectObject")
	pDeleteObject           = gdi32.NewProc("DeleteObject")
	pBitBlt                 = gdi32.NewProc("BitBlt")
	pStretchBlt             = gdi32.NewProc("StretchBlt")
	pSetStretchBltMode      = gdi32.NewProc("SetStretchBltMode")
	pGetDIBits              = gdi32.NewProc("GetDIBits")
	pCreateBitmap           = gdi32.NewProc("CreateBitmap")

	pDwmSetWindowAttribute        = dwmapi.NewProc("DwmSetWindowAttribute")
	pDwmExtendFrameIntoClientArea = dwmapi.NewProc("DwmExtendFrameIntoClientArea")

	pCoInitializeEx         = ole32.NewProc("CoInitializeEx")
	pCoTaskMemFree          = ole32.NewProc("CoTaskMemFree")
	pSHCreateMemStream      = shlwapi.NewProc("SHCreateMemStream")
	pSHCreateStreamOnFileEx = shlwapi.NewProc("SHCreateStreamOnFileEx")

	pSetCurrentProcessExplicitAppUserModelID = shell32.NewProc("SetCurrentProcessExplicitAppUserModelID")
	pShellNotifyIconW                        = shell32.NewProc("Shell_NotifyIconW")
	pShellExecuteW                           = shell32.NewProc("ShellExecuteW")
	pSHGetFileInfoW                          = shell32.NewProc("SHGetFileInfoW")
	pExtractIconExW                          = shell32.NewProc("ExtractIconExW")
	pSHDefExtractIconW                       = shell32.NewProc("SHDefExtractIconW")
)

const (
	WM_CREATE           = 0x0001
	WM_DESTROY          = 0x0002
	WM_MOVE             = 0x0003
	WM_SIZE             = 0x0005
	WM_ACTIVATE         = 0x0006
	WM_SETFOCUS         = 0x0007
	WM_CLOSE            = 0x0010
	WM_QUIT             = 0x0012
	WM_ERASEBKGND       = 0x0014
	WM_SHOWWINDOW       = 0x0018
	WM_SETCURSOR        = 0x0020
	WM_GETMINMAXINFO    = 0x0024
	WM_WINDOWPOSCHANGED = 0x0047
	WM_SETICON          = 0x0080
	WM_NCCALCSIZE       = 0x0083
	WM_NCHITTEST        = 0x0084
	WM_NCACTIVATE       = 0x0086
	WM_NCLBUTTONDOWN    = 0x00A1
	WM_KEYDOWN          = 0x0100
	WM_COMMAND          = 0x0111
	WM_SYSCOMMAND       = 0x0112
	WM_TIMER            = 0x0113
	WM_MOUSEMOVE        = 0x0200
	WM_LBUTTONDOWN      = 0x0201
	WM_LBUTTONUP        = 0x0202
	WM_LBUTTONDBLCLK    = 0x0203
	WM_RBUTTONUP        = 0x0205
	WM_HOTKEY           = 0x0312
	WM_ENTERSIZEMOVE    = 0x0231
	WM_EXITSIZEMOVE     = 0x0232
	WM_DPICHANGED       = 0x02E0
	WM_DISPLAYCHANGE    = 0x007E
	WM_SETTINGCHANGE    = 0x001A
	WM_ENDSESSION       = 0x0016
	WM_QUERYENDSESSION  = 0x0011
	WM_POWERBROADCAST   = 0x0218
	WM_CAPTURECHANGED   = 0x0215
	WM_APP              = 0x8000
	WM_USER             = 0x0400

	WS_OVERLAPPED       = 0x00000000
	WS_POPUP            = 0x80000000
	WS_VISIBLE          = 0x10000000
	WS_CAPTION          = 0x00C00000
	WS_SYSMENU          = 0x00080000
	WS_THICKFRAME       = 0x00040000
	WS_MINIMIZEBOX      = 0x00020000
	WS_MAXIMIZEBOX      = 0x00010000
	WS_CLIPCHILDREN     = 0x02000000
	WS_OVERLAPPEDWINDOW = WS_OVERLAPPED | WS_CAPTION | WS_SYSMENU | WS_THICKFRAME | WS_MINIMIZEBOX | WS_MAXIMIZEBOX

	WS_EX_TOPMOST     = 0x00000008
	WS_EX_TRANSPARENT = 0x00000020
	WS_EX_TOOLWINDOW  = 0x00000080
	WS_EX_APPWINDOW   = 0x00040000
	WS_EX_LAYERED     = 0x00080000
	WS_EX_NOACTIVATE  = 0x08000000

	SW_HIDE           = 0
	SW_SHOWNORMAL     = 1
	SW_SHOWMINIMIZED  = 2
	SW_SHOWMAXIMIZED  = 3
	SW_SHOWNOACTIVATE = 4
	SW_SHOW           = 5
	SW_MINIMIZE       = 6
	SW_SHOWNA         = 8
	SW_RESTORE        = 9

	SWP_NOSIZE        = 0x0001
	SWP_NOMOVE        = 0x0002
	SWP_NOZORDER      = 0x0004
	SWP_NOACTIVATE    = 0x0010
	SWP_FRAMECHANGED  = 0x0020
	SWP_SHOWWINDOW    = 0x0040
	SWP_HIDEWINDOW    = 0x0080
	SWP_NOOWNERZORDER = 0x0200

	HTCLIENT      = 1
	HTCAPTION     = 2
	HTLEFT        = 10
	HTRIGHT       = 11
	HTTOP         = 12
	HTTOPLEFT     = 13
	HTTOPRIGHT    = 14
	HTBOTTOM      = 15
	HTBOTTOMLEFT  = 16
	HTBOTTOMRIGHT = 17
	HTTRANSPARENT = ^uintptr(0)

	GWL_STYLE   = -16
	GWL_EXSTYLE = -20

	MONITOR_DEFAULTTONEAREST = 2

	SM_CXFRAME        = 32
	SM_CYFRAME        = 33
	SM_CXPADDEDBORDER = 92

	IDC_ARROW = 32512

	MB_OK            = 0x0
	MB_ICONERROR     = 0x10
	MB_SETFOREGROUND = 0x10000
)

var HWND_TOPMOST = ^uintptr(0) // (HWND)-1

type RECT struct{ Left, Top, Right, Bottom int32 }

func (r RECT) W() int32 { return r.Right - r.Left }
func (r RECT) H() int32 { return r.Bottom - r.Top }

type POINT struct{ X, Y int32 }

type MSG struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      POINT
	_       uint32
}

type WNDCLASSEXW struct {
	Size       uint32
	Style      uint32
	WndProc    uintptr
	ClsExtra   int32
	WndExtra   int32
	Instance   uintptr
	Icon       uintptr
	Cursor     uintptr
	Background uintptr
	MenuName   *uint16
	ClassName  *uint16
	IconSm     uintptr
}

type MONITORINFO struct {
	Size    uint32
	Monitor RECT
	Work    RECT
	Flags   uint32
}

type MINMAXINFO struct {
	Reserved     POINT
	MaxSize      POINT
	MaxPosition  POINT
	MinTrackSize POINT
	MaxTrackSize POINT
}

type NCCALCSIZE_PARAMS struct {
	Rgrc  [3]RECT
	Lppos uintptr
}

func u16(s string) *uint16 {
	p, err := windows.UTF16PtrFromString(s)
	if err != nil {
		p, _ = windows.UTF16PtrFromString("")
	}
	return p
}

// Chaîne UTF-16 terminée par zéro, lue à une adresse donnée par Windows.
func u16ptrToString(p uintptr) string {
	if p == 0 {
		return ""
	}
	return windows.UTF16PtrToString((*uint16)(unsafe.Pointer(p)))
}

func utf16At(b []byte, offset, maxChars int) string {
	end := offset + maxChars*2
	if end > len(b) {
		end = len(b)
	}
	u := make([]uint16, 0, maxChars)
	for i := offset; i+1 < end; i += 2 {
		c := uint16(b[i]) | uint16(b[i+1])<<8
		if c == 0 {
			break
		}
		u = append(u, c)
	}
	return windows.UTF16ToString(u)
}

func loword(v uintptr) int32 { return int32(int16(v & 0xffff)) }
func hiword(v uintptr) int32 { return int32(int16((v >> 16) & 0xffff)) }

func moduleHandle() uintptr {
	h, _, _ := pGetModuleHandleW.Call(0)
	return h
}

// Message d'erreur Windows lisible (sans planter si la fonction n'existe pas).
func winErr(what string, err error) error {
	var errno syscall.Errno
	if errors.As(err, &errno) && errno != 0 {
		return fmt.Errorf("%s a échoué (code Windows %d)", what, uint32(errno))
	}
	return fmt.Errorf("%s a échoué", what)
}

func messageBox(text, title string, flags uintptr) {
	pMessageBoxW.Call(0, uintptr(unsafe.Pointer(u16(text))), uintptr(unsafe.Pointer(u16(title))), flags)
}

func getWindowRect(hwnd uintptr) RECT {
	var r RECT
	pGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&r)))
	return r
}

func getClientRect(hwnd uintptr) RECT {
	var r RECT
	pGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&r)))
	return r
}

func isWindowVisible(hwnd uintptr) bool {
	r, _, _ := pIsWindowVisible.Call(hwnd)
	return r != 0
}

func isZoomed(hwnd uintptr) bool {
	r, _, _ := pIsZoomed.Call(hwnd)
	return r != 0
}

func isIconic(hwnd uintptr) bool {
	r, _, _ := pIsIconic.Call(hwnd)
	return r != 0
}

func dpiForWindow(hwnd uintptr) uint32 {
	if pGetDpiForWindow.Find() != nil {
		return 96
	}
	r, _, _ := pGetDpiForWindow.Call(hwnd)
	if r == 0 {
		return 96
	}
	return uint32(r)
}

func monitorInfoFor(hmon uintptr) MONITORINFO {
	mi := MONITORINFO{Size: uint32(unsafe.Sizeof(MONITORINFO{}))}
	pGetMonitorInfoW.Call(hmon, uintptr(unsafe.Pointer(&mi)))
	return mi
}

func setWindowPos(hwnd, after uintptr, x, y, w, h int32, flags uintptr) {
	pSetWindowPos.Call(hwnd, after, uintptr(x), uintptr(y), uintptr(w), uintptr(h), flags)
}

func getWindowLong(hwnd uintptr, index int) uintptr {
	r, _, _ := pGetWindowLongPtrW.Call(hwnd, uintptr(index))
	return r
}

func setWindowLong(hwnd uintptr, index int, value uintptr) {
	pSetWindowLongPtrW.Call(hwnd, uintptr(index), value)
}

func coTaskMemFreeString(p uintptr) string {
	s := u16ptrToString(p)
	if p != 0 {
		pCoTaskMemFree.Call(p)
	}
	return s
}
