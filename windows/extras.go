package main

// Moteurs en plus de yt-dlp : liens directs, pages quelconques (balises og:*),
// Giphy, X via fxtwitter, Pixiv (illustrations + ugoira) et conversion en GIF.

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const browserUA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"

// surchargeables pour les tests
var (
	pixivBase = envOr("CLIPDL_PIXIV_BASE", "https://www.pixiv.net")
	fxBase    = envOr("CLIPDL_FX_BASE", "https://api.fxtwitter.com")
)

func envOr(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}

func pixivHeaders(sess string) map[string]string {
	h := map[string]string{"Referer": "https://www.pixiv.net/", "Accept-Language": "fr,en;q=0.8"}
	if sess != "" {
		h["Cookie"] = "PHPSESSID=" + sess
	}
	return h
}

// ------------------------------------------------------------------ aiguillage

func (a *App) process(ctx context.Context, j *Job, o jobOpts, ffDir string, hasFF bool) ([]string, string) {
	u := j.URL
	ff := ffmpegPath(ffDir, hasFF)
	var files []string
	var msg string

	if j.Kind == "model" && j.req == nil {
		return a.runModel(ctx, j, o)
	}
	if j.req == nil && pixivID(u) == "" && giphyID(u) == "" && (fileExt(u) != "" || videoExts[mediaExt(u)]) {
		a.update(j, func() { j.Kind, j.req = "file", &FileReq{URL: u} })
	}
	if j.req != nil { // fichier : moteur accelere (archives, programmes, documents, videos directes…)
		f, err := a.runFile(ctx, j, o, j.req)
		if err != nil {
			if a.isPausing(j) || a.isCanceled(j) {
				return nil, ""
			}
			if err == errHTML && j.Kind == "file" && j.Format != "file" {
				a.update(j, func() { j.Kind, j.req = "", nil }) // finalement une page : on laisse yt-dlp essayer
				return a.process(ctx, j, o, ffDir, hasFF)
			}
			return nil, "Téléchargement impossible : " + err.Error()
		}
		files = []string{f}
		if j.Format != "file" && ff != "" { // ex. lien direct .mp4 : GIF auto, MP3…
			files = a.applyFormat(ctx, j, ff, files, o)
		}
		return files, ""
	}

	switch {
	case pixivID(u) != "":
		files, msg = a.runPixiv(ctx, j, o, ff)
	case giphyID(u) != "":
		id := giphyID(u)
		files, msg = a.runDirect(ctx, j, o, "https://i.giphy.com/"+id+".gif", "Giphy", "giphy-"+id)
	case mediaExt(u) != "":
		files, msg = a.runDirect(ctx, j, o, u, siteLabel(u), "")
	default:
		if siteLabel(u) == "YouTube" { // attendre la fin de l'installation du module YouTube
			a.mu.Lock()
			waiting := a.setup.Deno == "installing"
			a.mu.Unlock()
			if waiting {
				a.update(j, func() { j.Phase = "wait-deno" })
				select {
				case <-a.denoDone:
				case <-ctx.Done():
				}
				a.update(j, func() { j.Phase = "" })
			}
		}
		files, msg = a.runYtdlp(j, o, ffDir, hasFF)
		if msg != "" && !a.isCanceled(j) && (tweetID(u) != "" || nothingFound(msg)) {
			// yt-dlp n'a rien trouve : on essaie nos propres methodes
			var f2 []string
			var m2 string
			if tweetID(u) != "" {
				f2, m2 = a.runFxTwitter(ctx, j, o) // marche aussi pour les photos et les GIF
			} else if f, err := a.runFile(ctx, j, o, &FileReq{URL: u}); err == nil {
				f2, m2 = []string{f}, "" // lien direct vers un fichier
				a.update(j, func() { j.Kind = "file" })
			} else {
				f2, m2 = a.runPage(ctx, j, o)
			}
			if m2 == "" {
				files, msg = f2, ""
			}
		}
		if msg != "" {
			msg = humanizeError(msg)
		}
	}
	if msg == "" && ff != "" {
		files = a.applyFormat(ctx, j, ff, files, o)
	}
	return files, msg
}

