//go:build windows

package main

import (
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"
)

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	shell32  = syscall.NewLazyDLL("shell32.dll")

	pGetClipboardSequenceNumber = user32.NewProc("GetClipboardSequenceNumber")
	pIsClipboardFormatAvailable = user32.NewProc("IsClipboardFormatAvailable")
	pOpenClipboard              = user32.NewProc("OpenClipboard")
	pCloseClipboard             = user32.NewProc("CloseClipboard")
	pGetClipboardData           = user32.NewProc("GetClipboardData")
	pMessageBoxW                = user32.NewProc("MessageBoxW")
	pGlobalLock                 = kernel32.NewProc("GlobalLock")
	pGlobalUnlock               = kernel32.NewProc("GlobalUnlock")
	pGlobalSize                 = kernel32.NewProc("GlobalSize")
	pShellExecuteW              = shell32.NewProc("ShellExecuteW")
)

const (
	cfUnicodeText   = 13
	createNoWindow  = 0x08000000
	maxClipboardLen = 64 * 1024
)

func clipboardSeq() uint32 {
	r, _, _ := pGetClipboardSequenceNumber.Call()
	return uint32(r)
}

func clipboardText() (string, bool) {
	if r, _, _ := pIsClipboardFormatAvailable.Call(cfUnicodeText); r == 0 {
		return "", false
	}
	var opened uintptr
	for i := 0; i < 6 && opened == 0; i++ {
		if opened, _, _ = pOpenClipboard.Call(0); opened == 0 {
			time.Sleep(40 * time.Millisecond) // une autre appli le tient
		}
	}
	if opened == 0 {
		return "", false
	}
	defer pCloseClipboard.Call()
	h, _, _ := pGetClipboardData.Call(cfUnicodeText)
	if h == 0 {
		return "", false
	}
	p, _, _ := pGlobalLock.Call(h)
	if p == 0 {
		return "", false
	}
	defer pGlobalUnlock.Call(h)
	size, _, _ := pGlobalSize.Call(h)
	n := int(size / 2)
	if n > maxClipboardLen {
		n = maxClipboardLen
	}
	u := unsafe.Slice((*uint16)(unsafe.Pointer(p)), n) //nolint:govet
	for i, c := range u {
		if c == 0 {
			u = u[:i]
			break
		}
	}
	return string(utf16.Decode(u)), true
}

func hideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
}

func killTree(pid int) {
	// yt-dlp.exe lance un sous-processus (et ffmpeg) : on tue tout l'arbre
	cmd := exec.Command("taskkill", "/PID", strconv.Itoa(pid), "/T", "/F")
	hideWindow(cmd)
	_ = cmd.Run()
}

func shellOpen(target string) error {
	verb, _ := syscall.UTF16PtrFromString("open")
	file, err := syscall.UTF16PtrFromString(target)
	if err != nil {
		return err
	}
	r, _, _ := pShellExecuteW.Call(0, uintptr(unsafe.Pointer(verb)), uintptr(unsafe.Pointer(file)), 0, 0, 1)
	if r <= 32 {
		return errors.New("impossible d'ouvrir")
	}
	return nil
}

func reveal(file string) error {
	cmd := exec.Command("explorer.exe")
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: `explorer.exe /select,"` + file + `"`}
	return cmd.Start()
}

const pickScript = `
[Console]::OutputEncoding = [Text.Encoding]::UTF8
Add-Type -AssemblyName System.Windows.Forms
$d = New-Object System.Windows.Forms.FolderBrowserDialog
$d.Description = 'Où ranger les vidéos ?'
$d.ShowNewFolderButton = $true
if ($env:CLIPDL_INIT -and (Test-Path -LiteralPath $env:CLIPDL_INIT)) { $d.SelectedPath = $env:CLIPDL_INIT }
$owner = New-Object System.Windows.Forms.Form -Property @{ TopMost = $true }
if ($d.ShowDialog($owner) -eq [System.Windows.Forms.DialogResult]::OK) { Write-Output $d.SelectedPath }
`

