package main

// v4 : moteur de téléchargement accéléré (façon gestionnaire de téléchargements).
// - un fichier découpé en plusieurs connexions (jusqu'à 32), découpage dynamique :
//   une connexion qui a fini reprend la moitié du plus gros morceau restant ;
// - écriture directe dans le fichier final (.part pré-alloué) ;
// - reprise après coupure ou plantage : la progression n'est enregistrée qu'une fois
//   les données écrites sur le disque, et on vérifie taille / ETag / Last-Modified ;
// - nombre de connexions acceptées retenu par serveur ; limite de vitesse globale.

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// Demande de téléchargement d'un fichier (conservée pour reprendre après un redémarrage).
type FileReq struct {
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers,omitempty"`
	Dir     string            `json:"dir,omitempty"`    // dossier voulu (sinon dossier KasumiDL)
	Name    string            `json:"name,omitempty"`   // nom voulu (sinon déduit du serveur)
	Target  string            `json:"target,omitempty"` // chemin final retenu au premier lancement
	SHA256  string            `json:"sha256,omitempty"` // empreinte attendue (modèles IA)
	Size    int64             `json:"size,omitempty"`   // taille attendue
	NoSort  bool              `json:"noSort,omitempty"` // dossier imposé (modèles IA)
}

type seg struct {
	Start int64 `json:"s"`
	End   int64 `json:"e"` // exclu
	Pos   int64 `json:"p"` // prochain octet à écrire
	owner int
}

// Fichier <cible>.kdl à côté du .part : de quoi reprendre.
type fileState struct {
	URL     string `json:"url"`
	Size    int64  `json:"size"`
	ETag    string `json:"etag"`
	LastMod string `json:"lastMod"`
	Segs    []seg  `json:"segs"`
}

type probeInfo struct {
	final   string
	size    int64
	ranges  bool
	name    string
	ctype   string
	etag    string
	lastMod string
}

var (
	errTooMany  = errors.New("trop de connexions")
	fileExtsDL  = map[string]bool{}
	minStealLen = int64(1 << 20) // on ne coupe pas un morceau de moins de 2 Mo
)

func init() {
	for _, e := range strings.Fields(".zip .rar .7z .tar .gz .tgz .bz2 .xz .zst .iso .img .exe .msi .msix .appx .apk .xapk .dmg .deb .rpm " +
		".appimage .pdf .epub .cbz .cbr .doc .docx .xls .xlsx .ppt .pptx .odt .ods .csv .txt .psd .clip .kra .blend .fbx .obj .glb .vrm " +
		".pmx .unitypackage .safetensors .gguf .ckpt .pt .pth .bin .onnx .flac .wav .mp3 .m4a .ogg .opus .mkv .avi .ts .torrent .jar .bat .ttf .otf") {
		fileExtsDL[e] = true
	}
}

// Lien direct vers un fichier (archive, programme, document, modèle…) ?
func fileExt(u string) string {
	p, err := url.Parse(u)
	if err != nil {
		return ""
	}
	e := strings.ToLower(path.Ext(p.Path))
	if fileExtsDL[e] {
		return e
	}
	return ""
}

// ------------------------------------------------------------------ client HTTP