// Erreurs yt-dlp qui veulent dire "je ne sais pas lire cette page" (et pas "connexion requise").
func nothingFound(msg string) bool {
	low := strings.ToLower(msg)
	// uniquement "site inconnu" : pour un site video connu (YouTube…), on ne remplace
	// jamais la video par l'image d'apercu de la page
	for _, k := range []string{"unsupported url"} {
		if strings.Contains(low, k) {
			return true
		}
	}
	return false
}

func (a *App) isPausing(j *Job) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return j.pausing
}

func (a *App) isCanceled(j *Job) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return j.canceled
}

func (a *App) update(j *Job, f func()) {
	a.mu.Lock()
	f()
	a.mu.Unlock()
	a.notify()
}

func ffmpegPath(ffDir string, hasFF bool) string {
	if !hasFF {
		return ""
	}
	if ffDir != "" {
		return filepath.Join(ffDir, exeName("ffmpeg"))
	}
	p, err := exec.LookPath(exeName("ffmpeg"))
	if err != nil {
		return ""
	}
	return p
}

// ------------------------------------------------------------------ HTTP

func httpGet(ctx context.Context, u string, hdr map[string]string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", browserUA)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	return http.DefaultClient.Do(req)
}

// Pour les messages d'erreur : hote + chemin, sans parametres.
func shortURL(u string) string {
	p, err := url.Parse(u)
	if err != nil {
		return u
	}
	s := p.Host + p.Path
	if len(s) > 90 {
		s = s[:90] + "…"
	}
	return s
}

func fetchBytes(ctx context.Context, u string, hdr map[string]string, max int64) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	resp, err := httpGet(ctx, u, hdr)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("HTTP %d sur %s", resp.StatusCode, shortURL(u))
	}
	return io.ReadAll(io.LimitReader(resp.Body, max))
}

var mediaExts = map[string]bool{".gif": true, ".webp": true, ".png": true, ".jpg": true, ".jpeg": true,
	".mp4": true, ".webm": true, ".mov": true, ".m4v": true, ".apng": true, ".avif": true}
var videoExts = map[string]bool{".mp4": true, ".webm": true, ".mov": true, ".m4v": true, ".mkv": true}

// Extension media d'une URL (".gif", ".mp4"…) ou "" si ce n'est pas un lien direct.
func mediaExt(u string) string {
	p, err := url.Parse(u)
	if err != nil {
		return ""
	}
	e := strings.ToLower(path.Ext(p.Path))
	if mediaExts[e] {
		return e
	}
	return ""
}

func extFromType(ct string) string {
	t, _, _ := mime.ParseMediaType(ct)
	switch t {
	case "image/gif":
		return ".gif"
	case "image/webp":
		return ".webp"
	case "image/png", "image/apng":
		return ".png"
	case "image/jpeg":
		return ".jpg"
	case "image/avif":
		return ".avif"
	case "video/mp4":
		return ".mp4"
	case "video/webm":
		return ".webm"
	case "video/quicktime":
		return ".mov"
	}
	return ""
}

func isImageExt(e string) bool { return e != "" && !videoExts[e] }

