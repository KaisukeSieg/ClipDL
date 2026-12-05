package main

// Compagnons : Béatrix et Kasumi en chibi, animées au coin de l'écran à chaque moment important
// (téléchargement lancé, terminé, échec, file de nuit, mise à jour…), avec onomatopées et petits sons.
//
// La page buddy.html tourne dans une fenêtre transparente de KasumiDL-Window.exe (les clics passent au travers).
// Les scènes lui arrivent par /api/buddy (flux d'évènements). Les poses viennent du dossier « chibis »
// (fichiers nommés comme dans le PDF de prompts) ; s'il en manque, la page montre l'image duo de base.

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

//go:embed buddy.html
var buddyHTML []byte

//go:embed buddy-base.png
var buddyBase []byte

type buddyHub struct {
	subs    map[chan []byte]struct{}
	last    map[string]time.Time
	open    bool   // fenêtre des compagnons ouverte
	corner  string // coin utilisé à l'ouverture
	batch   int    // téléchargements terminés depuis que la file s'est vidée
	lastUpd string
	diskMsg bool
	startAt time.Time
}

var poseName = regexp.MustCompile(`^[a-z0-9-]{3,40}$`)

func (a *App) chibiDir() string { return filepath.Join(a.dataDir, "chibis") }

func (a *App) buddyRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/buddy", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(buddyHTML)
	})
	mux.HandleFunc("/buddy/base.png", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(buddyBase)
	})
	mux.HandleFunc("/buddy/pose/", func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/buddy/pose/"), ".png")
		if !poseName.MatchString(name) {
			http.NotFound(w, r)
			return
		}
		b, err := os.ReadFile(filepath.Join(a.chibiDir(), name+".png"))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", "no-cache")
		_, _ = w.Write(b)
	})
	mux.HandleFunc("/api/buddy", func(w http.ResponseWriter, r *http.Request) {
		fl, ok := w.(http.Flusher)
		if !ok {
			http.Error(w, "no stream", 500)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-store")
		ch := make(chan []byte, 8)
		a.mu.Lock()
		a.buddy.subs[ch] = struct{}{}
		a.mu.Unlock()
		defer func() {
			a.mu.Lock()
			delete(a.buddy.subs, ch)
			a.mu.Unlock()
		}()
		_, _ = io.WriteString(w, "retry: 2000\n\n")
		fl.Flush()
		ping := time.NewTicker(20 * time.Second)
		defer ping.Stop()
		for {
			select {
			case <-r.Context().Done():
				return
			case m := <-ch:
				fmt.Fprintf(w, "data: %s\n\n", m)
				fl.Flush()
			case <-ping.C:
				_, _ = io.WriteString(w, ": ping\n\n")
				fl.Flush()
			}
		}
	})
}

// buddyActive : les compagnons peuvent jouer une scène (réglage activé et fenêtre ouverte).
func (a *App) buddyActiveLocked() bool {
	return a.cfg.Buddy && (a.buddy.open || os.Getenv("CLIPDL_BUDDY_TEST") != "")
}

// buddyEmit envoie une scène à la fenêtre des compagnons. minGap : délai minimal entre deux scènes identiques.
func (a *App) buddyEmit(id string, data map[string]any, minGap time.Duration) {
	a.mu.Lock()
	if !a.buddyActiveLocked() || len(a.buddy.subs) == 0 {
		a.mu.Unlock()
		return
	}
	if t, ok := a.buddy.last[id]; ok && time.Since(t) < minGap {
		a.mu.Unlock()
		return
	}
	a.buddy.last[id] = time.Now()
	sfx, sound, vol := a.cfg.BuddySfx, a.cfg.BuddySound, a.cfg.BuddyVolume
	a.mu.Unlock()
	if fullscreenBusy() { // jeu ou présentation en plein écran : on ne dérange pas
		return
	}
	if sound && tunesPlaying() { // la musique de KasumiTunes passe : pas de son par-dessus
		sound = false
	}
	if data == nil {
		data = map[string]any{}
	}
	b, _ := json.Marshal(map[string]any{"id": id, "data": data, "cfg": map[string]any{"sfx": sfx, "sound": sound, "volume": vol}})
	a.mu.Lock()
	for ch := range a.buddy.subs {
		select {
		case ch <- b:
		default:
		}
	}
	a.mu.Unlock()
}

// tunesPlaying : KasumiTunes joue de la musique en ce moment (demande rapide à son petit serveur local).
func tunesPlaying() bool {
	c := &http.Client{Timeout: 250 * time.Millisecond}
	req, err := http.NewRequest("GET", "http://127.0.0.1:13091/api/state", nil)
	if err != nil {
		return false
	}
	req.Host = "127.0.0.1:13091"
	res, err := c.Do(req)
	if err != nil {
		return false
	}
	defer res.Body.Close()
	var v struct {
		Track struct {
			Playing bool `json:"playing"`
		} `json:"track"`
	}
	_ = json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&v)
	return v.Track.Playing
}

