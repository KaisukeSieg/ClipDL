//go:build windows

package main

import (
	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"unicode/utf16"
	"unsafe"
)

// ------------------------------------------------------------------ demarrage automatique (HKCU\...\Run)

const runKey = `Software\Microsoft\Windows\CurrentVersion\Run`

var (
	advapi32          = syscall.NewLazyDLL("advapi32.dll")
	pRegCreateKeyExW  = advapi32.NewProc("RegCreateKeyExW")
	pRegSetValueExW   = advapi32.NewProc("RegSetValueExW")
	pRegDeleteValueW  = advapi32.NewProc("RegDeleteValueW")
	pRegQueryValueExW = advapi32.NewProc("RegQueryValueExW")
	pRegCloseKey      = advapi32.NewProc("RegCloseKey")
)

const hkcu = 0x80000001

func openRunKey() (uintptr, bool) {
	var k uintptr
	sub, _ := syscall.UTF16PtrFromString(runKey)
	r, _, _ := pRegCreateKeyExW.Call(hkcu, uintptr(unsafe.Pointer(sub)), 0, 0, 0, 0xF003F, 0, uintptr(unsafe.Pointer(&k)), 0)
	return k, r == 0
}

func startupSupported() bool { return true }

func startupEnabled() bool {
	k, ok := openRunKey()
	if !ok {
		return false
	}
	defer pRegCloseKey.Call(k)
	name, _ := syscall.UTF16PtrFromString("ClipDL")
	buf := make([]uint16, 1024)
	size := uint32(len(buf) * 2)
	var typ uint32
	r, _, _ := pRegQueryValueExW.Call(k, uintptr(unsafe.Pointer(name)), 0, uintptr(unsafe.Pointer(&typ)),
		uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)))
	if r != 0 {
		return false
	}
	exe, _ := os.Executable()
	return strings.Contains(strings.ToLower(syscall.UTF16ToString(buf)), strings.ToLower(exe))
}

func setStartup(on bool) error {
	k, ok := openRunKey()
	if !ok {
		return syscall.EACCES
	}
	defer pRegCloseKey.Call(k)
	name, _ := syscall.UTF16PtrFromString("ClipDL")
	if !on {
		pRegDeleteValueW.Call(k, uintptr(unsafe.Pointer(name)))
		return nil
	}
	exe, _ := os.Executable()
	v := utf16.Encode([]rune(`"` + exe + `" --startup` + "\x00"))
	r, _, _ := pRegSetValueExW.Call(k, uintptr(unsafe.Pointer(name)), 0, 1, uintptr(unsafe.Pointer(&v[0])), uintptr(len(v)*2))
	if r != 0 {
		return syscall.EACCES
	}
	return nil
}

// ------------------------------------------------------------------ icone de notification

var (
	pGetModuleHandleW  = kernel32.NewProc("GetModuleHandleW")
	pRegisterClassExW  = user32.NewProc("RegisterClassExW")
	pCreateWindowExW   = user32.NewProc("CreateWindowExW")
	pDefWindowProcW    = user32.NewProc("DefWindowProcW")
	pGetMessageW       = user32.NewProc("GetMessageW")
	pTranslateMessage  = user32.NewProc("TranslateMessage")
	pDispatchMessageW  = user32.NewProc("DispatchMessageW")
	pLoadImageW        = user32.NewProc("LoadImageW")
	pGetSystemMetrics  = user32.NewProc("GetSystemMetrics")
	pCreatePopupMenu   = user32.NewProc("CreatePopupMenu")
	pAppendMenuW       = user32.NewProc("AppendMenuW")
	pTrackPopupMenu    = user32.NewProc("TrackPopupMenu")
	pDestroyMenu       = user32.NewProc("DestroyMenu")
	pGetCursorPos      = user32.NewProc("GetCursorPos")
	pSetForegroundWnd  = user32.NewProc("SetForegroundWindow")
	pPostMessageW      = user32.NewProc("PostMessageW")
	pRegisterWindowMsg = user32.NewProc("RegisterWindowMessageW")
	pShellNotifyIconW  = shell32.NewProc("Shell_NotifyIconW")
	pRegisterHotKey    = user32.NewProc("RegisterHotKey")
	pUnregisterHotKey  = user32.NewProc("UnregisterHotKey")
)

type wndClassEx struct {
	cbSize        uint32
	style         uint32
	lpfnWndProc   uintptr
	cbClsExtra    int32
	cbWndExtra    int32
	hInstance     uintptr
	hIcon         uintptr
	hCursor       uintptr
	hbrBackground uintptr
	lpszMenuName  *uint16
	lpszClassName *uint16
	hIconSm       uintptr
}

type msgT struct {
	hwnd     uintptr
	message  uint32
	wParam   uintptr
	lParam   uintptr
	time     uint32
	ptX, ptY int32
	lPrivate uint32
}