// Telecharge u dans dir/base.ext (ext deduite de l'URL ou du type), progression de pctFrom a pctTo.
func (a *App) saveURL(ctx context.Context, j *Job, u string, hdr map[string]string, dir, base string, pctFrom, pctTo float64) (string, error) {
	resp, err := httpGet(ctx, u, hdr)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	ext := mediaExt(u)
	if e := extFromType(resp.Header.Get("Content-Type")); e != "" {
		ext = e // le type annonce par le serveur fait foi (ex. .gif qui est en fait un .mp4)
	}
	if ext == "" {
		return "", errors.New("ce lien n'est pas un fichier image/vidéo")
	}
	if ext == ".jpeg" {
		ext = ".jpg"
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	dst := uniquePath(filepath.Join(dir, base+ext))
	tmp := dst + ".part"
	f, err := os.Create(tmp)
	if err != nil {
		return "", err
	}
	total := float64(resp.ContentLength)
	var done float64
	last := time.Now()
	buf := make([]byte, 256*1024)
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := f.Write(buf[:n]); werr != nil {
				f.Close()
				os.Remove(tmp)
				return "", werr
			}
			done += float64(n)
			if total > 0 && time.Since(last) > 200*time.Millisecond {
				p := pctFrom + (pctTo-pctFrom)*done/total
				a.update(j, func() { j.Pct = p })
				last = time.Now()
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			f.Close()
			os.Remove(tmp)
			return "", rerr
		}
	}
	f.Close()
	if err := os.Rename(tmp, dst); err != nil {
		os.Remove(tmp)
		return "", err
	}
	return dst, nil
}

var badChars = regexp.MustCompile(`[<>:"/\\|?*\x00-\x1f]+`)

func sanitizeName(s string, max int) string {
	s = badChars.ReplaceAllString(s, " ")
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > max {
		s = string(r[:max])
	}
	s = strings.Trim(s, " .")
	if s == "" {
		s = "media"
	}
	switch strings.ToUpper(s) {
	case "CON", "PRN", "AUX", "NUL", "COM1", "LPT1":
		s = "_" + s
	}
	return s
}

func uniquePath(p string) string {
	if _, err := os.Stat(p); err != nil {
		return p
	}
	ext := filepath.Ext(p)
	stem := strings.TrimSuffix(p, ext)
	for i := 2; ; i++ {
		q := fmt.Sprintf("%s (%d)%s", stem, i, ext)
		if _, err := os.Stat(q); err != nil {
			return q
		}
	}
}

// ------------------------------------------------------------------ liens directs / Giphy

var giphyRe = regexp.MustCompile(`^/(?:gifs|stickers|media|embed)/(?:[^/]*-)?([A-Za-z0-9]{6,})(?:/|$)`)

func giphyID(u string) string {
	h := hostOf(u)
	if !hostMatch(h, "giphy.com") {
		return ""
	}
	p, err := url.Parse(u)
	if err != nil {
		return ""
	}
	if m := giphyRe.FindStringSubmatch(p.Path); m != nil {
		return m[1]
	}
	return ""
}

func (a *App) runDirect(ctx context.Context, j *Job, o jobOpts, u, site, base string) ([]string, string) {
	hdr := map[string]string{}
	if pu, err := url.Parse(u); err == nil {
		hdr["Referer"] = pu.Scheme + "://" + pu.Host + "/"
	}
	if hostMatch(hostOf(u), "pximg.net") {
		hdr = pixivHeaders("")
	}
	if c := cookieHeader(o.Jar, u); c != "" {
		hdr["Cookie"] = c
	}
	if base == "" {
		p, _ := url.Parse(u)
		base = strings.TrimSuffix(path.Base(p.Path), path.Ext(p.Path))
	}
	base = sanitizeName(base, 90)
	a.update(j, func() {
		j.Site, j.Title, j.Count = site, base, 1
		if isImageExt(mediaExt(u)) {
			j.Thumb = thumbURL(u)
		}
	})
	f, err := a.saveURL(ctx, j, u, hdr, filepath.Join(o.OutDir, sanitizeName(site, 40)), base, 0, 100)
	if err != nil {
		return nil, "Téléchargement impossible : " + err.Error()
	}
	return []string{f}, ""
}

func thumbURL(u string) string {
	if hostMatch(hostOf(u), "pximg.net") {
		return "/api/thumb?u=" + url.QueryEscape(u)
	}
	return u
}

