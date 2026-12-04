package main

// v3 : formats au choix, cookies de l'extension, session Pixiv, protocole clipdl://, extension Chrome.

import (
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

//go:embed all:extension
var extensionFS embed.FS

// ------------------------------------------------------------------ clipdl://

func parseProto(raw string) (string, string) {
	p, err := url.Parse(raw)
	if err != nil {
		return "", "auto"
	}
	q := p.Query()
	f := q.Get("format")
	if !validFormats[f] {
		f = "auto"
	}
	u := q.Get("url")
	if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
		u = ""
	}
	return u, f
}

func forwardAdd(port int, urls []string, format string) {
	body, _ := json.Marshal(map[string]string{"text": strings.Join(urls, "\n"), "format": format})
	req, _ := http.NewRequest("POST", fmt.Sprintf("http://127.0.0.1:%d/api/add", port), bytes.NewReader(body))
	req.Header.Set("X-ClipDL", "1")
	req.Header.Set("Content-Type", "application/json")
	c := http.Client{Timeout: 5 * time.Second}
	if r, err := c.Do(req); err == nil {
		r.Body.Close()
	}
}

// ------------------------------------------------------------------ cookies

func writeCookieFile(path string, jar []extCookie) error {
	var b strings.Builder
	b.WriteString("# Netscape HTTP Cookie File\n")
	for _, c := range jar {
		if c.Name == "" || c.Domain == "" || strings.ContainsAny(c.Name+c.Value+c.Domain+c.Path, "\t\r\n") {
			continue
		}
		d, incl := c.Domain, "TRUE"
		if c.HostOnly {
			d, incl = strings.TrimPrefix(d, "."), "FALSE"
		} else if !strings.HasPrefix(d, ".") {
			d = "." + d
		}
		if c.HTTPOnly {
			d = "#HttpOnly_" + d
		}
		p := c.Path
		if p == "" {
			p = "/"
		}
		sec := "FALSE"
		if c.Secure {
			sec = "TRUE"
		}
		exp := int64(c.Expiration)
		if exp <= 0 { // cookie de session : sinon yt-dlp l'ignorerait
			exp = time.Now().Add(24 * time.Hour).Unix()
		}
		fmt.Fprintf(&b, "%s\t%s\t%s\t%s\t%d\t%s\t%s\n", d, incl, p, sec, exp, c.Name, c.Value)
	}
	return os.WriteFile(path, []byte(b.String()), 0o600)
}

func cookieHeader(jar []extCookie, rawURL string) string {
	if len(jar) == 0 {
		return ""
	}
	p, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}
	h := strings.ToLower(p.Hostname())
	var parts []string
	for _, c := range jar {
		d := strings.ToLower(strings.TrimPrefix(c.Domain, "."))
		ok := h == d || (!c.HostOnly && strings.HasSuffix(h, "."+d))
		if !ok || (c.Secure && p.Scheme != "https") || !strings.HasPrefix(p.Path+"/", strings.TrimSuffix(c.Path, "/")+"/") {
			continue
		}
		parts = append(parts, c.Name+"="+c.Value)
	}
	return strings.Join(parts, "; ")
}

// ------------------------------------------------------------------ session Pixiv

func (a *App) maybeSetPixiv(sess string) {
	sess = strings.TrimSpace(sess)
	a.mu.Lock()
	same := sess == "" || sess == a.cfg.PixivSession
	a.mu.Unlock()
	if !same && strings.Contains(sess, "_") { // les sessions connectees sont "<idUtilisateur>_<…>"
		a.setPixivSession(sess)
	}
}

func (a *App) setPixivSession(sess string) {
	a.mu.Lock()
	a.cfg.PixivSession = sess
	a.pixiv = PixivState{Checking: true}
	a.saveConfigLocked()
	a.mu.Unlock()
	a.notify()
	go a.verifyPixiv(sess)
}