// buddySync ouvre / ferme / replace la fenêtre selon les réglages.
func (a *App) buddySync() {
	a.mu.Lock()
	want, corner, open, cur := a.cfg.Buddy, a.cfg.BuddyCorner, a.buddy.open, a.buddy.corner
	host := a.host
	a.mu.Unlock()
	if hostExe() == "" {
		return
	}
	switch {
	case want && (!open || cur != corner):
		if open {
			closeWindow("buddy")
			time.Sleep(400 * time.Millisecond)
		}
		if openBuddyWindow(host, corner) {
			a.mu.Lock()
			a.buddy.open, a.buddy.corner = true, corner
			a.mu.Unlock()
		}
	case !want && open:
		closeWindow("buddy")
		a.mu.Lock()
		a.buddy.open = false
		a.mu.Unlock()
	}
}

// buddyLoop : ouvre la fenêtre, dit bonjour, puis surveille les téléchargements (départ, vitesse, gros fichiers).
func (a *App) buddyLoop() {
	time.Sleep(1500 * time.Millisecond)
	a.buddySync()
	time.Sleep(2500 * time.Millisecond)
	a.buddyEmit("dl.hello", nil, time.Hour)
	a.mu.Lock()
	upgraded := a.cfg.SeenVersion != appVersion
	if upgraded {
		a.cfg.SeenVersion = appVersion
		a.saveConfigLocked()
	}
	a.mu.Unlock()
	if upgraded { // première ouverture après une mise à jour
		go func() {
			time.Sleep(5 * time.Second)
			a.buddyEmit("dl.updated", map[string]any{"version": appVersion}, 0)
		}()
	}
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for range tick.C {
		type ev struct {
			id   string
			data map[string]any
			gap  time.Duration
		}
		var evs []ev
		a.mu.Lock()
		active := 0
		for _, j := range a.jobs {
			if j.Status != "running" {
				continue
			}
			active++
			name := j.Title
			if name == "" {
				name = filepath.Base(j.URL)
			}
			if !j.buddyStart {
				j.buddyStart = true
				evs = append(evs, ev{"dl.start", map[string]any{"name": name}, 6 * time.Second})
			}
			if !j.buddyFast && j.Speed > 10<<20 {
				j.buddyFast = true
				evs = append(evs, ev{"dl.fast", map[string]any{"name": name, "speed": humanSpeed(j.Speed)}, 30 * time.Second})
			}
			if !j.buddyBig && j.Size > 1<<30 {
				j.buddyBig = true
				evs = append(evs, ev{"dl.big", map[string]any{"name": name, "size": humanSize(j.Size)}, 20 * time.Second})
			}
		}
		if active == 0 {
			pending := false
			for _, j := range a.jobs {
				if j.Status == "pending" {
					pending = true
					break
				}
			}
			if !pending {
				a.buddy.batch = 0
			}
		}
		a.mu.Unlock()
		for _, e := range evs {
			a.buddyEmit(e.id, e.data, e.gap)
		}
	}
}

// buddyFinished : scène de fin d'un téléchargement (appelée par finish, sans verrou).
func (a *App) buddyFinished(j *Job, status string) {
	a.mu.Lock()
	name := j.Title
	if name == "" && j.Target != "" {
		name = filepath.Base(j.Target)
	}
	if name == "" {
		name = j.URL
	}
	kind, errMsg := j.Kind, j.Err
	remaining := 0
	for _, x := range a.jobs {
		if x.Status == "running" || x.Status == "pending" {
			remaining++
		}
	}
	if status == "done" {
		a.buddy.batch++
		a.cfg.DoneTotal++
	}
	batch, total := a.buddy.batch, a.cfg.DoneTotal
	if status == "done" {
		a.saveConfigLocked()
	}
	free := cachedDiskFree(a.cfg.OutDir)
	lowDisk := free >= 0 && free < 5<<30 && !a.buddy.diskMsg
	if lowDisk {
		a.buddy.diskMsg = true
	}
	a.mu.Unlock()
	switch status {
	case "error":
		if len([]rune(errMsg)) > 70 {
			errMsg = string([]rune(errMsg)[:68]) + "…"
		}
		a.buddyEmit("dl.error", map[string]any{"name": name, "err": errMsg}, 3*time.Second)
	case "done":
		milestones := map[int]bool{50: true, 100: true, 250: true, 500: true, 1000: true, 2500: true, 5000: true, 10000: true}
		switch {
		case milestones[total]:
			a.buddyEmit("dl.milestone", map[string]any{"count": total}, 0)
		case remaining == 0 && batch >= 2:
			a.buddyEmit("dl.alldone", map[string]any{"name": name, "count": batch}, 0)
		case kind == "model":
			a.buddyEmit("dl.model", map[string]any{"name": name}, 0)
		default:
			a.buddyEmit("dl.done", map[string]any{"name": name}, 1500*time.Millisecond)
		}
		if lowDisk {
			a.buddyEmit("dl.disk", map[string]any{"free": humanSize(free)}, time.Hour)
		}
	}
}

func humanSize(n int64) string {
	switch {
	case n >= 1<<30:
		return strings.Replace(fmt.Sprintf("%.2f Go", float64(n)/(1<<30)), ".", ",", 1)
	case n >= 1<<20:
		return strings.Replace(fmt.Sprintf("%.1f Mo", float64(n)/(1<<20)), ".", ",", 1)
	}
	return fmt.Sprintf("%d Ko", n>>10)
}

func humanSpeed(b float64) string { return humanSize(int64(b)) + "/s" }