func pickFolder(initial string) (string, error) {
	u := utf16.Encode([]rune(pickScript))
	b := make([]byte, len(u)*2)
	for i, c := range u {
		b[2*i], b[2*i+1] = byte(c), byte(c>>8)
	}
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-STA",
		"-ExecutionPolicy", "Bypass", "-EncodedCommand", base64.StdEncoding.EncodeToString(b))
	hideWindow(cmd)
	cmd.Env = append(os.Environ(), "CLIPDL_INIT="+initial)
	out, err := cmd.Output()
	if err != nil {
		return "", errors.New("sélecteur de dossier indisponible")
	}
	s := strings.TrimSpace(strings.TrimPrefix(string(out), "\uFEFF"))
	return s, nil
}

func openAppWindow(u string) { openAppWindowSize(u, 940, 720) }

// ------------------------------------------------------------------ fenetres natives (Tauri)

// KasumiDL-Window.exe (Tauri / WebView2), installe a cote de KasumiDL. "" s'il manque.
func hostExe() string {
	if os.Getenv("KASUMIDL_NO_TAURI") != "" {
		return ""
	}
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	p := filepath.Join(filepath.Dir(exe), "KasumiDL-Window.exe")
	if _, err := os.Stat(p); err != nil {
		return ""
	}
	return p
}

var hostBroken bool // WebView2 absent ou fenetre Tauri en echec : on repasse par le navigateur

// Lance KasumiDL-Window.exe sans attendre. Si elle echoue tout de suite (WebView2 absent…),
// fallback() est appele et on repasse par le navigateur pour la suite.
func runHost(fallback func(), args ...string) bool {
	h := hostExe()
	if h == "" || hostBroken {
		return false
	}
	cmd := exec.Command(h, args...)
	if cmd.Start() != nil {
		hostBroken = true
		return false
	}
	go func() {
		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()
		select {
		case err := <-done: // demande transmise a la fenetre deja ouverte (0) ou echec
			if err != nil {
				hostBroken = true
				if fallback != nil {
					fallback()
				}
			}
		case <-time.After(3 * time.Second): // premiere instance : la fenetre est ouverte
		}
	}()
	return true
}

func hostLabel(u string) (string, bool) {
	switch {
	case strings.Contains(u, "/mini"):
		return "mini", true
	case strings.Contains(u, "/done?id="):
		return "done-" + u[strings.Index(u, "/done?id=")+9:], true
	}
	return "main", false
}

func hostQuit() {
	if h := hostExe(); h != "" {
		_ = exec.Command(h, "--quit").Start()
	}
}

func closeWindow(label string) {
	if h := hostExe(); h != "" {
		_ = exec.Command(h, "--close", label).Start()
	}
}

func openAppWindowSize(u string, w, h int) {
	label, ontop := hostLabel(u)
	args := []string{"--label", label, "--url", u, "--w", strconv.Itoa(w), "--h", strconv.Itoa(h)}
	if ontop {
		args = append(args, "--ontop")
	}
	if label != "main" {
		args = append(args, "--title", map[bool]string{true: "KasumiDL mini", false: "Terminé · KasumiDL"}[label == "mini"])
	}
	if runHost(func() { openEdgeWindow(u, w, h) }, args...) {
		return
	}
	openEdgeWindow(u, w, h)
}

func openEdgeWindow(u string, w, h int) {
	var cands []string
	for _, env := range []string{"ProgramFiles(x86)", "ProgramFiles", "LocalAppData"} {
		if base := os.Getenv(env); base != "" {
			cands = append(cands,
				filepath.Join(base, `Microsoft\Edge\Application\msedge.exe`),
				filepath.Join(base, `Google\Chrome\Application\chrome.exe`),
				filepath.Join(base, `BraveSoftware\Brave-Browser\Application\brave.exe`))
		}
	}
	for _, c := range cands {
		if _, err := os.Stat(c); err == nil {
			cmd := exec.Command(c, "--app="+u, fmt.Sprintf("--window-size=%d,%d", w, h))
			if cmd.Start() == nil {
				brandSoon()
				return
			}
		}
	}
	_ = shellOpen(u) // navigateur par defaut
}

