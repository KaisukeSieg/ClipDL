package main

// v3.8 : section Paramètres (qualité, téléchargements simultanés, sites surveillés, historique,
// raccourci clavier, notifications, mises à jour automatiques, maintenance…).

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	maxWorkers = 5
	historyMax = 300
)

// Valeurs par défaut de tous les réglages.
func defaultConfig() Config {
	home, _ := os.UserHomeDir()
	return Config{
		OutDir:        filepath.Join(home, "Downloads", "KasumiDL"),
		Watch:         true,
		Gif:           true,
		Sort:          "type",
		SortRoot:      "windows",
		SortSite:      true,
		Background:    true,
		NotifyDetect:  true,
		DefaultFormat: "auto",
		Mp3Quality:    "best",
		EmbedMeta:     true,
		Mp3Cover:      true,
		GifMaxSec:     60,
		GifWidth:      960,
		GifFps:        30,
		Parallel:      2,
		PlaylistMax:   30,
		NameTmpl:      "author",
		WatchSites:    defaultWatchSites(),
		Hotkey:        true,
		NotifyDone:    true,
		NotifyError:   true,
		KeepHistory:   true,
		SkipDupes:     true,
		AutoCheck:     true,
		UIScale:       100,
		BgDim:         50,
		Blur:          14,
		Motion:        true,
		Buddy:         true,
		BuddySfx:      "melange",
		BuddySound:    true,
		BuddyVolume:   60,
		BuddyCorner:   "br",
		Connections:   8,
		Capture:       true,
		CaptureMinMB:  1,
		CaptureSkip:   "",
		DoneWindow:    true,
		GGUFQuant:     "Q4_K_M",
		VerifyHash:    true,
		NightStart:    "01:00",
		NightEnd:      "07:00",
	}
}

// Ramène chaque réglage dans les valeurs permises (fichier modifié à la main, ancienne version…).
func sanitizeConfig(c *Config) {
	d := defaultConfig()
	pick := func(v *string, allowed ...string) {
		for _, x := range allowed {
			if *v == x {
				return
			}
		}
		*v = allowed[0]
	}
	pickInt := func(v *int, def int, allowed ...int) {
		for _, x := range allowed {
			if *v == x {
				return
			}
		}
		*v = def
	}
	clamp := func(v *int, lo, hi int) {
		if *v < lo {
			*v = lo
		}
		if *v > hi {
			*v = hi
		}
	}
	if c.OutDir == "" {
		c.OutDir = d.OutDir
	}
	pick(&c.Sort, "type", "site")
	pick(&c.SortRoot, "windows", "clipdl")
	pick(&c.BuddySfx, "melange", "manga", "comics", "none")
	pick(&c.BuddyCorner, "br", "bl")
	clamp(&c.BuddyVolume, 0, 100)
	pick(&c.DefaultFormat, "auto", "mp4", "mkv", "gif", "mp3")
	pick(&c.Mp3Quality, "best", "320", "192", "128")
	pick(&c.NameTmpl, "author", "title", "date")
	pickInt(&c.MaxHeight, 0, 0, 2160, 1440, 1080, 720, 480)
	pickInt(&c.GifMaxSec, 60, 10, 20, 30, 60, 120)
	pickInt(&c.GifWidth, 960, 0, 480, 640, 960)
	pickInt(&c.GifFps, 30, 0, 15, 24, 30)
	pickInt(&c.RateLimit, 0, 0, 1, 2, 5, 10, 20, 50)
	pickInt(&c.PlaylistMax, 30, 0, 10, 30, 100)
	pickInt(&c.UIScale, 100, 90, 100, 110, 125)
	clamp(&c.Parallel, 1, maxWorkers)
	pickInt(&c.Connections, 8, 1, 2, 4, 8, 16, 32)
	pickInt(&c.CaptureMinMB, 1, 0, 1, 5, 10, 50)
	pickInt(&c.NightRate, 0, 0, 1, 2, 5, 10, 20, 50)
	pick(&c.GGUFQuant, "Q4_K_M", "Q4_K_S", "Q5_K_M", "Q6_K", "Q8_0", "IQ4_XS", "Q3_K_M", "F16")
	pick(&c.NightAfter, "", "sleep", "shutdown")
	if _, ok := parseHM(c.NightStart); !ok {
		c.NightStart = d.NightStart
	}
	if _, ok := parseHM(c.NightEnd); !ok {
		c.NightEnd = d.NightEnd
	}
	c.CaptureSkip = strings.ToLower(strings.TrimSpace(c.CaptureSkip))
	c.HFToken, c.CivitaiToken = strings.TrimSpace(c.HFToken), strings.TrimSpace(c.CivitaiToken)
	c.ComfyDir, c.LMStudioDir = strings.TrimSpace(c.ComfyDir), strings.TrimSpace(c.LMStudioDir)
	clamp(&c.BgDim, 0, 100)
	clamp(&c.Blur, 0, 30)
	if !validBrowser(c.Cookies) {
		c.Cookies = ""
	}
	c.Proxy = strings.TrimSpace(c.Proxy)
	c.ExtraArgs = strings.TrimSpace(c.ExtraArgs)
	known := map[string]bool{}
	for _, g := range watchGroups {
		known[g.ID] = true
	}
	ws := c.WatchSites[:0:0]
	for _, id := range c.WatchSites {
		if known[id] {
			ws = append(ws, id)
		}
	}
	c.WatchSites = ws
	if c.AudioOnly { // ancien interrupteur « MP3 » -> format par défaut
		c.DefaultFormat, c.AudioOnly = "mp3", false
	}
}