// Un client sans HTTP/2 : chaque connexion est une vraie connexion TCP séparée
// (sinon HTTP/2 regroupe tout sur une seule et l'accélération ne sert à rien).
func (a *App) segClient() *http.Client {
	a.clientOnce.Do(func() {
		tr := &http.Transport{
			Proxy: func(r *http.Request) (*url.URL, error) {
				a.mu.Lock()
				p := a.cfg.Proxy
				a.mu.Unlock()
				if p == "" {
					return http.ProxyFromEnvironment(r)
				}
				return url.Parse(p)
			},
			DialContext:           (&net.Dialer{Timeout: 20 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
			TLSNextProto:          map[string]func(string, *tls.Conn) http.RoundTripper{},
			MaxIdleConns:          128,
			MaxIdleConnsPerHost:   32,
			IdleConnTimeout:       60 * time.Second,
			TLSHandshakeTimeout:   20 * time.Second,
			ResponseHeaderTimeout: 40 * time.Second,
		}
		a.client = &http.Client{Transport: tr}
	})
	return a.client
}

func newReq(ctx context.Context, u string, hdr map[string]string) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", browserUA)
	req.Header.Set("Accept-Encoding", "identity") // pas de compression : les octets doivent correspondre aux plages
	for k, v := range hdr {
		if v != "" {
			req.Header.Set(k, v)
		}
	}
	return req, nil
}

func (a *App) probe(ctx context.Context, u string, hdr map[string]string) (probeInfo, error) {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	req, err := newReq(ctx, u, hdr)
	if err != nil {
		return probeInfo{}, err
	}
	req.Header.Set("Range", "bytes=0-0")
	resp, err := a.segClient().Do(req)
	if err != nil {
		return probeInfo{}, err
	}
	defer resp.Body.Close()
	_, _ = io.CopyN(io.Discard, resp.Body, 64*1024)
	pi := probeInfo{final: resp.Request.URL.String(), size: -1, ctype: resp.Header.Get("Content-Type"),
		etag: resp.Header.Get("ETag"), lastMod: resp.Header.Get("Last-Modified")}
	switch resp.StatusCode {
	case 206:
		pi.ranges = true
		if cr := resp.Header.Get("Content-Range"); cr != "" {
			if i := strings.LastIndex(cr, "/"); i >= 0 {
				if n, err := strconv.ParseInt(strings.TrimSpace(cr[i+1:]), 10, 64); err == nil {
					pi.size = n
				}
			}
		}
		if pi.size < 0 {
			pi.ranges = false
		}
	case 200:
		pi.size = resp.ContentLength
	case 416: // fichier vide
		pi.size = 0
	default:
		return pi, fmt.Errorf("HTTP %d sur %s", resp.StatusCode, shortURL(u))
	}
	pi.name = dispositionName(resp.Header.Get("Content-Disposition"))
	if pi.name == "" {
		if p, err := url.Parse(pi.final); err == nil {
			pi.name, _ = url.PathUnescape(path.Base(p.Path))
		}
		if pi.name == "/" || pi.name == "." {
			pi.name = ""
		}
	}
	if path.Ext(pi.name) == "" {
		if t, _, _ := mime.ParseMediaType(pi.ctype); t != "" && t != "application/octet-stream" {
			if e := extFromType(t); e != "" {
				pi.name += e
			} else if exts, _ := mime.ExtensionsByType(t); len(exts) > 0 {
				pi.name += exts[len(exts)-1]
			}
		}
	}
	return pi, nil
}

func dispositionName(cd string) string {
	if cd == "" {
		return ""
	}
	_, params, err := mime.ParseMediaType(cd)
	if err != nil {
		if i := strings.Index(strings.ToLower(cd), "filename="); i >= 0 {
			return strings.Trim(strings.TrimSpace(strings.Split(cd[i+9:], ";")[0]), `"'`)
		}
		return ""
	}
	return params["filename"] // mime décode déjà filename*=UTF-8''…
}

// ------------------------------------------------------------------ limite de vitesse globale

type limiter struct {
	mu     sync.Mutex
	tokens float64
	last   time.Time
}

// Attend le droit d'écrire n octets (rate en octets/s, 0 = illimité).
func (l *limiter) wait(ctx context.Context, n int, rate func() float64) error {
	for {
		r := rate()
		if r <= 0 {
			return nil
		}
		l.mu.Lock()
		now := time.Now()
		if l.last.IsZero() {
			l.last = now
		}
		l.tokens = math.Min(r, l.tokens+now.Sub(l.last).Seconds()*r) // au plus 1 s d'avance
		l.last = now
		if l.tokens >= float64(n) || l.tokens >= r {
			l.tokens -= float64(n)
			l.mu.Unlock()
			return nil
		}
		need := (float64(n) - l.tokens) / r
		l.mu.Unlock()
		d := time.Duration(math.Min(need, 0.2) * float64(time.Second))
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(d):
		}
	}
}

