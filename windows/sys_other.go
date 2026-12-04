//go:build !windows

package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
)

// Versions minimales hors Windows (utilisees pour les tests).

func clipboardSeq() uint32              { return 0 }
func clipboardText() (string, bool)     { return "", false }
func hideWindow(cmd *exec.Cmd)          {}
func killTree(pid int)                  { p, _ := os.FindProcess(pid); _ = p.Kill() }
func shellOpen(t string) error          { return exec.Command("xdg-open", t).Start() }
func reveal(f string) error             { return shellOpen(filepath.Dir(f)) }
func pickFolder(string) (string, error) { return "", errors.New("non disponible ici") }
func fatalBox(title, msg string)        { fmt.Fprintln(os.Stderr, title+": "+msg) }
func openAppWindow(u string) {
	if exec.Command("google-chrome", "--app="+u).Start() != nil {
		_ = shellOpen(u)
	}
}

func startupSupported() bool     { return false }
func startupEnabled() bool       { return false }
func setStartup(bool) error      { return errors.New("non disponible ici") }
func runTray(*App)               {}
func trayNotify(string, string)  {}
func trayRemove()                {}
func setHotkey(bool)             {}
func openMiniWindow(h string)    { openAppWindow("http://" + h + "/mini") }
func openDoneWindow(string, int) {}
func hostQuit()                  {}
func closeWindow(string)         {}
func powerAction(what string)    { fmt.Fprintln(os.Stderr, "power:", what) }
func setNotifySound(bool)        {}

func ensureProtocol()            {}
func setClipboardText(string)    {}
func openExtensionsPage() string { return "ton navigateur" }
func infoBox(title, msg string)  { fmt.Fprintln(os.Stderr, title+": "+msg) }

func knownFolder(cat string) string {
	home, _ := os.UserHomeDir()
	m := map[string]string{"images": "Pictures", "videos": "Videos", "music": "Music", "downloads": "Downloads"}
	if n, ok := m[cat]; ok && home != "" {
		return filepath.Join(home, n)
	}
	return ""
}

func focusAppWindow() bool { return false }

func pickImageFile() (string, error) {
	if p := os.Getenv("CLIPDL_TEST_IMAGE"); p != "" {
		return p, nil
	}
	return "", errors.New("non disponible ici")
}

func diskFree(path string) (int64, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0, err
	}
	return int64(st.Bavail) * int64(st.Bsize), nil
}

func openBuddyWindow(string, string) bool { return false }

func fullscreenBusy() bool { return false }

func hostExe() string { return "" }
