//go:build windows

// ClipDL-Setup : installe ClipDL pour l'utilisateur courant (sans droits admin),
// cree les raccourcis et l'entree "Applications installees" de Windows.
// Copie de lui-meme en uninstall.exe -> desinstallation propre.
package main

import (
	"embed"
	"encoding/base64"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"
)

//go:embed payload/ClipDL.exe
var payload []byte

// Fenêtres natives Tauri (compilées par GitHub Actions ; absentes d'une compilation locale)
//
//go:embed payload
var payloadFS embed.FS

//go:embed app.ico
var appIcon []byte

const (
	appName    = "ClipDL"
	appVersion = "5.1.1"
	uninstKey  = `Software\Microsoft\Windows\CurrentVersion\Uninstall\ClipDL`
	runKey     = `Software\Microsoft\Windows\CurrentVersion\Run`
	title      = "Installation de KasumiDL"
)

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	advapi32 = syscall.NewLazyDLL("advapi32.dll")

	pMessageBoxW     = user32.NewProc("MessageBoxW")
	pSHChangeNotify  = syscall.NewLazyDLL("shell32.dll").NewProc("SHChangeNotify")
	pRegCreateKeyExW = advapi32.NewProc("RegCreateKeyExW")
	pRegSetValueExW  = advapi32.NewProc("RegSetValueExW")
	pRegCloseKey     = advapi32.NewProc("RegCloseKey")
	pRegDeleteTreeW  = advapi32.NewProc("RegDeleteTreeW")
	pRegDeleteKeyW   = advapi32.NewProc("RegDeleteKeyW")
	pRegDeleteValueW = advapi32.NewProc("RegDeleteValueW")
)

const (
	hkcu         = 0x80000001
	keyAllAccess = 0xF003F
	regSZ        = 1
	regDWORD     = 4
	mbOK         = 0x0
	mbOKCancel   = 0x1
	mbYesNo      = 0x4
	mbIconErr    = 0x10
	mbIconQ      = 0x20
	mbIconInfo   = 0x40
	mbTopFg      = 0x40000 | 0x10000
	idOK         = 1
	idYes        = 6
	createNoWin  = 0x08000000
	detachedProc = 0x00000008
)

var relaunch bool

func main() {
	uninstall := strings.EqualFold(filepath.Base(exePath()), "uninstall.exe")
	quiet := false
	for _, a := range os.Args[1:] {
		switch strings.ToLower(a) {
		case "/uninstall", "--uninstall", "-uninstall":
			uninstall = true
		case "/s", "/quiet", "--quiet":
			quiet = true
		case "/update", "--update": // lance par ClipDL lui-meme : silencieux puis relance
			quiet, relaunch = true, true
		}
	}
	if uninstall {
		runUninstall(quiet)
	} else {
		runInstall(quiet)
	}
}

// ------------------------------------------------------------------ chemins

func exePath() string {
	p, _ := os.Executable()
	return p
}

func installDir() string {
	return filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs", appName)
}

func dataDir() string { return filepath.Join(os.Getenv("LOCALAPPDATA"), appName) }

// ------------------------------------------------------------------ installation