// Réglages qu'on ne modifie pas via /api/config (comptes, thèmes perso, état interne…).
var protectedKeys = map[string]bool{
	"seenVersion": true,
	"outDir":      true, "pixivSession": true, "doneTotal": true, "themeV": true, "customThemes": true, "lastUpdate": true, "toldBack": true, "audioOnly": true,
}

// Applique les réglages envoyés par l'interface : seules les clés connues et autorisées sont prises.
func (a *App) applyConfig(b map[string]any) error {
	if v, ok := b["startup"].(bool); ok {
		if err := a.setStartupMode(v); err != nil {
			return err
		}
	}
	a.mu.Lock()
	old := a.cfg
	cur, _ := json.Marshal(a.cfg)
	m := map[string]any{}
	_ = json.Unmarshal(cur, &m)
	for k, v := range b {
		if _, known := m[k]; known && !protectedKeys[k] {
			m[k] = v
		}
	}
	merged, _ := json.Marshal(m)
	next := old
	next.WatchSites = nil
	if err := json.Unmarshal(merged, &next); err != nil {
		a.mu.Unlock()
		return errors.New("réglage invalide")
	}
	if !a.themeOK(next.Theme) {
		next.Theme = old.Theme
	}
	sanitizeConfig(&next)
	a.cfg = next
	a.mdirs = nil // dossiers ComfyUI / LM Studio a redetecter
	if next.Watch && !old.Watch {
		a.clipHint = ""
	}
	a.saveConfigLocked()
	a.slot.Broadcast() // nombre de téléchargements simultanés peut-être changé
	keep := next.KeepHistory
	a.mu.Unlock()
	if next.Hotkey != old.Hotkey {
		setHotkey(next.Hotkey)
	}
	setNotifySound(next.NotifySound)
	if keep != old.KeepHistory {
		if keep {
			a.saveHistory()
		} else {
			_ = os.Remove(a.historyPath())
		}
	}
	a.notify()
	return nil
}

// ------------------------------------------------------------------ sites surveillés

type watchGroup struct {
	ID    string   `json:"id"`
	Label string   `json:"label"`
	Hosts []string `json:"-"`
	Def   bool     `json:"def"`
}