// Vitesse max en octets/s pour le moteur (réglage ou plage de nuit).
func (a *App) rateLimit() float64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	return float64(a.currentRateLocked()) * 1024 * 1024
}

// ------------------------------------------------------------------ connexions retenues par serveur

func (a *App) hostsPath() string { return filepath.Join(a.dataDir, "hosts.json") }

func (a *App) hostLimit(host string) int {
	a.hostMu.Lock()
	defer a.hostMu.Unlock()
	if a.hosts == nil {
		a.hosts = map[string]int{}
		if b, err := os.ReadFile(a.hostsPath()); err == nil {
			_ = json.Unmarshal(b, &a.hosts)
		}
	}
	return a.hosts[host]
}

func (a *App) setHostLimit(host string, n int) {
	a.hostMu.Lock()
	if a.hosts == nil {
		a.hosts = map[string]int{}
	}
	if old := a.hosts[host]; old != 0 && old <= n {
		a.hostMu.Unlock()
		return
	}
	a.hosts[host] = n
	b, _ := json.MarshalIndent(a.hosts, "", " ")
	a.hostMu.Unlock()
	_ = os.WriteFile(a.hostsPath(), b, 0o644)
}

// ------------------------------------------------------------------ téléchargement

type connStat struct {
	bytes  int64
	active bool
}

type engine struct {
	a      *App
	j      *Job
	f      *os.File
	st     *fileState
	url    string
	hdr    map[string]string
	ranges bool
	mu     sync.Mutex
	conns  map[int]*connStat
	cancel context.CancelFunc
	err    error
	host   string
	maxC   int
}

func statePath(target string) string { return target + ".kdl" }

func (e *engine) saveState() {
	e.mu.Lock()
	snap := *e.st
	snap.Segs = append([]seg(nil), e.st.Segs...)
	e.mu.Unlock()
	if !e.ranges {
		return // sans plages, impossible de reprendre au milieu
	}
	if e.f.Sync() != nil { // d'abord les données sur le disque…
		return
	}
	b, _ := json.Marshal(snap) // …ensuite seulement la progression
	tmp := statePath(e.j.Target) + ".tmp"
	if os.WriteFile(tmp, b, 0o644) == nil {
		_ = os.Rename(tmp, statePath(e.j.Target))
	}
}

func (e *engine) doneBytes() int64 {
	var d int64
	for _, s := range e.st.Segs {
		d += s.Pos - s.Start
	}
	return d
}

// Prochain morceau pour la connexion id (a appeler avec e.mu verrouille).
func (e *engine) nextLocked(id int) *seg {
	for i := range e.st.Segs {
		s := &e.st.Segs[i]
		if s.owner < 0 && s.Pos < s.End {
			s.owner = id
			return s
		}
	}
	if !e.ranges {
		return nil
	}
	var big *seg
	for i := range e.st.Segs {
		s := &e.st.Segs[i]
		if s.owner >= 0 && s.End-s.Pos >= 2*minStealLen && (big == nil || s.End-s.Pos > big.End-big.Pos) {
			big = s
		}
	}
	if big == nil {
		return nil
	}
	mid := big.Pos + (big.End-big.Pos)/2
	ns := seg{Start: mid, End: big.End, Pos: mid, owner: id}
	big.End = mid
	e.st.Segs = append(e.st.Segs, ns)
	return &e.st.Segs[len(e.st.Segs)-1]
}

// Index du morceau (les pointeurs changent quand la liste grandit).
func (e *engine) find(start int64) *seg {
	for i := range e.st.Segs {
		if e.st.Segs[i].Start == start {
			return &e.st.Segs[i]
		}
	}
	return nil
}