// Proxy des miniatures Pixiv (elles exigent un Referer pixiv.net).
func handleThumb(w http.ResponseWriter, r *http.Request) {
	u := r.URL.Query().Get("u")
	if !strings.HasPrefix(u, "https://") || !hostMatch(hostOf(u), "pximg.net") {
		http.NotFound(w, r)
		return
	}
	resp, err := httpGet(r.Context(), u, pixivHeaders(""))
	if err != nil {
		http.Error(w, "erreur", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	w.Header().Set("Content-Type", resp.Header.Get("Content-Type"))
	w.Header().Set("Cache-Control", "max-age=86400")
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, io.LimitReader(resp.Body, 20<<20))
}

// ------------------------------------------------------------------ page quelconque

var (
	metaTagRe = regexp.MustCompile(`(?is)<meta\b[^>]*>`)
	attrRe    = regexp.MustCompile(`(?is)\b(property|name|content|itemprop)\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s>]+))`)
	gifURLRe  = regexp.MustCompile(`https?:(?:\\?/){2}[^"'\s<>()]+?\.gif(?:\?[^"'\s<>()]*)?`)
	titleRe   = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)
)

func parseMetas(doc string) map[string][]string {
	out := map[string][]string{}
	for _, tag := range metaTagRe.FindAllString(doc, -1) {
		var key, content string
		for _, m := range attrRe.FindAllStringSubmatch(tag, -1) {
			v := m[2] + m[3] + m[4]
			switch strings.ToLower(m[1]) {
			case "content":
				content = v
			default:
				if key == "" {
					key = strings.ToLower(v)
				}
			}
		}
		if key != "" && content != "" {
			out[key] = append(out[key], html.UnescapeString(strings.TrimSpace(content)))
		}
	}
	return out
}

func (a *App) runPage(ctx context.Context, j *Job, o jobOpts) ([]string, string) {
	base, err := url.Parse(j.URL)
	if err != nil {
		return nil, "lien invalide"
	}
	pageHdr := map[string]string{"Accept": "text/html,*/*"}
	if c := cookieHeader(o.Jar, j.URL); c != "" {
		pageHdr["Cookie"] = c
	}
	body, err := fetchBytes(ctx, j.URL, pageHdr, 6<<20)
	if err != nil {
		return nil, err.Error()
	}
	doc := string(body)
	metas := parseMetas(doc)
	abs := func(s string) string {
		r, err := base.Parse(strings.ReplaceAll(s, `\/`, `/`))
		if err != nil || (r.Scheme != "http" && r.Scheme != "https") {
			return ""
		}
		return r.String()
	}
	get := func(keys ...string) []string {
		var out []string
		for _, k := range keys {
			for _, v := range metas[k] {
				if u := abs(v); u != "" {
					out = append(out, u)
				}
			}
		}
		return out
	}
	images := get("og:image:secure_url", "og:image:url", "og:image", "twitter:image", "twitter:image:src")
	videos := get("og:video:secure_url", "og:video:url", "og:video", "twitter:player:stream")

	var pick string
	for _, u := range images { // 1. un GIF annonce par la page
		if mediaExt(u) == ".gif" {
			pick = u
			break
		}
	}
	if pick == "" { // 2. une video annoncee (souvent un "GIF" en mp4)
		for _, u := range videos {
			if e := mediaExt(u); videoExts[e] {
				pick = u
				break
			}
		}
	}
	if pick == "" { // 3. le premier GIF present dans la page
		if m := gifURLRe.FindString(doc); m != "" {
			pick = abs(html.UnescapeString(m))
		}
	}
	if pick == "" && len(images) > 0 { // 4. a defaut, l'image principale
		pick = images[0]
	}
	if pick == "" {
		return nil, "rien trouvé"
	}

	title := ""
	if t := metas["og:title"]; len(t) > 0 {
		title = t[0]
	} else if m := titleRe.FindStringSubmatch(doc); m != nil {
		title = html.UnescapeString(m[1])
	}
	title = cleanTitle(title, path.Base(base.Path))
	site := siteLabel(j.URL)
	a.update(j, func() {
		j.Title, j.Count, j.Pct = title, 1, 0
		if len(images) > 0 {
			j.Thumb = images[0]
		}
	})
	hdr := map[string]string{"Referer": j.URL}
	f, err := a.saveURL(ctx, j, pick, hdr, filepath.Join(o.OutDir, sanitizeName(site, 40)), sanitizeName(title, 90), 0, 100)
	if err != nil {
		return nil, err.Error()
	}
	return []string{f}, ""
}