var watchGroups = []watchGroup{
	{"x", "X / Twitter", []string{"x.com", "twitter.com", "fxtwitter.com", "vxtwitter.com", "fixupx.com"}, true},
	{"instagram", "Instagram", []string{"instagram.com"}, true},
	{"tiktok", "TikTok", []string{"tiktok.com"}, true},
	{"pixiv", "Pixiv", []string{"pixiv.net"}, true},
	{"gif", "Giphy & Tenor", []string{"giphy.com", "tenor.com"}, true},
	{"imgur", "Imgur", []string{"imgur.com"}, true},
	{"bluesky", "Bluesky", []string{"bsky.app"}, true},
	{"reddit", "Reddit", []string{"reddit.com", "redd.it"}, false},
	{"youtube", "YouTube", []string{"youtube.com", "youtu.be"}, false},
	{"twitch", "Twitch (clips)", []string{"clips.twitch.tv", "twitch.tv"}, false},
	{"direct", "Liens directs (.gif, .mp4…)", nil, true},
}

func defaultWatchSites() []string {
	var out []string
	for _, g := range watchGroups {
		if g.Def {
			out = append(out, g.ID)
		}
	}
	return out
}

// Lien à attraper dans le presse-papiers ? (a appeler avec a.mu verrouille)
func (a *App) watchedLocked(u string) bool {
	on := map[string]bool{}
	for _, id := range a.cfg.WatchSites {
		on[id] = true
	}
	h := hostOf(u)
	for _, g := range watchGroups {
		for _, d := range g.Hosts {
			if hostMatch(h, d) {
				return on[g.ID]
			}
		}
	}
	return on["direct"] && mediaExt(u) != ""
}

// ------------------------------------------------------------------ noms de fichiers

var nameTemplates = map[string]string{
	"author": outTmpl,
	"title":  "%(extractor_key)s/%(title,id).90B [%(id)s].%(ext)s",
	"date":   "%(extractor_key)s/%(upload_date>%Y-%m-%d,release_date>%Y-%m-%d|sans date)s - %(uploader,uploader_id,channel|Inconnu).40B - %(title,id).60B [%(id)s].%(ext)s",
}

// Découpe « --opt valeur "avec espaces" » en arguments.
func splitArgs(s string) []string {
	var out []string
	var cur strings.Builder
	quote, has := rune(0), false
	for _, r := range s {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
		case r == '"' || r == '\'':
			quote, has = r, true
		case r == ' ' || r == '\t' || r == '\n' || r == '\r':
			if cur.Len() > 0 || has {
				out = append(out, cur.String())
				cur.Reset()
				has = false
			}
		default:
			cur.WriteRune(r)
		}
	}
	if cur.Len() > 0 || has {
		out = append(out, cur.String())
	}
	return out
}

// ------------------------------------------------------------------ téléchargements simultanés

// Attend une place libre (a appeler avec a.mu verrouille ; rend la main verrouille).
func (a *App) acquireSlotLocked() {
	for a.running >= a.cfg.Parallel {
		a.slot.Wait()
	}
	a.running++
}

func (a *App) releaseSlot() {
	a.mu.Lock()
	a.running--
	a.slot.Broadcast()
	a.mu.Unlock()
}

// ------------------------------------------------------------------ historique

type histEntry struct {
	URL      string   `json:"url"`
	Site     string   `json:"site"`
	Title    string   `json:"title"`
	Uploader string   `json:"uploader"`
	Thumb    string   `json:"thumb"`
	Files    []string `json:"files"`
	Format   string   `json:"format"`
	Time     int64    `json:"time"`
	Kind     string   `json:"kind,omitempty"`
	Size     int64    `json:"size,omitempty"`
	Sha      string   `json:"sha,omitempty"`
}

func (a *App) historyPath() string { return filepath.Join(a.dataDir, "history.json") }