func (e *engine) worker(ctx context.Context, id int, wg *sync.WaitGroup) {
	defer wg.Done()
	for {
		e.mu.Lock()
		s := e.nextLocked(id)
		var start int64
		if s != nil {
			start = s.Start
		}
		e.mu.Unlock()
		if s == nil {
			return
		}
		err := e.fetch(ctx, id, start)
		e.mu.Lock()
		if cur := e.find(start); cur != nil {
			cur.owner = -1
		}
		e.mu.Unlock()
		switch {
		case err == nil:
		case errors.Is(err, errTooMany):
			e.a.setHostLimit(e.host, max(1, e.activeConns()))
			return // le serveur n'en veut pas plus : cette connexion s'arrête, les autres finissent
		default:
			e.fail(err)
			return
		}
	}
}

func (e *engine) activeConns() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	n := 0
	for _, c := range e.conns {
		if c.active {
			n++
		}
	}
	return n
}

func (e *engine) fail(err error) {
	e.mu.Lock()
	if e.err == nil {
		e.err = err
	}
	e.mu.Unlock()
	e.cancel()
}

// Télécharge le morceau qui commence à start, avec nouvelles tentatives.
func (e *engine) fetch(ctx context.Context, id int, start int64) error {
	e.mu.Lock()
	cs := e.conns[id]
	if cs == nil {
		cs = &connStat{}
		e.conns[id] = cs
	}
	e.mu.Unlock()
	setActive := func(b bool) { e.mu.Lock(); cs.active = b; e.mu.Unlock() }
	defer setActive(false)
	buf := make([]byte, 128*1024)
	fails := 0
	for {
		e.mu.Lock()
		s := e.find(start)
		from, to := s.Pos, s.End
		e.mu.Unlock()
		if from >= to {
			return nil
		}
		req, err := newReq(ctx, e.url, e.hdr)
		if err != nil {
			return err
		}
		if e.ranges {
			req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", from, to-1))
		}
		resp, err := e.a.segClient().Do(req)
		if err == nil {
			switch {
			case e.ranges && resp.StatusCode == 206:
			case !e.ranges && resp.StatusCode == 200:
			case resp.StatusCode == 429 || resp.StatusCode == 503:
				resp.Body.Close()
				if e.activeConns() > 0 {
					return errTooMany
				}
				err = fmt.Errorf("serveur occupé (HTTP %d)", resp.StatusCode)
			case resp.StatusCode == 200 && e.ranges:
				resp.Body.Close()
				if e.activeConns() > 0 {
					return errTooMany // ce serveur ne découpe plus : on laisse les autres connexions
				}
				err = errors.New("le serveur ne permet plus la reprise")
			case resp.StatusCode == 401 || resp.StatusCode == 403 || resp.StatusCode == 404 || resp.StatusCode == 410:
				resp.Body.Close()
				return fmt.Errorf("HTTP %d sur %s (lien expiré ou accès refusé)", resp.StatusCode, shortURL(e.url))
			default:
				resp.Body.Close()
				err = fmt.Errorf("HTTP %d sur %s", resp.StatusCode, shortURL(e.url))
			}
		}
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			fails++
			if fails > 8 {
				return err
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Duration(min(fails*fails, 30)) * time.Second):
			}
			continue
		}
		setActive(true)
		progressed := false
		var rerr error
		for {
			n, re := resp.Body.Read(buf)
			if n > 0 {
				if err := e.a.limit.wait(ctx, n, e.a.rateLimit); err != nil {
					resp.Body.Close()
					return err
				}
				e.mu.Lock()
				s := e.find(start)
				pos, end := s.Pos, s.End
				e.mu.Unlock()
				w := int64(n)
				if pos+w > end {
					w = end - pos
				}
				if w > 0 {
					if _, err := e.f.WriteAt(buf[:w], pos); err != nil {
						resp.Body.Close()
						return fmt.Errorf("écriture impossible : %w", err)
					}
					e.mu.Lock()
					s = e.find(start)
					s.Pos += w
					cs.bytes += w
					e.mu.Unlock()
					progressed = true
				}
				if pos+w >= end {
					break // morceau fini (ou raccourci par une autre connexion)
				}
			}
			if re != nil {
				rerr = re
				break
			}
		}
		resp.Body.Close()
		setActive(false)
		if rerr == io.EOF {
			e.mu.Lock()
			s := e.find(start)
			if s.End == math.MaxInt64 { // taille inconnue : fin du flux = fin du fichier
				s.End = s.Pos
				e.st.Size = s.Pos
			}
			left := s.End - s.Pos
			e.mu.Unlock()
			if left <= 0 {
				return nil
			}
			rerr = io.ErrUnexpectedEOF
		}
		if rerr == nil {
			continue
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !e.ranges { // sans reprise possible : on recommence depuis le début
			e.mu.Lock()
			s := e.find(start)
			s.Pos = s.Start
			e.mu.Unlock()
		}
		if progressed {
			fails = 0
		}
		fails++
		if fails > 8 {
			return fmt.Errorf("connexion perdue (%v)", rerr)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Duration(min(fails, 10)) * time.Second):
		}
	}
}