func fatalBox(title, msg string) {
	t, _ := syscall.UTF16PtrFromString(title)
	m, _ := syscall.UTF16PtrFromString(msg)
	pMessageBoxW.Call(0, uintptr(unsafe.Pointer(m)), uintptr(unsafe.Pointer(t)), 0x10)
}

// ------------------------------------------------------------------ v3 : protocole, presse-papiers, extension

var (
	pEmptyClipboard   = user32.NewProc("EmptyClipboard")
	pSetClipboardData = user32.NewProc("SetClipboardData")
	pGlobalAlloc      = kernel32.NewProc("GlobalAlloc")
)

func regSet(path, name, value string) {
	var k uintptr
	sub, _ := syscall.UTF16PtrFromString(path)
	if r, _, _ := pRegCreateKeyExW.Call(hkcu, uintptr(unsafe.Pointer(sub)), 0, 0, 0, 0xF003F, 0,
		uintptr(unsafe.Pointer(&k)), 0); r != 0 {
		return
	}
	defer pRegCloseKey.Call(k)
	n, _ := syscall.UTF16PtrFromString(name)
	v := utf16.Encode([]rune(value + "\x00"))
	pRegSetValueExW.Call(k, uintptr(unsafe.Pointer(n)), 0, 1, uintptr(unsafe.Pointer(&v[0])), uintptr(len(v)*2))
}

// clipdl://… ouvre ClipDL (utilise par l'extension quand l'appli n'est pas lancee)
func ensureProtocol() {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	base := `Software\Classes\clipdl`
	regSet(base, "", "URL:ClipDL")
	regSet(base, "URL Protocol", "")
	regSet(base+`\DefaultIcon`, "", exe+",0")
	regSet(base+`\shell\open\command`, "", `"`+exe+`" "%1"`)
}

func setClipboardText(s string) {
	u := utf16.Encode([]rune(s + "\x00"))
	if r, _, _ := pOpenClipboard.Call(0); r == 0 {
		return
	}
	defer pCloseClipboard.Call()
	pEmptyClipboard.Call()
	h, _, _ := pGlobalAlloc.Call(0x0002, uintptr(len(u)*2)) // GMEM_MOVEABLE
	if h == 0 {
		return
	}
	p, _, _ := pGlobalLock.Call(h)
	if p == 0 {
		return
	}
	copy(unsafe.Slice((*uint16)(unsafe.Pointer(p)), len(u)), u) //nolint:govet
	pGlobalUnlock.Call(h)
	pSetClipboardData.Call(cfUnicodeText, h)
}

func openExtensionsPage() string {
	type br struct{ name, rel, page string }
	list := []br{
		{"Chrome", `Google\Chrome\Application\chrome.exe`, "chrome://extensions/"},
		{"Edge", `Microsoft\Edge\Application\msedge.exe`, "edge://extensions/"},
		{"Brave", `BraveSoftware\Brave-Browser\Application\brave.exe`, "brave://extensions/"},
	}
	for _, b := range list {
		for _, env := range []string{"ProgramFiles", "ProgramFiles(x86)", "LocalAppData"} {
			if base := os.Getenv(env); base != "" {
				p := filepath.Join(base, b.rel)
				if _, err := os.Stat(p); err == nil {
					if exec.Command(p, b.page).Start() == nil {
						return b.name
					}
				}
			}
		}
	}
	return "ton navigateur (tape chrome://extensions dans la barre d'adresse)"
}

func infoBox(title, msg string) {
	t, _ := syscall.UTF16PtrFromString(title)
	m, _ := syscall.UTF16PtrFromString(msg)
	pMessageBoxW.Call(0, uintptr(unsafe.Pointer(m)), uintptr(unsafe.Pointer(t)), 0x40|0x40000|0x10000)
}

// Dossiers Windows (Images, Videos, Musique), meme deplaces dans OneDrive.
var (
	ole32                 = syscall.NewLazyDLL("ole32.dll")
	pSHGetKnownFolderPath = shell32.NewProc("SHGetKnownFolderPath")
	pCoTaskMemFree        = ole32.NewProc("CoTaskMemFree")
)