// ------------------------------------------------------------------ X (secours via fxtwitter)

var tweetRe = regexp.MustCompile(`/status(?:es)?/(\d+)`)

func tweetID(u string) string {
	h := hostOf(u)
	if !(hostMatch(h, "x.com") || hostMatch(h, "twitter.com") || hostMatch(h, "fxtwitter.com") ||
		hostMatch(h, "vxtwitter.com") || hostMatch(h, "fixupx.com")) {
		return ""
	}
	if m := tweetRe.FindStringSubmatch(u); m != nil {
		return m[1]
	}
	return ""
}

func (a *App) runFxTwitter(ctx context.Context, j *Job, o jobOpts) ([]string, string) {
	id := tweetID(j.URL)
	body, err := fetchBytes(ctx, fxBase+"/status/"+id, nil, 4<<20)
	if err != nil {
		return nil, err.Error()
	}
	var r struct {
		Tweet struct {
			Text   string `json:"text"`
			Author struct {
				ScreenName string `json:"screen_name"`
			} `json:"author"`
			Media struct {
				All []struct {
					Type      string `json:"type"`
					URL       string `json:"url"`
					Thumbnail string `json:"thumbnail_url"`
				} `json:"all"`
			} `json:"media"`
		} `json:"tweet"`
	}
	if err := json.Unmarshal(body, &r); err != nil || len(r.Tweet.Media.All) == 0 {
		return nil, "aucun média dans ce post"
	}
	t := r.Tweet
	title := cleanTitle(t.Text, id)
	a.update(j, func() {
		j.Title, j.Uploader, j.Count = title, t.Author.ScreenName, len(t.Media.All)
		m := t.Media.All[0]
		if m.Thumbnail != "" {
			j.Thumb = m.Thumbnail
		} else if m.Type == "photo" {
			j.Thumb = m.URL
		}
	})
	dir := filepath.Join(o.OutDir, "Twitter")
	stem := sanitizeName(t.Author.ScreenName+" - "+title, 80) + " [" + id + "]"
	var files []string
	n := float64(len(t.Media.All))
	for i, m := range t.Media.All {
		u := m.URL
		if m.Type == "photo" && strings.Contains(u, "pbs.twimg.com") && !strings.Contains(u, "?") {
			u += "?name=orig"
		}
		name := stem
		if len(t.Media.All) > 1 {
			name = fmt.Sprintf("%s_%d", stem, i+1)
		}
		f, err := a.saveURL(ctx, j, u, nil, dir, name, float64(i)*100/n, float64(i+1)*100/n)
		if err != nil {
			if len(files) > 0 {
				break
			}
			return nil, err.Error()
		}
		files = append(files, f)
	}
	return files, ""
}

// ------------------------------------------------------------------ Pixiv

var pixivRe = regexp.MustCompile(`(?:artworks/|illust_id=|/i/)(\d+)`)

func pixivID(u string) string {
	if !hostMatch(hostOf(u), "pixiv.net") {
		return ""
	}
	if m := pixivRe.FindStringSubmatch(u); m != nil {
		return m[1]
	}
	return ""
}

type pxIllust struct {
	IllustTitle string
	UserName    string
	IllustType  int
	PageCount   int
	Urls        struct{ Original, Regular, Small, Thumb string }
}