// Télécharge un fichier avec le moteur accéléré. Renvoie le chemin final.
func (a *App) runFile(ctx context.Context, j *Job, o jobOpts, r *FileReq) (string, error) {
	hdr := map[string]string{}
	for k, v := range r.Headers {
		hdr[k] = v
	}
	if c := cookieHeader(o.Jar, r.URL); c != "" && hdr["Cookie"] == "" {
		hdr["Cookie"] = c
	}
	a.update(j, func() { j.Phase = "probe" })
	pi, err := a.probe(ctx, r.URL, hdr)
	if err != nil {
		return "", err
	}
	if strings.HasPrefix(strings.ToLower(pi.ctype), "text/html") && fileExt(r.URL) == "" && r.Name == "" {
		return "", errHTML
	}
	if r.Size > 0 && pi.size > 0 && r.Size != pi.size {
		a.updLog("taille annoncee differente pour %s : %d / %d", shortURL(r.URL), r.Size, pi.size)
	}
	name := r.Name
	if name == "" || (filepath.Ext(name) == "" && filepath.Ext(pi.name) != "") {
		name = pi.name // le nom du serveur est plus complet que celui proposé par le navigateur
	}
	if name == "" {
		name = "telechargement"
	}
	if !utf8.ValidString(name) { // en-tete en Latin-1
		rs := make([]rune, 0, len(name))
		for i := 0; i < len(name); i++ {
			rs = append(rs, rune(name[i]))
		}
		name = string(rs)
	}
	ext := filepath.Ext(name)
	if len(ext) > 12 || strings.ContainsAny(ext, " ") {
		ext = ""
	}
	name = sanitizeName(strings.TrimSuffix(name, ext), 150)
	if e := strings.Trim(sanitizeName(strings.TrimPrefix(ext, "."), 11), "."); ext != "" && e != "" {
		name += "." + strings.ToLower(e)
	}
	dir := r.Dir
	if dir == "" {
		dir = o.OutDir
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}

	// reprise ?
	var st *fileState
	target := r.Target
	if target != "" {
		if b, err := os.ReadFile(statePath(target)); err == nil {
			var old fileState
			if json.Unmarshal(b, &old) == nil && old.URL == r.URL && old.Size == pi.size && pi.ranges &&
				(old.ETag == "" || pi.etag == "" || old.ETag == pi.etag) &&
				(old.LastMod == "" || pi.lastMod == "" || old.LastMod == pi.lastMod) {
				if fi, err := os.Stat(target + ".part"); err == nil && fi.Size() == old.Size {
					st = &old
				}
			}
		}
		if st == nil {
			_ = os.Remove(target + ".part")
			_ = os.Remove(statePath(target))
		}
	}
	if target == "" || st == nil && filepath.Dir(target) != filepath.Clean(dir) {
		target = uniquePath(filepath.Join(dir, name))
		for i := 2; fileBusy(target); i++ { // un autre téléchargement prépare déjà ce nom
			target = uniquePath(filepath.Join(dir, fmt.Sprintf("%s (%d)%s", strings.TrimSuffix(name, filepath.Ext(name)), i, filepath.Ext(name))))
		}
	}
	r.Target = target
	a.update(j, func() {
		j.Target, j.Size, j.Ranges, j.Phase = target, pi.size, pi.ranges, ""
		if j.Title == "" || j.Title == j.URL {
			j.Title = filepath.Base(target)
		}
	})
	a.saveQueue()

	flags := os.O_RDWR | os.O_CREATE
	if st == nil {
		flags |= os.O_TRUNC
	}
	f, err := os.OpenFile(target+".part", flags, 0o644)
	if err != nil {
		return "", err
	}
	if st == nil {
		st = &fileState{URL: r.URL, Size: pi.size, ETag: pi.etag, LastMod: pi.lastMod}
		if pi.size > 0 {
			_ = f.Truncate(pi.size) // pré-allocation
		}
	}

	host := hostOf(pi.final)
	a.mu.Lock()
	want := a.cfg.Connections
	a.mu.Unlock()
	if lim := a.hostLimit(host); lim > 0 && lim < want {
		want = lim
	}
	if !pi.ranges || pi.size <= 0 {
		want = 1
	} else if n := int(pi.size/(2*minStealLen)) + 1; n < want {
		want = n // petit fichier : inutile d'ouvrir 32 connexions
	}
	if len(st.Segs) == 0 {
		switch {
		case pi.size == 0:
		case pi.size < 0:
			st.Segs = []seg{{Start: 0, End: math.MaxInt64}}
		default:
			part := pi.size / int64(want)
			for i := 0; i < want; i++ {
				s := int64(i) * part
				e := s + part
				if i == want-1 {
					e = pi.size
				}
				st.Segs = append(st.Segs, seg{Start: s, End: e, Pos: s})
			}
		}
	}
	for i := range st.Segs {
		st.Segs[i].owner = -1
	}

	ectx, cancel := context.WithCancel(ctx)
	defer cancel()
	e := &engine{a: a, j: j, f: f, st: st, url: pi.final, hdr: hdr, ranges: pi.ranges, conns: map[int]*connStat{},
		cancel: cancel, host: host, maxC: want}
	if !pi.ranges {
		e.url = r.URL
	}
	started, startDone := time.Now(), e.doneBytes()
	var wg sync.WaitGroup
	for i := 0; i < want; i++ {
		wg.Add(1)
		go e.worker(ectx, i, &wg)
	}
	stop := make(chan struct{})
	go e.monitor(stop, started, startDone)
	wg.Wait()
	for retry := 0; retry < 3; retry++ { // des connexions se sont arretees en meme temps : on termine avec une seule
		e.mu.Lock()
		left := e.err == nil && ectx.Err() == nil
		if left {
			left = false
			for _, s := range st.Segs {
				if s.Pos < s.End {
					left = true
				}
			}
		}
		e.mu.Unlock()
		if !left {
			break
		}
		wg.Add(1)
		e.worker(ectx, 100+retry, &wg)
	}
	close(stop)

	e.mu.Lock()
	ferr := e.err
	complete := true
	for _, s := range st.Segs {
		if s.Pos < s.End {
			complete = false
		}
	}
	e.mu.Unlock()
	if ferr == nil && ctx.Err() != nil {
		ferr = ctx.Err()
	}
	if ferr == nil && !complete {
		ferr = errors.New("téléchargement incomplet")
	}
	if ferr != nil {
		e.saveState()
		f.Close()
		if !pi.ranges {
			_ = os.Remove(target + ".part")
		}
		return "", ferr
	}
	if st.Size >= 0 {
		_ = f.Truncate(st.Size)
	}
	_ = f.Sync()
	f.Close()
	final := target
	if _, err := os.Stat(final); err == nil {
		final = uniquePath(final)
	}
	if err := os.Rename(target+".part", final); err != nil {
		return "", err
	}
	_ = os.Remove(statePath(target))
	took := time.Since(started).Seconds()
	a.update(j, func() {
		j.Target, j.Pct, j.Done, j.Size, j.Speed, j.ETA, j.Conns, j.SegMap = final, 100, st.Size, st.Size, 0, 0, 0, nil
		if took > 0 {
			j.AvgSpeed = float64(st.Size-startDone) / took
		}
		j.Took = int(took)
	})
	if r.SHA256 != "" {
		if err := a.verifyFile(ctx, j, final, r.SHA256); err != nil {
			if j.Sha == "bad" {
				_ = os.Remove(final) // un modèle abîmé ferait planter ComfyUI / LM Studio
			}
			return "", err
		}
	}
	return final, nil
}