type guid struct {
	d1     uint32
	d2, d3 uint16
	d4     [8]byte
}

var knownIDs = map[string]guid{
	"images": {0x33E28130, 0x4E1E, 0x4676, [8]byte{0x83, 0x5A, 0x98, 0x39, 0x5C, 0x3B, 0xC3, 0xBB}},
	"videos": {0x18989B1D, 0x99B5, 0x455B, [8]byte{0x84, 0x1C, 0xAB, 0x7C, 0x74, 0xE4, 0xDD, 0xFC}},
	"music":  {0x4BD8D571, 0x6D19, 0x48D3, [8]byte{0xBE, 0x97, 0x42, 0x22, 0x20, 0x08, 0x0E, 0x43}},
	// FOLDERID_Downloads {374DE290-123F-4565-9164-39C4925E467B}
	"downloads": {0x374DE290, 0x123F, 0x4565, [8]byte{0x91, 0x64, 0x39, 0xC4, 0x92, 0x5E, 0x46, 0x7B}},
}

func knownFolder(cat string) string {
	id, ok := knownIDs[cat]
	if !ok {
		return ""
	}
	var p *uint16
	r, _, _ := pSHGetKnownFolderPath.Call(uintptr(unsafe.Pointer(&id)), 0, 0, uintptr(unsafe.Pointer(&p)))
	if r != 0 || p == nil {
		return ""
	}
	defer pCoTaskMemFree.Call(uintptr(unsafe.Pointer(p)))
	n := 0
	for ptr := unsafe.Pointer(p); *(*uint16)(ptr) != 0; ptr = unsafe.Add(ptr, 2) {
		n++
	}
	return string(utf16.Decode(unsafe.Slice(p, n)))
}

// ------------------------------------------------------------------ une seule fenetre

var (
	pEnumWindows              = user32.NewProc("EnumWindows")
	pGetWindowTextW           = user32.NewProc("GetWindowTextW")
	pGetClassNameW            = user32.NewProc("GetClassNameW")
	pGetWindowThreadProcessId = user32.NewProc("GetWindowThreadProcessId")
	pIsWindowVisible          = user32.NewProc("IsWindowVisible")
	pIsIconic                 = user32.NewProc("IsIconic")
	pShowWindow               = user32.NewProc("ShowWindow")
	pSetForegroundWindow      = user32.NewProc("SetForegroundWindow")
	pBringWindowToTop         = user32.NewProc("BringWindowToTop")

	findMu        sync.Mutex
	findFound     uintptr
	findMatch     func(string) bool
	pSetWindowPos = user32.NewProc("SetWindowPos")
	findCB        = syscall.NewCallback(enumFindWindow) // cree une seule fois (nombre de callbacks limite)
)

func enumFindWindow(h, _ uintptr) uintptr {
	if v, _, _ := pIsWindowVisible.Call(h); v == 0 {
		return 1
	}
	var pid uint32
	pGetWindowThreadProcessId.Call(h, uintptr(unsafe.Pointer(&pid)))
	if pid == uint32(os.Getpid()) {
		return 1
	}
	buf := make([]uint16, 256)
	pGetClassNameW.Call(h, uintptr(unsafe.Pointer(&buf[0])), 256)
	if syscall.UTF16ToString(buf) != "Chrome_WidgetWin_1" {
		return 1
	}
	pGetWindowTextW.Call(h, uintptr(unsafe.Pointer(&buf[0])), 256)
	t := syscall.UTF16ToString(buf)
	if findMatch(t) {
		findFound = h
		return 0
	}
	return 1
}