type pxUgoira struct {
	Src         string
	OriginalSrc string
	Frames      []struct {
		File  string
		Delay int
	}
}

var errPixivLogin = errors.New("Cette œuvre Pixiv demande d'être connecté (R-18 ou réservé aux abonnés).\nClique sur « Pixiv » en bas pour te connecter, puis Réessayer.")

func pixivAPI(ctx context.Context, sess, p string, out any) error {
	b, err := fetchBytes(ctx, pixivBase+"/ajax/"+p, pixivHeaders(sess), 8<<20)
	if err != nil {
		return err
	}
	var r struct {
		Error   bool            `json:"error"`
		Message string          `json:"message"`
		Body    json.RawMessage `json:"body"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return errors.New("réponse Pixiv illisible")
	}
	if r.Error {
		if r.Message == "" {
			return errPixivLogin
		}
		return errors.New("Pixiv : " + r.Message)
	}
	return json.Unmarshal(r.Body, out)
}

func (a *App) runPixiv(ctx context.Context, j *Job, o jobOpts, ff string) ([]string, string) {
	id := pixivID(j.URL)
	var info pxIllust
	if err := pixivAPI(ctx, o.PixivSess, "illust/"+id, &info); err != nil {
		return nil, err.Error()
	}
	title := cleanTitle(info.IllustTitle, id)
	a.update(j, func() {
		j.Site, j.Title, j.Uploader = "Pixiv", title, info.UserName
		j.Count = max(1, info.PageCount)
		if t := firstNonEmpty(info.Urls.Small, info.Urls.Thumb, info.Urls.Regular); t != "" {
			j.Thumb = thumbURL(t)
		}
	})
	dir := filepath.Join(o.OutDir, "Pixiv")
	stem := sanitizeName(info.UserName+" - "+title, 90) + " [" + id + "]"

	if info.IllustType == 2 { // ugoira
		if ff == "" {
			return nil, "Les animations Pixiv ont besoin de ffmpeg : attends la fin de son installation (en haut à droite) puis Réessayer."
		}
		var meta pxUgoira
		if err := pixivAPI(ctx, o.PixivSess, "illust/"+id+"/ugoira_meta", &meta); err != nil {
			return nil, err.Error()
		}
		src := firstNonEmpty(meta.OriginalSrc, meta.Src)
		if src == "" || len(meta.Frames) == 0 {
			return nil, errPixivLogin.Error()
		}
		wantGif := o.Format == "gif" || o.Format == "mp3" || ((o.Format == "auto" || o.Format == "") && o.Gif)
		out, err := a.ugoira(ctx, j, ff, src, meta, dir, stem, wantGif)
		if err != nil {
			return nil, "Conversion de l'animation impossible : " + err.Error()
		}
		return []string{out}, ""
	}

	urls := []string{info.Urls.Original}
	if info.PageCount > 1 {
		var pages []struct {
			Urls struct{ Original string }
		}
		if err := pixivAPI(ctx, o.PixivSess, "illust/"+id+"/pages", &pages); err == nil && len(pages) > 0 {
			urls = urls[:0]
			for _, p := range pages {
				urls = append(urls, p.Urls.Original)
			}
		}
	}
	if urls[0] == "" {
		if o.PixivSess != "" {
			return nil, "Pixiv refuse l'accès à cette œuvre même connecté : vérifie que l'affichage R-18 est activé dans les réglages de ton compte Pixiv."
		}
		return nil, errPixivLogin.Error()
	}
	var files []string
	n := float64(len(urls))
	for i, u := range urls {
		name := stem
		if len(urls) > 1 {
			name = fmt.Sprintf("%s_p%d", stem, i)
		}
		f, err := a.saveURL(ctx, j, u, pixivHeaders(""), dir, name, float64(i)*100/n, float64(i+1)*100/n)
		if err != nil {
			if len(files) > 0 {
				break
			}
			return nil, "Téléchargement Pixiv impossible : " + err.Error()
		}
		files = append(files, f)
	}
	return files, ""
}

func firstNonEmpty(s ...string) string {
	for _, x := range s {
		if x != "" {
			return x
		}
	}
	return ""
}

func (a *App) ugoira(ctx context.Context, j *Job, ff, src string, meta pxUgoira, dir, stem string, gif bool) (string, error) {
	tmp, err := os.MkdirTemp(a.dataDir, "ugoira-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)

	zipPath := filepath.Join(tmp, "frames.zip")
	err = download(ctx, src, zipPath, pixivHeaders(""), func(p float64) { a.update(j, func() { j.Pct = p * 0.8 }) })
	if err != nil {
		return "", err
	}
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return "", err
	}
	have := map[string]bool{}
	for _, f := range zr.File {
		name := path.Base(f.Name)
		if name == "." || name == "/" || strings.ContainsAny(name, `\/`) {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			continue
		}
		out, err := os.Create(filepath.Join(tmp, name))
		if err == nil {
			_, _ = io.Copy(out, io.LimitReader(rc, 200<<20))
			out.Close()
			have[name] = true
		}
		rc.Close()
	}
	zr.Close()

	var list strings.Builder
	list.WriteString("ffconcat version 1.0\n")
	last, lastDelay := "", 0
	for _, fr := range meta.Frames {
		name := path.Base(fr.File)
		if !have[name] {
			continue
		}
		d := fr.Delay
		if d <= 0 {
			d = 100
		}
		// framerate 1000 : horodatage a la milliseconde (sinon arrondi a 1/25 s)
		fmt.Fprintf(&list, "file '%s'\noption framerate 1000\nduration %.3f\n", name, float64(d)/1000)
		last, lastDelay = name, d
	}
	if last == "" {
		return "", errors.New("aucune image dans l'animation")
	}
	if err := os.WriteFile(filepath.Join(tmp, "list.ffconcat"), []byte(list.String()), 0o644); err != nil {
		return "", err
	}

	a.update(j, func() { j.Phase, j.Pct = "convert", -1 })
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	ext := ".gif"
	if !gif {
		ext = ".mp4"
	}
	dst := uniquePath(filepath.Join(dir, stem+ext))
	tmpOut := filepath.Join(tmp, "out"+ext)
	args := []string{"-y", "-hide_banner", "-loglevel", "error", "-f", "concat", "-safe", "0", "-i", "list.ffconcat", "-fps_mode", "vfr"}
	if gif {
		args = append(args, "-vf", "scale='min(1280,iw)':-1:flags=lanczos,"+paletteVF, "-loop", "0", tmpOut)
	} else {
		args = append(args, "-vf", "scale=trunc(iw/2)*2:trunc(ih/2)*2", "-c:v", "libx264", "-pix_fmt", "yuv420p",
			"-crf", "18", "-movflags", "+faststart", tmpOut)
	}
	if err := runFF(ctx, ff, tmp, args); err != nil {
		return "", err
	}
	if gif { // ffmpeg ne sait pas fixer la duree de la derniere image : on corrige le fichier
		_ = setLastGIFDelay(tmpOut, (lastDelay+5)/10)
	}
	return dst, moveFile(tmpOut, dst)
}

func moveFile(src, dst string) error {
	// le dossier a pu etre supprime entre-temps par le rangement d'un autre telechargement
	_ = os.MkdirAll(filepath.Dir(dst), 0o755)
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	in, err := os.Open(src) // autre disque : copie
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(dst)
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	in.Close()
	return os.Remove(src)
}

// ------------------------------------------------------------------ ffmpeg : detection et conversion en GIF

const paletteVF = "split[s0][s1];[s0]palettegen=stats_mode=diff[p];[s1][p]paletteuse=dither=sierra2_4a:diff_mode=rectangle"

func runFF(ctx context.Context, ff, dir string, args []string) error {
	run := func(args []string) (string, error) {
		cmd := exec.CommandContext(ctx, ff, args...)
		cmd.Dir = dir
		hideWindow(cmd)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	out, err := run(args)
	if err != nil && strings.Contains(out, "fps_mode") { // vieux ffmpeg
		for i, a := range args {
			if a == "-fps_mode" {
				args[i] = "-vsync"
			}
		}
		out, err = run(args)
	}
	if err != nil {
		lines := strings.Split(strings.TrimSpace(out), "\n")
		if l := strings.TrimSpace(lines[len(lines)-1]); l != "" {
			return errors.New(l)
		}
		return err
	}
	return nil
}

type mediaInfo struct {
	audio    bool
	duration float64
	fps      float64
	width    int
}

var (
	durRe   = regexp.MustCompile(`Duration: (\d+):(\d+):(\d+(?:\.\d+)?)`)
	audioRe = regexp.MustCompile(`Stream #[^\n]*Audio:`)
	sizeRe  = regexp.MustCompile(`Stream #[^\n]*Video:[^\n]*?\b(\d{2,5})x(\d{2,5})\b`)
	fpsRe   = regexp.MustCompile(`Stream #[^\n]*Video:[^\n]*?([\d.]+) fps`)
)

func probe(ctx context.Context, ff, file string) (mediaInfo, bool) {
	cmd := exec.CommandContext(ctx, ff, "-hide_banner", "-i", file)
	hideWindow(cmd)
	out, _ := cmd.CombinedOutput() // code 1 attendu : pas de fichier de sortie
	s := string(out)
	var mi mediaInfo
	m := durRe.FindStringSubmatch(s)
	if m == nil {
		return mi, false
	}
	h, _ := strconv.ParseFloat(m[1], 64)
	mn, _ := strconv.ParseFloat(m[2], 64)
	sec, _ := strconv.ParseFloat(m[3], 64)
	mi.duration = h*3600 + mn*60 + sec
	mi.audio = audioRe.MatchString(s)
	if m := sizeRe.FindStringSubmatch(s); m != nil {
		mi.width, _ = strconv.Atoi(m[1])
	}
	if m := fpsRe.FindStringSubmatch(s); m != nil {
		mi.fps, _ = strconv.ParseFloat(m[1], 64)
	}
	return mi, true
}

// Modifie le delai (en centiemes de seconde) de la derniere image d'un GIF.
func setLastGIFDelay(file string, cs int) error {
	b, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	if len(b) < 13 || string(b[:3]) != "GIF" {
		return errors.New("pas un GIF")
	}
	i := 13
	if b[10]&0x80 != 0 { // table de couleurs globale
		i += 3 << (int(b[10]&7) + 1)
	}
	skipSub := func(i int) int { // saute une suite de sous-blocs
		for i < len(b) && b[i] != 0 {
			i += int(b[i]) + 1
		}
		return i + 1
	}
	lastGCE := -1
	for i < len(b) {
		switch b[i] {
		case 0x21: // extension
			if i+1 < len(b) && b[i+1] == 0xF9 && i+7 < len(b) {
				lastGCE = i
			}
			i = skipSub(i + 2)
		case 0x2C: // image
			if i+10 > len(b) {
				return errors.New("GIF tronqué")
			}
			flags := b[i+9]
			i += 10
			if flags&0x80 != 0 {
				i += 3 << (int(flags&7) + 1)
			}
			i = skipSub(i + 1) // code LZW minimal + donnees
		case 0x3B:
			i = len(b)
		default:
			return errors.New("GIF illisible")
		}
	}
	if lastGCE < 0 {
		return errors.New("aucun délai")
	}
	if cs < 2 {
		cs = 2
	}
	b[lastGCE+4], b[lastGCE+5] = byte(cs), byte(cs>>8)
	return os.WriteFile(file, b, 0o644)
}
