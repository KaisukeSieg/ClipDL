package main

// Mises a jour : ClipDL regarde les Releases GitHub (windows-vX.Y.Z) et s'installe en un clic.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

var releasesAPI = envOr("CLIPDL_RELEASES_API", "https://api.github.com/repos/KaisukeSieg/KasumiDL/releases?per_page=30")

// Ancien nom du dépôt : GitHub redirige après un renommage, mais on garde les deux au cas où.
var releasesAPIOld = envOr("CLIPDL_RELEASES_API_OLD", "https://api.github.com/repos/KaisukeSieg/ClipDL/releases?per_page=30")

type UpdateInfo struct {
	Version string  `json:"version"`
	Notes   string  `json:"notes"`
	Page    string  `json:"page"`
	State   string  `json:"state"` // available | downloading | installing | error
	Pct     float64 `json:"pct"`
	Err     string  `json:"err"`
	url     string
}

// "3.10.0" > "3.9.2"
func newerVersion(a, b string) bool {
	pa, pb := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(pa) || i < len(pb); i++ {
		var x, y int
		if i < len(pa) {
			x, _ = strconv.Atoi(pa[i])
		}
		if i < len(pb) {
			y, _ = strconv.Atoi(pb[i])
		}
		if x != y {
			return x > y
		}
	}
	return false
}

func (a *App) updateLoop() {
	time.Sleep(15 * time.Second)
	for {
		a.mu.Lock()
		auto := a.cfg.AutoCheck
		a.mu.Unlock()
		if auto {
			_ = a.checkUpdate(false)
			a.maybeAutoInstall()
		}
		time.Sleep(6 * time.Hour)
	}
}

// Cherche une version plus recente. manual = demande explicite (message meme si a jour).
func (a *App) checkUpdate(manual bool) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	body, err := fetchBytes(ctx, releasesAPI, map[string]string{"Accept": "application/vnd.github+json"}, 4<<20)
	if err != nil && strings.Contains(err.Error(), "HTTP 404") {
		body, err = fetchBytes(ctx, releasesAPIOld, map[string]string{"Accept": "application/vnd.github+json"}, 4<<20)
	}
	if err != nil {
		a.updLog("verification : %v", err)
		return err
	}
	var rels []struct {
		Tag    string `json:"tag_name"`
		Name   string `json:"name"`
		Body   string `json:"body"`
		Page   string `json:"html_url"`
		Draft  bool   `json:"draft"`
		Prerel bool   `json:"prerelease"`
		Assets []struct {
			Name string `json:"name"`
			URL  string `json:"browser_download_url"`
		} `json:"assets"`
	}
	if err := json.Unmarshal(body, &rels); err != nil {
		return err
	}
	best, bestURL, notes, page := "", "", "", ""
	for _, r := range rels {
		if r.Draft || r.Prerel || !strings.HasPrefix(r.Tag, "windows-v") {
			continue
		}
		v := strings.TrimPrefix(r.Tag, "windows-v")
		if best != "" && !newerVersion(v, best) {
			continue
		}
		for _, as := range r.Assets {
			if strings.EqualFold(as.Name, "ClipDL-Setup.exe") {
				best, bestURL, notes, page = v, as.URL, r.Body, r.Page
			}
		}
	}
	if best == "" || !newerVersion(best, appVersion) {
		if manual {
			trayNotify("KasumiDL est à jour ✓", "Tu as déjà la dernière version ("+appVersion+").")
		}
		return nil
	}
	a.mu.Lock()
	already := a.upd != nil && a.upd.Version == best
	if !already {
		a.upd = &UpdateInfo{Version: best, Notes: notes, Page: page, State: "available", url: bestURL}
		if a.buddy.lastUpd != best {
			a.buddy.lastUpd = best
			go a.buddyEmit("dl.update", map[string]any{"version": best}, time.Hour)
		}
	}
	a.mu.Unlock()
	a.notify()
	if !already || manual {
		trayNotify("Mise à jour disponible ✨", "KasumiDL "+best+" est prêt. Ouvre KasumiDL pour l'installer en un clic.")
	}
	return nil
}

// Journal des mises a jour (%LOCALAPPDATA%\ClipDL\update.log) pour comprendre un echec.
func (a *App) updLog(format string, args ...any) {
	f, err := os.OpenFile(filepath.Join(a.dataDir, "update.log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "%s v%s "+format+"\n", append([]any{time.Now().Format("2006-01-02 15:04:05"), appVersion}, args...)...)
}

func (a *App) installUpdate() {
	a.mu.Lock()
	u := a.upd
	if u == nil || u.State == "downloading" || u.State == "installing" {
		a.mu.Unlock()
		return
	}
	u.State, u.Pct, u.Err = "downloading", 0, ""
	a.mu.Unlock()
	a.notify()

	fail := func(err error) {
		a.updLog("echec : %v", err)
		a.mu.Lock()
		u.State, u.Err = "error", err.Error()
		a.mu.Unlock()
		a.notify()
	}
	dst := filepath.Join(a.dataDir, "ClipDL-Setup-update.exe")
	var err error
	for attempt := 0; attempt < 2; attempt++ {
		if attempt > 0 { // lien perime ? on relit la page des versions et on reessaie
			_ = a.checkUpdate(false)
			a.mu.Lock()
			if a.upd != nil && a.upd.url != "" {
				u.url, u.Version = a.upd.url, a.upd.Version
			}
			a.mu.Unlock()
		}
		a.mu.Lock()
		url := u.url
		a.mu.Unlock()
		a.updLog("telechargement de %s", url)
		err = download(context.Background(), url, dst, nil, func(p float64) {
			a.mu.Lock()
			u.Pct = p
			a.mu.Unlock()
			a.notify()
		})
		if err == nil {
			break
		}
		a.updLog("essai %d : %v", attempt+1, err)
	}
	if err != nil {
		fail(err)
		return
	}
	if st, err := os.Stat(dst); err != nil || st.Size() < 1<<20 {
		fail(errors.New("fichier de mise à jour incomplet"))
		return
	}
	a.mu.Lock()
	u.State = "installing"
	for _, j := range a.jobs { // on arrete proprement les telechargements en cours
		if j.cmd != nil && j.cmd.Process != nil {
			killTree(j.cmd.Process.Pid)
		}
	}
	a.mu.Unlock()
	a.notify()
	a.updLog("installation de la v%s", u.Version)
	time.Sleep(700 * time.Millisecond) // laisse la fenetre afficher "Installation…"
	cmd := exec.Command(dst, "/update")
	if err := cmd.Start(); err != nil {
		fail(err)
		return
	}
	trayRemove()
	os.Exit(0) // l'installateur remplace ClipDL puis le relance
}