// Recharge les téléchargements terminés des sessions précédentes.
func (a *App) loadHistory() {
	if !a.cfg.KeepHistory {
		return
	}
	b, err := os.ReadFile(a.historyPath())
	if err != nil {
		return
	}
	var h []histEntry
	if json.Unmarshal(b, &h) != nil {
		return
	}
	sort.SliceStable(h, func(i, k int) bool { return h[i].Time < h[k].Time })
	if len(h) > historyMax {
		h = h[len(h)-historyMax:]
	}
	for _, e := range h {
		if e.URL == "" {
			continue
		}
		if !validFormats[e.Format] {
			e.Format = "auto"
		}
		a.nextID++
		a.jobs = append(a.jobs, &Job{ID: a.nextID, URL: e.URL, Site: e.Site, Status: "done", Title: e.Title,
			Uploader: e.Uploader, Thumb: e.Thumb, Files: e.Files, Format: e.Format, Pct: 100, Time: e.Time, Old: true,
			Kind: e.Kind, Size: e.Size, Done: e.Size, ShaVal: e.Sha, ETA: -1, Target: lastOf(e.Files),
			opts: a.snapshotOpts(e.Format, nil)})
	}
}

// Enregistre l'historique (quelques instants plus tard, pour regrouper les écritures).
func (a *App) saveHistory() {
	select {
	case a.histSave <- struct{}{}:
	default:
	}
}

func (a *App) historyWriter() {
	for range a.histSave {
		time.Sleep(800 * time.Millisecond)
		a.mu.Lock()
		writeAtomic(a.queuePath(), a.queueSnapshotLocked())
		if !a.cfg.KeepHistory {
			a.mu.Unlock()
			continue
		}
		var h []histEntry
		for _, j := range a.jobs {
			if j.Status == "done" && len(j.Files) > 0 {
				h = append(h, histEntry{URL: j.URL, Site: j.Site, Title: j.Title, Uploader: j.Uploader, Thumb: j.Thumb,
					Files: j.Files, Format: j.Format, Time: j.Time, Kind: j.Kind, Size: j.Size, Sha: j.ShaVal})
			}
		}
		a.mu.Unlock()
		if len(h) > historyMax {
			h = h[len(h)-historyMax:]
		}
		if h == nil {
			h = []histEntry{}
		}
		b, _ := json.MarshalIndent(h, "", " ")
		writeAtomic(a.historyPath(), b)
	}
}

// ------------------------------------------------------------------ raccourci clavier global

// Ctrl+Alt+D : télécharge le lien copié, même d'un site non surveillé (YouTube, Reddit…).
func (a *App) hotkeyFired() {
	t, ok := clipboardText()
	urls := extractURLs(t)
	if !ok || len(urls) == 0 {
		trayNotify("Aucun lien copié", "Copie d'abord un lien, puis Ctrl+Alt+D.")
		return
	}
	a.mu.Lock()
	focused := a.uiFocused
	a.mu.Unlock()
	n := a.addURLs(urls)
	if focused {
		return
	}
	switch {
	case n == 0:
		trayNotify("Déjà téléchargé", siteLabel(urls[0])+" · rien de nouveau dans ce lien")
	case n == 1:
		trayNotify("Envoyé à KasumiDL ↓", siteLabel(urls[0])+" · téléchargement lancé")
	default:
		trayNotify("Envoyé à KasumiDL ↓", fmt.Sprintf("%d liens · téléchargement lancé", n))
	}
}

// ------------------------------------------------------------------ mises à jour automatiques

// Installe tout seul la nouvelle version quand plus rien n'est en cours.
func (a *App) maybeAutoInstall() {
	for i := 0; i < 360; i++ { // jusqu'à 1 h d'attente
		a.mu.Lock()
		auto, avail := a.cfg.AutoInstall, a.upd != nil && a.upd.State == "available"
		busy := false
		for _, j := range a.jobs {
			if j.Status == "pending" || j.Status == "running" {
				busy = true
			}
		}
		a.mu.Unlock()
		if !auto || !avail {
			return
		}
		if !busy {
			a.updLog("installation automatique")
			a.installUpdate()
			return
		}
		time.Sleep(10 * time.Second)
	}
}

// ------------------------------------------------------------------ maintenance