func runInstall(quiet bool) {
	dir := installDir()
	appExe := filepath.Join(dir, "ClipDL.exe")
	already := fileExists(appExe)

	if !quiet {
		msg := "Installer KasumiDL sur ce PC ?\n\n" +
			"• Installé pour ton compte, sans droits administrateur\n" +
			"• Raccourcis sur le Bureau et dans le menu Démarrer\n" +
			"• Désinstallable depuis Paramètres > Applications\n\n" +
			"Au premier lancement, KasumiDL télécharge yt-dlp et ffmpeg (1-2 min)."
		if already {
			msg = "KasumiDL est déjà installé.\n\nLe mettre à jour / le réinstaller ?\n(Tes réglages et tes vidéos sont conservés.)"
		}
		if box(msg, mbOKCancel|mbIconQ) != idOK {
			return
		}
	}

	if err := install(dir, appExe); err != nil {
		if !quiet {
			box("L'installation a échoué :\n\n"+err.Error(), mbOK|mbIconErr)
		}
		os.Exit(1)
	}
	registerProtocol(appExe)
	if quiet {
		if relaunch {
			cmd := exec.Command(appExe)
			cmd.Dir = dir
			_ = cmd.Start()
		}
		return
	}
	startup := box("Lancer KasumiDL automatiquement à l'ouverture de ta session ?\n\n"+
		"Il restera discret près de l'horloge et téléchargera les liens X / Instagram / TikTok "+
		"que tu copies, même fenêtre fermée.\n(Modifiable à tout moment dans l'appli.)", mbYesNo|mbIconQ) == idYes
	setRun(appExe, startup)
	ext := box("Installer aussi l'extension pour Chrome / Edge / Brave ?\n\n"+
		"Elle ajoute un bouton « KasumiDL » sur les vidéos, GIF et images (X, Pixiv, Instagram…), "+
		"un menu clic droit MP4 / MKV / GIF / MP3, et connecte automatiquement ton compte Pixiv.", mbYesNo|mbIconQ) == idYes
	if ext {
		cmd := exec.Command(appExe, "--install-extension")
		cmd.Dir = dir
		_ = cmd.Start()
		app := exec.Command(appExe)
		app.Dir = dir
		_ = app.Start()
		return
	}
	if box("KasumiDL est installé !\n\nLe lancer maintenant ?", mbYesNo|mbIconInfo) == idYes {
		cmd := exec.Command(appExe)
		cmd.Dir = dir
		_ = cmd.Start()
	}
}

func install(dir, appExe string) error {
	if relaunch {
		time.Sleep(1500 * time.Millisecond) // laisse ClipDL se fermer tout seul
	}
	killApp()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := writeFileRetry(appExe, payload); err != nil {
		return errors.New("impossible d'écrire ClipDL.exe (" + err.Error() + ")")
	}
	if win, err := payloadFS.ReadFile("payload/KasumiDL-Window.exe"); err == nil && len(win) > 0 {
		_ = writeFileRetry(filepath.Join(dir, "KasumiDL-Window.exe"), win)
	}
	// copie de l'installateur = desinstalleur
	uninst := filepath.Join(dir, "uninstall.exe")
	if !strings.EqualFold(filepath.Clean(exePath()), filepath.Clean(uninst)) {
		if self, err := os.ReadFile(exePath()); err == nil {
			_ = writeFileRetry(uninst, self)
		}
	}
	// icone dans un fichier a part (et nom unique par version) : Windows ne peut pas
	// resservir une vieille icone de son cache pour les raccourcis
	ico := filepath.Join(dir, "KasumiDL-"+appVersion+".ico")
	if old, _ := filepath.Glob(filepath.Join(dir, "KasumiDL-*.ico")); len(old) > 0 {
		for _, f := range old {
			if f != ico {
				_ = os.Remove(f)
			}
		}
	}
	_ = os.WriteFile(ico, appIcon, 0o644)
	if err := runPS(shortcutScript, map[string]string{"CLIPDL_EXE": appExe, "CLIPDL_DIR": dir, "CLIPDL_ICO": ico}); err != nil {
		return errors.New("impossible de créer les raccourcis")
	}
	refreshIcons()
	return registerUninstall(dir, appExe, uninst)
}

func writeFileRetry(path string, data []byte) error {
	tmp := path + ".new"
	if err := os.WriteFile(tmp, data, 0o755); err != nil {
		return err
	}
	var err error
	for i := 0; i < 10; i++ { // le fichier peut etre encore verrouille quelques instants
		_ = os.Remove(path)
		if err = os.Rename(tmp, path); err == nil {
			return nil
		}
		time.Sleep(300 * time.Millisecond)
	}
	_ = os.Remove(tmp)
	return err
}