func (a *App) verifyPixiv(sess string) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	st := PixivState{}
	var extra map[string]any
	if err := pixivAPI(ctx, sess, "user/extra", &extra); err != nil {
		st.Err = "Session refusée par Pixiv (expirée ?). Reconnecte-toi."
		if !errors.Is(err, errPixivLogin) && !strings.HasPrefix(err.Error(), "Pixiv") {
			st.Err = "Impossible de joindre Pixiv : " + err.Error()
		}
	} else {
		st.Connected = true
		if uid, _, ok := strings.Cut(sess, "_"); ok {
			var user struct {
				Name    string `json:"name"`
				Premium bool   `json:"premium"`
			}
			if pixivAPI(ctx, sess, "user/"+uid, &user) == nil {
				st.Name, st.Premium = user.Name, user.Premium
			}
		}
	}
	a.mu.Lock()
	if a.cfg.PixivSession == sess { // pas changee entre-temps
		a.pixiv = st
	}
	a.mu.Unlock()
	a.notify()
}

// ------------------------------------------------------------------ formats

var audioExts = map[string]bool{".m4a": true, ".opus": true, ".ogg": true, ".wav": true, ".flac": true, ".aac": true}

func (a *App) applyFormat(ctx context.Context, j *Job, ff string, files []string, o jobOpts) []string {
	switch o.Format {
	case "", "auto":
		// pas de GIF automatique pour les plateformes video (un clip YouTube muet reste une video)
		switch siteLabel(j.URL) {
		case "YouTube", "TikTok", "Instagram", "Twitch", "Vimeo", "Facebook":
			return files
		}
		if !o.Gif || o.Audio {
			return files
		}
		out := make([]string, 0, len(files))
		for _, f := range files { // auto : seules les courtes videos muettes deviennent des GIF
			if videoExts[strings.ToLower(filepath.Ext(f))] {
				maxSec := float64(o.GifMaxSec)
				if maxSec <= 0 {
					maxSec = 60
				}
				if mi, ok := probe(ctx, ff, f); ok && !mi.audio && mi.duration > 0 && mi.duration <= maxSec {
					f = a.convertOrKeep(ctx, j, ff, f, ".gif", o)
				}
			}
			out = append(out, f)
		}
		return out
	default:
		target := "." + o.Format
		out := make([]string, 0, len(files))
		for _, f := range files {
			ext := strings.ToLower(filepath.Ext(f))
			need := false
			switch target {
			case ".gif":
				need = videoExts[ext]
			case ".mp4":
				need = ext == ".gif" || (videoExts[ext] && ext != ".mp4")
			case ".mkv":
				need = ext == ".gif" || (videoExts[ext] && ext != ".mkv")
			case ".mp3":
				need = videoExts[ext] || audioExts[ext]
			}
			if need {
				f = a.convertOrKeep(ctx, j, ff, f, target, o)
			}
			out = append(out, f)
		}
		return out
	}
}

func (a *App) convertOrKeep(ctx context.Context, j *Job, ff, f, target string, o jobOpts) string {
	a.update(j, func() { j.Phase, j.Pct = "convert-"+strings.TrimPrefix(target, "."), -1 })
	dst, err := convertFile(ctx, ff, f, target, o)
	if err != nil {
		return f // on garde l'original si la conversion echoue
	}
	return dst
}