func (a *App) updateYtdlpNow() error {
	a.mu.Lock()
	if a.setupBusy {
		a.mu.Unlock()
		return errors.New("installation déjà en cours")
	}
	a.mu.Unlock()
	a.setSetup(func(s *Setup) { s.Msg, s.Pct = "Mise à jour de yt-dlp…", -1 })
	out, err := runQuiet(120*time.Second, a.ytdlp, "-U")
	ver, _ := runQuiet(30*time.Second, a.ytdlp, "--version")
	a.mu.Lock()
	a.setup.Msg, a.setup.Pct = "", -1
	if v := strings.TrimSpace(ver); v != "" {
		a.setup.Version = v
	}
	a.cfg.LastUpdate = time.Now().Unix()
	a.saveConfigLocked()
	a.mu.Unlock()
	a.notify()
	if err != nil {
		low := strings.ToLower(out)
		if !strings.Contains(low, "up to date") && !strings.Contains(low, "updated") {
			return errors.New("échec de la mise à jour de yt-dlp")
		}
	}
	return nil
}

// Relance KasumiDL (après une réparation, par exemple).
func (a *App) restart(extra ...string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.Command(exe, append([]string{"--restart"}, extra...)...)
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { time.Sleep(300 * time.Millisecond); a.quit() }()
	return nil
}

// Supprime les composants téléchargés (yt-dlp, ffmpeg, Deno) puis relance : ils seront réinstallés.
func (a *App) repair() error {
	a.mu.Lock()
	for _, j := range a.jobs {
		if j.cmd != nil && j.cmd.Process != nil {
			killTree(j.cmd.Process.Pid)
		}
	}
	a.mu.Unlock()
	time.Sleep(400 * time.Millisecond)
	for _, n := range []string{"yt-dlp", "ffmpeg", "ffprobe", "deno"} {
		_ = os.Remove(filepath.Join(a.binDir, exeName(n)))
	}
	a.mu.Lock()
	a.cfg.LastUpdate = 0
	a.saveConfigLocked()
	a.mu.Unlock()
	return a.restart()
}

// Remet les réglages par défaut (sans toucher aux comptes, aux thèmes perso ni au dossier).
func (a *App) resetSettings() {
	a.mu.Lock()
	c := defaultConfig()
	c.OutDir, c.PixivSession, c.CustomThemes = a.cfg.OutDir, a.cfg.PixivSession, a.cfg.CustomThemes
	c.LastUpdate, c.ToldBack, c.Theme = a.cfg.LastUpdate, a.cfg.ToldBack, themeIDs[0]
	a.cfg = c
	a.saveConfigLocked()
	a.slot.Broadcast()
	a.mu.Unlock()
	setHotkey(c.Hotkey)
	setNotifySound(c.NotifySound)
	a.notify()
}

func (a *App) clearHistory() {
	a.mu.Lock()
	keep := a.jobs[:0]
	for _, j := range a.jobs {
		if j.Status != "done" && j.Status != "canceled" {
			keep = append(keep, j)
		}
	}
	a.jobs = keep
	a.mu.Unlock()
	_ = os.Remove(a.historyPath())
	a.notify()
}

func (a *App) maintenance(act string) (any, error) {
	switch act {
	case "datadir":
		return nil, shellOpen(a.dataDir)
	case "log":
		p := filepath.Join(a.dataDir, "update.log")
		if _, err := os.Stat(p); err != nil {
			return nil, errors.New("aucun journal pour l'instant (pas encore de mise à jour)")
		}
		return nil, shellOpen(p)
	case "ytdlp":
		return nil, a.updateYtdlpNow()
	case "repair":
		return nil, a.repair()
	case "restart":
		return nil, a.restart()
	case "reset":
		a.resetSettings()
	case "clearHistory":
		a.clearHistory()
	case "github":
		return nil, shellOpen("https://github.com/KaisukeSieg/KasumiDL")
	case "releases":
		return nil, shellOpen("https://github.com/KaisukeSieg/KasumiDL/releases")
	default:
		return nil, errors.New("action inconnue")
	}
	return nil, nil
}

func lastOf(l []string) string {
	if len(l) == 0 {
		return ""
	}
	return l[len(l)-1]
}