type notifyIconData struct {
	cbSize           uint32
	hWnd             uintptr
	uID              uint32
	uFlags           uint32
	uCallbackMessage uint32
	hIcon            uintptr
	szTip            [128]uint16
	dwState          uint32
	dwStateMask      uint32
	szInfo           [256]uint16
	uVersion         uint32
	szInfoTitle      [64]uint16
	dwInfoFlags      uint32
	guidItem         [16]byte
	hBalloonIcon     uintptr
}

const (
	wmApp          = 0x8000
	wmTray         = wmApp + 1
	wmCommand      = 0x0111
	wmLButtonUp    = 0x0202
	wmLButtonDbl   = 0x0203
	wmRButtonUp    = 0x0205
	wmContextMenu  = 0x007B
	ninBalloonClk  = 0x0405
	nimAdd         = 0
	nimModify      = 1
	nimDelete      = 2
	nifMessage     = 0x1
	nifIcon        = 0x2
	nifTip         = 0x4
	nifInfo        = 0x10
	niifUser       = 0x4
	niifLargeIcon  = 0x20
	mfString       = 0x0
	mfSeparator    = 0x800
	mfChecked      = 0x8
	mfDefault      = 0x1000
	tpmReturnCmd   = 0x100
	tpmRightButton = 0x2
	tpmBottomAlign = 0x20
	wmHotkey       = 0x0312
	wmSetHotkey    = wmApp + 2
	modAlt         = 0x1
	modControl     = 0x2
	modNoRepeat    = 0x4000
)

var (
	trayMu      sync.Mutex
	trayNID     notifyIconData
	trayReady   bool
	trayApp     *App
	taskbarMsg  uint32
	trayHicon   uintptr
	trayBigIcon uintptr
	trayHwnd    uintptr
	traySound   atomic.Bool
)

// Raccourci global Ctrl+Alt+D (doit etre enregistre depuis le fil de la fenetre de notification).
func registerHotkey(hwnd uintptr, on bool) {
	pUnregisterHotKey.Call(hwnd, 1)
	msg := ""
	if on {
		if r, _, _ := pRegisterHotKey.Call(hwnd, 1, modControl|modAlt|modNoRepeat, 'D'); r == 0 {
			msg = "Ctrl+Alt+D est déjà pris par une autre application."
		}
	}
	if a := trayApp; a != nil {
		a.mu.Lock()
		a.hotkeyErr = msg
		a.mu.Unlock()
		a.notify()
	}
}

func setHotkey(on bool) {
	if trayHwnd != 0 {
		w := uintptr(0)
		if on {
			w = 1
		}
		pPostMessageW.Call(trayHwnd, wmSetHotkey, w, 0)
	}
}

func setNotifySound(on bool) { traySound.Store(on) }

func setUTF16(dst []uint16, s string) {
	u := utf16.Encode([]rune(s))
	if len(u) > len(dst)-1 {
		u = u[:len(dst)-1]
	}
	copy(dst, u)
	dst[len(u)] = 0
}

func runTray(a *App) {
	runtime.LockOSThread()
	trayApp = a
	hInst, _, _ := pGetModuleHandleW.Call(0)
	cls, _ := syscall.UTF16PtrFromString("ClipDLTray")
	wc := wndClassEx{lpfnWndProc: syscall.NewCallback(trayWndProc), hInstance: hInst, lpszClassName: cls}
	wc.cbSize = uint32(unsafe.Sizeof(wc))
	pRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	title, _ := syscall.UTF16PtrFromString("ClipDL")
	hwnd, _, _ := pCreateWindowExW.Call(0, uintptr(unsafe.Pointer(cls)), uintptr(unsafe.Pointer(title)),
		0, 0, 0, 0, 0, 0, 0, hInst, 0)
	if hwnd == 0 {
		return
	}
	trayHwnd = hwnd
	a.mu.Lock()
	hk := a.cfg.Hotkey
	a.mu.Unlock()
	if hk {
		registerHotkey(hwnd, true)
	}
	tb, _ := syscall.UTF16PtrFromString("TaskbarCreated") // explorer redemarre -> on remet l'icone
	r, _, _ := pRegisterWindowMsg.Call(uintptr(unsafe.Pointer(tb)))
	taskbarMsg = uint32(r)

	cx, _, _ := pGetSystemMetrics.Call(49) // SM_CXSMICON
	cy, _, _ := pGetSystemMetrics.Call(50)
	trayHicon, _, _ = pLoadImageW.Call(hInst, 1, 1, cx, cy, 0)
	trayBigIcon, _, _ = pLoadImageW.Call(hInst, 1, 1, 64, 64, 0)

	trayMu.Lock()
	trayNID = notifyIconData{hWnd: hwnd, uID: 1, uFlags: nifMessage | nifIcon | nifTip,
		uCallbackMessage: wmTray, hIcon: trayHicon}
	trayNID.cbSize = uint32(unsafe.Sizeof(trayNID))
	setUTF16(trayNID.szTip[:], "KasumiDL - copie un lien pour le télécharger")
	pShellNotifyIconW.Call(nimAdd, uintptr(unsafe.Pointer(&trayNID)))
	trayReady = true
	trayMu.Unlock()

	var m msgT
	for {
		r, _, _ := pGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			return
		}
		pTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		pDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
}