func convertFile(ctx context.Context, ff, src, target string, o jobOpts) (string, error) {
	srcExt := strings.ToLower(filepath.Ext(src))
	dst := uniquePath(strings.TrimSuffix(src, filepath.Ext(src)) + target)
	tmp := dst + ".part"
	muxer := map[string]string{".gif": "gif", ".mp4": "mp4", ".mkv": "matroska", ".mp3": "mp3"}[target]
	base := []string{"-y", "-hide_banner", "-loglevel", "error", "-i", src}
	even := "scale=trunc(iw/2)*2:trunc(ih/2)*2"
	encode := []string{"-c:v", "libx264", "-preset", "veryfast", "-crf", "18", "-pix_fmt", "yuv420p", "-vf", even, "-c:a", "aac", "-b:a", "192k"}

	var tries [][]string
	switch target {
	case ".gif":
		mi, _ := probe(ctx, ff, src)
		vf := ""
		fps := o.GifFps
		if fps <= 0 || fps > 30 {
			fps = 30 // au-dela, les navigateurs ralentissent les GIF
		}
		if mi.fps > float64(fps)+3 {
			vf += fmt.Sprintf("fps=%d,", fps)
		}
		if o.GifWidth > 0 && mi.width > o.GifWidth {
			vf += fmt.Sprintf("scale=%d:-1:flags=lanczos,", o.GifWidth)
		}
		tries = [][]string{{"-an", "-vf", vf + paletteVF, "-loop", "0"}}
	case ".mp4":
		if srcExt == ".gif" {
			tries = [][]string{append([]string{"-an"}, encode[:10]...)}
		} else {
			tries = [][]string{{"-c", "copy"}, encode}
		}
		for i := range tries {
			tries[i] = append(tries[i], "-movflags", "+faststart")
		}
	case ".mkv":
		if srcExt == ".gif" {
			tries = [][]string{append([]string{"-an"}, encode[:10]...)}
		} else {
			tries = [][]string{{"-c", "copy"}, encode}
		}
	case ".mp3":
		mi, ok := probe(ctx, ff, src)
		if ok && !mi.audio {
			return "", errors.New("pas de son")
		}
		q := []string{"-q:a", "0"}
		if o.Mp3Quality != "" && o.Mp3Quality != "best" {
			q = []string{"-b:a", o.Mp3Quality + "k"}
		}
		tries = [][]string{append([]string{"-vn", "-c:a", "libmp3lame"}, q...)}
	default:
		return "", errors.New("format inconnu")
	}
	var err error
	for _, t := range tries {
		args := append(append(append([]string{}, base...), t...), "-f", muxer, tmp)
		if err = runFF(ctx, ff, filepath.Dir(src), args); err == nil {
			break
		}
	}
	if err != nil {
		os.Remove(tmp)
		return "", err
	}
	if err := os.Rename(tmp, dst); err != nil {
		os.Remove(tmp)
		return "", err
	}
	os.Remove(src)
	return dst, nil
}

// ------------------------------------------------------------------ extension navigateur

func (a *App) extensionDir() string { return filepath.Join(a.dataDir, "extension") }

// Ecrit l'extension sur le disque (si elle a change).
func (a *App) writeExtension() (string, error) {
	dir := a.extensionDir()
	err := fs.WalkDir(extensionFS, "extension", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel := strings.TrimPrefix(p, "extension")
		dst := filepath.Join(dir, filepath.FromSlash(rel))
		if d.IsDir() {
			return os.MkdirAll(dst, 0o755)
		}
		b, err := extensionFS.ReadFile(p)
		if err != nil {
			return err
		}
		if old, err := os.ReadFile(dst); err == nil && bytes.Equal(old, b) {
			return nil
		}
		return os.WriteFile(dst, b, 0o644)
	})
	return dir, err
}

func (a *App) installExtension() {
	dir, err := a.writeExtension()
	if err != nil {
		infoBox("KasumiDL", "Impossible de préparer l'extension : "+err.Error())
		return
	}
	setClipboardText(dir)
	a.mu.Lock()
	a.seen[dir] = true
	a.mu.Unlock()
	_ = shellOpen(dir)
	browser := openExtensionsPage()
	infoBox("Installer l'extension KasumiDL",
		"Dans la page des extensions de "+browser+" qui vient de s'ouvrir :\n\n"+
			"1. Active le « Mode développeur » (interrupteur en haut à droite,\n    ou en bas à gauche sur Edge).\n"+
			"2. Clique sur « Charger l'extension non empaquetée ».\n"+
			"3. Colle le chemin du dossier (il est déjà copié : Ctrl+V)\n    puis clique sur « Sélectionner un dossier ».\n\n"+
			"Dossier : "+dir+"\n\n"+
			"Astuce : épingle l'icône KasumiDL (pièce de puzzle → punaise).\n"+
			"Si tu es connecté à Pixiv dans ce navigateur, KasumiDL récupérera ta session tout seul.")
}