func registerUninstall(dir, appExe, uninst string) error {
	var k uintptr
	sub, _ := syscall.UTF16PtrFromString(uninstKey)
	r, _, _ := pRegCreateKeyExW.Call(hkcu, uintptr(unsafe.Pointer(sub)), 0, 0, 0, keyAllAccess, 0,
		uintptr(unsafe.Pointer(&k)), 0)
	if r != 0 {
		return errors.New("registre inaccessible")
	}
	defer pRegCloseKey.Call(k)
	size := uint32(len(payload)/1024) + 200*1024 // + yt-dlp/ffmpeg (~200 Mo)
	strs := [][2]string{
		{"DisplayName", "KasumiDL"},
		{"DisplayVersion", appVersion},
		{"Publisher", "KasumiDL"},
		{"DisplayIcon", appExe + ",0"},
		{"InstallLocation", dir},
		{"UninstallString", `"` + uninst + `" /uninstall`},
		{"QuietUninstallString", `"` + uninst + `" /uninstall /quiet`},
		{"Comments", "Télécharge vidéos et GIF (X, Instagram, TikTok, Pixiv…)"},
		{"InstallDate", time.Now().Format("20060102")},
	}
	for _, s := range strs {
		setString(k, s[0], s[1])
	}
	setDWORD(k, "NoModify", 1)
	setDWORD(k, "NoRepair", 1)
	setDWORD(k, "EstimatedSize", size)
	return nil
}

func setString(k uintptr, name, val string) {
	n, _ := syscall.UTF16PtrFromString(name)
	v := utf16.Encode([]rune(val + "\x00"))
	pRegSetValueExW.Call(k, uintptr(unsafe.Pointer(n)), 0, regSZ,
		uintptr(unsafe.Pointer(&v[0])), uintptr(len(v)*2))
}

func setDWORD(k uintptr, name string, val uint32) {
	n, _ := syscall.UTF16PtrFromString(name)
	pRegSetValueExW.Call(k, uintptr(unsafe.Pointer(n)), 0, regDWORD, uintptr(unsafe.Pointer(&val)), 4)
}

func registerProtocol(appExe string) {
	set := func(path, name, val string) {
		var k uintptr
		sub, _ := syscall.UTF16PtrFromString(path)
		if r, _, _ := pRegCreateKeyExW.Call(hkcu, uintptr(unsafe.Pointer(sub)), 0, 0, 0, keyAllAccess, 0,
			uintptr(unsafe.Pointer(&k)), 0); r != 0 {
			return
		}
		defer pRegCloseKey.Call(k)
		setString(k, name, val)
	}
	base := `Software\Classes\clipdl`
	set(base, "", "URL:ClipDL")
	set(base, "URL Protocol", "")
	set(base+`\DefaultIcon`, "", appExe+",0")
	set(base+`\shell\open\command`, "", `"`+appExe+`" "%1"`)
}

func setRun(appExe string, on bool) {
	var k uintptr
	sub, _ := syscall.UTF16PtrFromString(runKey)
	if r, _, _ := pRegCreateKeyExW.Call(hkcu, uintptr(unsafe.Pointer(sub)), 0, 0, 0, keyAllAccess, 0,
		uintptr(unsafe.Pointer(&k)), 0); r != 0 {
		return
	}
	defer pRegCloseKey.Call(k)
	if on {
		setString(k, appName, `"`+appExe+`" --startup`)
	} else {
		n, _ := syscall.UTF16PtrFromString(appName)
		pRegDeleteValueW.Call(k, uintptr(unsafe.Pointer(n)))
	}
}

// ------------------------------------------------------------------ desinstallation