var errHTML = errors.New("page web, pas un fichier")

// Un autre téléchargement en cours écrit-il déjà ce fichier ?
func fileBusy(target string) bool {
	_, err := os.Stat(target + ".part")
	return err == nil
}

// Toutes les 0,5 s : vitesse, temps restant, carte des morceaux ; toutes les 2 s : sauvegarde pour la reprise.
func (e *engine) monitor(stop chan struct{}, started time.Time, startDone int64) {
	t := time.NewTicker(500 * time.Millisecond)
	defer t.Stop()
	lastDone, lastT := startDone, time.Now()
	speed := 0.0
	tick := 0
	for {
		select {
		case <-stop:
			return
		case now := <-t.C:
			tick++
			e.mu.Lock()
			done := e.doneBytes()
			size := e.st.Size
			n := 0
			for _, c := range e.conns {
				if c.active {
					n++
				}
			}
			var sm [][3]float64
			if size > 0 {
				for _, s := range e.st.Segs {
					sm = append(sm, [3]float64{float64(s.Start) / float64(size), float64(min(s.End, size)) / float64(size), float64(s.Pos) / float64(size)})
				}
				if len(sm) > 96 {
					sm = sm[:96]
				}
			}
			e.mu.Unlock()
			inst := float64(done-lastDone) / now.Sub(lastT).Seconds()
			lastDone, lastT = done, now
			if speed == 0 {
				speed = inst
			} else {
				speed = speed*0.7 + inst*0.3
			}
			eta := -1
			if size > 0 && speed > 1 {
				eta = int(float64(size-done) / speed)
			}
			e.a.update(e.j, func() {
				j := e.j
				j.Done, j.Size, j.Speed, j.ETA, j.Conns, j.SegMap = done, size, speed, eta, n, sm
				if size > 0 {
					j.Pct = float64(done) * 100 / float64(size)
				} else {
					j.Pct = -1
				}
				if tick%2 == 0 {
					j.Hist = append(j.Hist, speed)
					if len(j.Hist) > 120 {
						j.Hist = j.Hist[len(j.Hist)-120:]
					}
				}
			})
			if tick%4 == 0 {
				e.saveState()
			}
		}
	}
}