func trayWndProc(hwnd, msg, wParam, lParam uintptr) uintptr {
	switch uint32(msg) {
	case wmTray:
		switch uint32(lParam) & 0xFFFF {
		case wmLButtonUp, wmLButtonDbl, ninBalloonClk:
			trayApp.openWindow()
		case wmRButtonUp, wmContextMenu:
			showTrayMenu(hwnd)
		}
		return 0
	case wmHotkey:
		go trayApp.hotkeyFired()
		return 0
	case wmSetHotkey:
		registerHotkey(hwnd, wParam != 0)
		return 0
	case taskbarMsg:
		if taskbarMsg != 0 {
			trayMu.Lock()
			pShellNotifyIconW.Call(nimAdd, uintptr(unsafe.Pointer(&trayNID)))
			trayMu.Unlock()
		}
		return 0
	}
	r, _, _ := pDefWindowProcW.Call(hwnd, msg, wParam, lParam)
	return r
}

func showTrayMenu(hwnd uintptr) {
	a := trayApp
	a.mu.Lock()
	watch, startup, background, notifyDetect := a.cfg.Watch, a.startup, a.cfg.Background, a.cfg.NotifyDetect
	a.mu.Unlock()

	m, _, _ := pCreatePopupMenu.Call()
	add := func(id uintptr, flags uintptr, label string) {
		s, _ := syscall.UTF16PtrFromString(label)
		pAppendMenuW.Call(m, flags, id, uintptr(unsafe.Pointer(s)))
	}
	chk := func(b bool) uintptr {
		if b {
			return mfChecked
		}
		return 0
	}
	add(1, mfString|mfDefault, "Ouvrir KasumiDL")
	add(2, mfString, "Ouvrir le dossier des vidéos")
	add(9, mfString, "Paramètres…")
	add(10, mfString, "Mini-fenêtre (toujours visible)")
	pAppendMenuW.Call(m, mfSeparator, 0, 0)
	add(3, mfString|chk(watch), "Télécharger automatiquement les liens copiés")
	add(4, mfString|chk(startup), "Lancer au démarrage de Windows")
	add(6, mfString|chk(background), "Rester actif quand je ferme la fenêtre")
	add(7, mfString|chk(notifyDetect), "Notifier quand un lien est détecté")
	pAppendMenuW.Call(m, mfSeparator, 0, 0)
	add(8, mfString, "Rechercher une mise à jour (v"+appVersion+")")
	pAppendMenuW.Call(m, mfSeparator, 0, 0)
	add(5, mfString, "Quitter KasumiDL")

	var pt struct{ x, y int32 }
	pGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	pSetForegroundWnd.Call(hwnd)
	cmd, _, _ := pTrackPopupMenu.Call(m, tpmReturnCmd|tpmRightButton|tpmBottomAlign,
		uintptr(pt.x), uintptr(pt.y), 0, hwnd, 0)
	pDestroyMenu.Call(m)
	pPostMessageW.Call(hwnd, 0, 0, 0) // WM_NULL : ferme proprement le menu

	switch cmd {
	case 1:
		a.openWindow()
	case 2:
		a.mu.Lock()
		d := a.cfg.OutDir
		if a.cfg.Sort == "type" {
			d = a.rootsLocked()["videos"]
		}
		a.mu.Unlock()
		_ = os.MkdirAll(d, 0o755)
		_ = shellOpen(d)
	case 3:
		a.setWatch(!watch)
	case 4:
		_ = a.setStartupMode(!startup)
	case 8:
		go func() { _ = a.checkUpdate(true) }()
	case 9:
		a.openSettings()
	case 10:
		openMiniWindow(a.host)
	case 6, 7:
		a.mu.Lock()
		if cmd == 6 {
			a.cfg.Background = !background
		} else {
			a.cfg.NotifyDetect = !notifyDetect
		}
		a.saveConfigLocked()
		a.mu.Unlock()
		a.notify()
	case 5:
		a.quit()
	}
}

func trayNotify(title, msg string) {
	trayMu.Lock()
	defer trayMu.Unlock()
	if !trayReady {
		return
	}
	n := trayNID
	n.uFlags = nifInfo
	setUTF16(n.szInfoTitle[:], title)
	setUTF16(n.szInfo[:], msg)
	quiet := uint32(0x10) // NIIF_NOSOUND : discret (sauf si le son est active dans les parametres)
	if traySound.Load() {
		quiet = 0
	}
	n.dwInfoFlags = niifUser | niifLargeIcon | quiet | 0x80 // NIIF_RESPECT_QUIET_TIME
	n.hBalloonIcon = trayBigIcon
	if trayBigIcon == 0 {
		n.dwInfoFlags = 0x1 | quiet // NIIF_INFO
	}
	pShellNotifyIconW.Call(nimModify, uintptr(unsafe.Pointer(&n)))
}

func trayRemove() {
	trayMu.Lock()
	defer trayMu.Unlock()
	if trayReady {
		pShellNotifyIconW.Call(nimDelete, uintptr(unsafe.Pointer(&trayNID)))
		trayReady = false
	}
}