func runUninstall(quiet bool) {
	if !quiet {
		if box("Désinstaller KasumiDL ?\n\nTes vidéos déjà téléchargées ne seront PAS supprimées.", mbYesNo|mbIconQ) != idYes {
			return
		}
	}
	killApp()
	setRun("", false)
	if proto, _ := syscall.UTF16PtrFromString(`Software\Classes\clipdl`); proto != nil {
		pRegDeleteTreeW.Call(hkcu, uintptr(unsafe.Pointer(proto)))
		pRegDeleteKeyW.Call(hkcu, uintptr(unsafe.Pointer(proto)))
	}
	_ = runPS(removeShortcutsScript, nil)

	sub, _ := syscall.UTF16PtrFromString(uninstKey)
	if r, _, _ := pRegDeleteTreeW.Call(hkcu, uintptr(unsafe.Pointer(sub))); r == 0 {
		pRegDeleteKeyW.Call(hkcu, uintptr(unsafe.Pointer(sub)))
	}
	_ = os.RemoveAll(dataDir()) // yt-dlp, ffmpeg, reglages

	dir := installDir()
	_ = os.Remove(filepath.Join(dir, "ClipDL.exe"))
	_ = os.Remove(filepath.Join(dir, "KasumiDL-Window.exe"))
	if !quiet {
		box("KasumiDL a été désinstallé.", mbOK|mbIconInfo)
	}
	// uninstall.exe tourne encore : un cmd detache supprime le dossier juste apres notre sortie
	cmd := exec.Command("cmd.exe")
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CmdLine:       `cmd.exe /c ping 127.0.0.1 -n 3 >nul & rmdir /s /q "` + dir + `"`,
		HideWindow:    true,
		CreationFlags: createNoWin | detachedProc,
	}
	_ = cmd.Start()
}

// ------------------------------------------------------------------ utilitaires

func killApp() {
	// /T : ferme aussi yt-dlp/ffmpeg lances par ClipDL
	for _, im := range []string{"ClipDL.exe", "KasumiDL-Window.exe"} {
		cmd := exec.Command("taskkill", "/IM", im, "/T", "/F")
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWin}
		_ = cmd.Run()
	}
	time.Sleep(400 * time.Millisecond)
}

// Demande a l'Explorateur de recharger les icones (raccourcis du Bureau et du menu Demarrer).
func refreshIcons() {
	pSHChangeNotify.Call(0x08000000, 0, 0, 0) // SHCNE_ASSOCCHANGED
	cmd := exec.Command("ie4uinit.exe", "-show")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWin}
	_ = cmd.Run()
}

func fileExists(p string) bool { _, err := os.Stat(p); return err == nil }

func box(msg string, flags uintptr) int {
	t, _ := syscall.UTF16PtrFromString(title)
	m, _ := syscall.UTF16PtrFromString(msg)
	r, _, _ := pMessageBoxW.Call(0, uintptr(unsafe.Pointer(m)), uintptr(unsafe.Pointer(t)), flags|mbTopFg)
	return int(r)
}

const shortcutScript = `
$ErrorActionPreference = 'Stop'
$ws = New-Object -ComObject WScript.Shell
$dirs = @([Environment]::GetFolderPath('Desktop'), [Environment]::GetFolderPath('Programs'))
foreach ($d in $dirs) {
  if (-not $d) { continue }
  Remove-Item -LiteralPath (Join-Path $d 'ClipDL.lnk') -Force -ErrorAction SilentlyContinue
  $s = $ws.CreateShortcut((Join-Path $d 'KasumiDL.lnk'))
  $s.TargetPath = $env:CLIPDL_EXE
  $s.WorkingDirectory = $env:CLIPDL_DIR
  $s.IconLocation = "$($env:CLIPDL_ICO),0"
  $s.Description = 'Télécharger des vidéos X, Instagram et TikTok'
  $s.Save()
}
`

const removeShortcutsScript = `
foreach ($d in @([Environment]::GetFolderPath('Desktop'), [Environment]::GetFolderPath('Programs'))) {
  if ($d) {
    Remove-Item -LiteralPath (Join-Path $d 'ClipDL.lnk') -Force -ErrorAction SilentlyContinue
    Remove-Item -LiteralPath (Join-Path $d 'KasumiDL.lnk') -Force -ErrorAction SilentlyContinue
  }
}
`

func runPS(script string, env map[string]string) error {
	u := utf16.Encode([]rune(script))
	b := make([]byte, len(u)*2)
	for i, c := range u {
		b[2*i], b[2*i+1] = byte(c), byte(c>>8)
	}
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass",
		"-EncodedCommand", base64.StdEncoding.EncodeToString(b))
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWin}
	cmd.Env = os.Environ()
	for k, v := range env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	return cmd.Run()
}