// Remet au premier plan la fenetre ClipDL deja ouverte. false s'il n'y en a pas.
func focusAppWindow() bool {
	if hostExe() != "" && !hostBroken {
		return false // la fenetre Tauri se ramene d'elle-meme au premier plan via openAppWindow
	}
	findMu.Lock()
	defer findMu.Unlock()
	findFound = 0
	findMatch = func(t string) bool {
		return t == "ClipDL" || t == "KasumiDL" || strings.HasPrefix(t, "ClipDL (") || strings.HasPrefix(t, "KasumiDL (")
	}
	pEnumWindows.Call(findCB, 0)
	h := findFound
	if h == 0 {
		return false
	}
	if ic, _, _ := pIsIconic.Call(h); ic != 0 {
		pShowWindow.Call(h, 9) // SW_RESTORE
	} else {
		pShowWindow.Call(h, 5) // SW_SHOW
	}
	pBringWindowToTop.Call(h)
	pSetForegroundWindow.Call(h)
	go brandWindows()
	return true
}

const pickImageScript = `
[Console]::OutputEncoding = [Text.Encoding]::UTF8
Add-Type -AssemblyName System.Windows.Forms
$d = New-Object System.Windows.Forms.OpenFileDialog
$d.Title = 'Choisis une image pour ton thème KasumiDL'
$d.Filter = 'Images (*.jpg;*.jpeg;*.png;*.webp;*.gif)|*.jpg;*.jpeg;*.png;*.webp;*.gif'
$d.InitialDirectory = [Environment]::GetFolderPath('MyPictures')
$owner = New-Object System.Windows.Forms.Form -Property @{ TopMost = $true }
if ($d.ShowDialog($owner) -eq [System.Windows.Forms.DialogResult]::OK) { Write-Output $d.FileName }
`

func pickImageFile() (string, error) {
	u := utf16.Encode([]rune(pickImageScript))
	b := make([]byte, len(u)*2)
	for i, c := range u {
		b[2*i], b[2*i+1] = byte(c), byte(c>>8)
	}
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-STA",
		"-ExecutionPolicy", "Bypass", "-EncodedCommand", base64.StdEncoding.EncodeToString(b))
	hideWindow(cmd)
	out, err := cmd.Output()
	if err != nil {
		return "", errors.New("sélecteur de fichier indisponible")
	}
	return strings.TrimSpace(strings.TrimPrefix(string(out), "\uFEFF")), nil
}

// Garde au premier plan la fenêtre dont le titre commence par prefix (mini-fenêtre).
func keepOnTop(prefix string) bool {
	findMu.Lock()
	defer findMu.Unlock()
	findFound = 0
	findMatch = func(t string) bool { return strings.HasPrefix(t, prefix) }
	pEnumWindows.Call(findCB, 0)
	if findFound == 0 {
		return false
	}
	hwndTopmost := ^uintptr(0)                                           // HWND_TOPMOST = -1
	pSetWindowPos.Call(findFound, hwndTopmost, 0, 0, 0, 0, 0x1|0x2|0x10) // NOSIZE | NOMOVE | NOACTIVATE
	return true
}

func openMiniWindow(host string) {
	openAppWindowSize("http://"+host+"/mini", 380, 300)
	if hostExe() != "" && !hostBroken {
		return // Tauri la garde deja au premier plan
	}
	go func() {
		for i := 0; i < 40 && !keepOnTop("KasumiDL mini"); i++ {
			time.Sleep(250 * time.Millisecond)
		}
	}()
}

func openDoneWindow(host string, id int) {
	openAppWindowSize(fmt.Sprintf("http://%s/done?id=%d", host, id), 460, 270)
	if hostExe() != "" && !hostBroken {
		return
	}
	go func() {
		for i := 0; i < 40 && !keepOnTop("Terminé · "); i++ {
			time.Sleep(250 * time.Millisecond)
		}
	}()
}

// Extinction ou mise en veille du PC (après le compte à rebours de KasumiDL).
func powerAction(what string) {
	var cmd *exec.Cmd
	switch what {
	case "shutdown":
		cmd = exec.Command("shutdown", "/s", "/t", "5", "/c", "KasumiDL : téléchargements terminés")
	case "sleep":
		cmd = exec.Command("powershell", "-NoProfile", "-WindowStyle", "Hidden", "-Command",
			"Add-Type -AssemblyName System.Windows.Forms; [System.Windows.Forms.Application]::SetSuspendState('Suspend', $false, $false)")
	default:
		return
	}
	hideWindow(cmd)
	_ = cmd.Start()
}