// Calcule l'empreinte SHA-256 (et la compare si on en attend une).
func (a *App) verifyFile(ctx context.Context, j *Job, file, want string) error {
	a.update(j, func() { j.Phase, j.Sha, j.Pct = "verify", "computing", 0 })
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	fi, _ := f.Stat()
	h := sha256.New()
	buf := make([]byte, 1<<20)
	var done int64
	last := time.Now()
	for {
		n, err := f.Read(buf)
		if n > 0 {
			h.Write(buf[:n])
			done += int64(n)
			if time.Since(last) > 300*time.Millisecond && fi.Size() > 0 {
				p := float64(done) * 100 / float64(fi.Size())
				a.update(j, func() { j.Pct = p })
				last = time.Now()
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	sum := hex.EncodeToString(h.Sum(nil))
	ok := want == "" || strings.EqualFold(sum, want)
	a.update(j, func() {
		j.Phase, j.ShaVal, j.Pct = "", sum, 100
		j.Sha = "ok"
		if want == "" {
			j.Sha = "done"
		} else if !ok {
			j.Sha = "bad"
		}
	})
	if !ok {
		go a.buddyEmit("dl.verifybad", map[string]any{"name": filepath.Base(file)}, 0)
		return errors.New("fichier abîmé : l'empreinte SHA-256 ne correspond pas. Re-télécharge-le avec ↻")
	}
	return nil
}