// ------------------------------------------------------------------ icône des fenêtres

var (
	pSendMessageTimeoutW = user32.NewProc("SendMessageTimeoutW")
	brandList            []uintptr
	brandCB              = syscall.NewCallback(enumBrand)
)

func enumBrand(h, _ uintptr) uintptr {
	if v, _, _ := pIsWindowVisible.Call(h); v == 0 {
		return 1
	}
	buf := make([]uint16, 256)
	pGetClassNameW.Call(h, uintptr(unsafe.Pointer(&buf[0])), 256)
	if syscall.UTF16ToString(buf) != "Chrome_WidgetWin_1" {
		return 1
	}
	pGetWindowTextW.Call(h, uintptr(unsafe.Pointer(&buf[0])), 256)
	t := syscall.UTF16ToString(buf)
	if t == "KasumiDL" || strings.HasPrefix(t, "KasumiDL (") || strings.HasPrefix(t, "KasumiDL mini") || strings.HasPrefix(t, "Terminé · ") {
		brandList = append(brandList, h)
	}
	return 1
}

// Donne l'icône chibi aux fenêtres KasumiDL (sinon la barre des tâches peut garder un vieux logo du navigateur).
func brandWindows() {
	if trayHicon == 0 && trayBigIcon == 0 {
		return
	}
	findMu.Lock()
	brandList = brandList[:0]
	pEnumWindows.Call(brandCB, 0)
	list := append([]uintptr(nil), brandList...)
	findMu.Unlock()
	for _, h := range list {
		var res uintptr
		if trayHicon != 0 {
			pSendMessageTimeoutW.Call(h, 0x0080, 0, trayHicon, 0x2, 500, uintptr(unsafe.Pointer(&res))) // WM_SETICON, ICON_SMALL
		}
		if trayBigIcon != 0 {
			pSendMessageTimeoutW.Call(h, 0x0080, 1, trayBigIcon, 0x2, 500, uintptr(unsafe.Pointer(&res))) // ICON_BIG
		}
	}
}

// Pendant que les fenêtres s'ouvrent, on repasse plusieurs fois (le navigateur remet son icône au chargement).
func brandSoon() {
	go func() {
		for _, d := range []int{800, 1500, 2500, 4000, 7000} {
			time.Sleep(time.Duration(d) * time.Millisecond)
			brandWindows()
		}
	}()
}

var pGetDiskFreeSpaceExW = kernel32.NewProc("GetDiskFreeSpaceExW")

func diskFree(path string) (int64, error) {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	var free, total, all uint64
	r, _, e := pGetDiskFreeSpaceExW.Call(uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(&free)), uintptr(unsafe.Pointer(&total)), uintptr(unsafe.Pointer(&all)))
	if r == 0 {
		return 0, e
	}
	return int64(free), nil
}

// ------------------------------------------------------------------ compagnons

// openBuddyWindow ouvre la fenêtre transparente des compagnons (coin bas droite « br » ou bas gauche « bl »).
func openBuddyWindow(host, corner string) bool {
	u := fmt.Sprintf("http://%s/buddy?app=dl&corner=%s", host, corner)
	return runHost(nil, "--label", "buddy", "--url", u, "--buddy", "--corner", corner)
}

var pSHQueryUserNotificationState = syscall.NewLazyDLL("shell32.dll").NewProc("SHQueryUserNotificationState")

// fullscreenBusy : un jeu ou une présentation en plein écran (ou l'écran verrouillé) : on ne dérange pas.
func fullscreenBusy() bool {
	var st int32
	if r, _, _ := pSHQueryUserNotificationState.Call(uintptr(unsafe.Pointer(&st))); r != 0 {
		return false
	}
	switch st {
	case 1, 2, 3, 4: // pas présent (verrouillé), occupé (plein écran), Direct3D plein écran, présentation
		return true
	}
	return false
}
