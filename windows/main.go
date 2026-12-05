// ClipDL - telechargeur de videos X / Instagram / TikTok (et tout ce que yt-dlp gere).
//
// Un seul .exe : il telecharge yt-dlp et ffmpeg au premier lancement dans
// %LOCALAPPDATA%\ClipDL\bin, sert une petite interface en local et l'ouvre
// dans une fenetre d'application (Edge/Chrome en mode --app).
package main

import (
	"archive/zip"
	"bufio"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

//go:embed ui.html mini.html done.html icon.png icon256.png themes/*.jpg
var assets embed.FS

// Themes disponibles (le premier est celui par defaut).
var themeIDs = []string{"bureau", "plage", "duo"}

const (
	appVersion = "5.3.7"
	fixedPort  = 47391
	ytdlpURL   = "https://github.com/yt-dlp/yt-dlp/releases/latest/download/yt-dlp.exe"
	ffmpegURL  = "https://github.com/yt-dlp/FFmpeg-Builds/releases/download/latest/ffmpeg-master-latest-win64-gpl.zip"
	denoURL    = "https://github.com/denoland/deno/releases/latest/download/deno-x86_64-pc-windows-msvc.zip"
	outTmpl    = "%(extractor_key)s/%(uploader,uploader_id,channel|Inconnu).40B - %(title,id).70B [%(id)s].%(ext)s"
	workers    = 2
	updateEach = 24 * time.Hour
)

// ------------------------------------------------------------------ types

type Config struct {
	OutDir       string `json:"outDir"`
	Watch        bool   `json:"watch"`
	AudioOnly    bool   `json:"audioOnly"`
	Cookies      string `json:"cookies"`
	Gif          bool   `json:"gif"`
	PixivSession string `json:"pixivSession"`
	Sort         string `json:"sort"`         // type | site
	SortRoot     string `json:"sortRoot"`     // windows (Images/Videos/Musique) | clipdl
	SortSite     bool   `json:"sortSite"`     // sous-dossier par site
	Background   bool   `json:"background"`   // reste dans la zone de notification quand on ferme la fenetre
	ToldBack     bool   `json:"toldBack"`     // astuce "ClipDL reste actif" deja montree
	NotifyDetect bool   `json:"notifyDetect"` // petite notif quand un lien est detecte
	Theme        string `json:"theme"`
	ThemeV       int    `json:"themeV"`
	SeenVersion  string `json:"seenVersion"` // dernière version lancée (scène « mise à jour installée »)
	// 5.3 : compagnons chibis
	Buddy        bool          `json:"buddy"`
	BuddySfx     string        `json:"buddySfx"` // melange | manga | comics | none
	BuddySound   bool          `json:"buddySound"`
	BuddyVolume  int           `json:"buddyVolume"`
	BuddyCorner  string        `json:"buddyCorner"` // br | bl
	DoneTotal    int           `json:"doneTotal"`   // 2 = le fond « Soirée téléchargements » a été proposé
	CustomThemes []CustomTheme `json:"customThemes"`
	LastUpdate   int64         `json:"lastUpdate"`

	// v3.8 : section Parametres
	DefaultFormat string   `json:"defaultFormat"` // auto | mp4 | mkv | gif | mp3 (liens copies, extension)
	MaxHeight     int      `json:"maxHeight"`     // qualite video max (0 = la meilleure)
	Mp3Quality    string   `json:"mp3Quality"`    // best | 320 | 192 | 128
	EmbedSubs     bool     `json:"embedSubs"`     // sous-titres FR/EN integres
	EmbedMeta     bool     `json:"embedMeta"`     // titre, auteur, date dans le fichier
	Mp3Cover      bool     `json:"mp3Cover"`      // miniature en pochette des MP3
	GifMaxSec     int      `json:"gifMaxSec"`     // GIF auto : duree max
	GifWidth      int      `json:"gifWidth"`      // largeur max des GIF (0 = d'origine)
	GifFps        int      `json:"gifFps"`        // images/s max des GIF (0 = d'origine)
	Parallel      int      `json:"parallel"`      // telechargements simultanes
	RateLimit     int      `json:"rateLimit"`     // Mo/s (0 = illimite)
	PlaylistMax   int      `json:"playlistMax"`   // elements max d'une playlist / d'un album (0 = tout)
	NameTmpl      string   `json:"nameTmpl"`      // author | title | date
	WatchSites    []string `json:"watchSites"`    // sites surveilles dans le presse-papiers
	Hotkey        bool     `json:"hotkey"`        // Ctrl+Alt+D
	NotifyDone    bool     `json:"notifyDone"`
	NotifyError   bool     `json:"notifyError"`
	NotifySound   bool     `json:"notifySound"`
	KeepHistory   bool     `json:"keepHistory"`
	SkipDupes     bool     `json:"skipDupes"`
	AutoCheck     bool     `json:"autoCheck"`
	AutoInstall   bool     `json:"autoInstall"`
	Proxy         string   `json:"proxy"`
	ExtraArgs     string   `json:"extraArgs"`
	UIScale       int      `json:"uiScale"`
	BgDim         int      `json:"bgDim"`
	Blur          int      `json:"blur"`
	Compact       bool     `json:"compact"`
	Motion        bool     `json:"motion"`

	// v4 : moteur accelere, capture navigateur, modeles IA, planification
	Connections  int    `json:"connections"`  // connexions par fichier (1 a 32)
	Capture      bool   `json:"capture"`      // l'extension envoie les telechargements du navigateur
	CaptureMinMB int    `json:"captureMinMB"` // taille mini pour capturer (0 = tout)
	CaptureSkip  string `json:"captureSkip"`  // extensions laissees au navigateur (".pdf .torrent")
	DoneWindow   bool   `json:"doneWindow"`   // petite fenetre « termine » pour les fichiers
	HFToken      string `json:"hfToken"`
	HFMirror     bool   `json:"hfMirror"` // hf-mirror.com
	CivitaiToken string `json:"civitaiToken"`
	ComfyDir     string `json:"comfyDir"`    // dossier models de ComfyUI
	LMStudioDir  string `json:"lmstudioDir"` // dossier models de LM Studio
	GGUFQuant    string `json:"ggufQuant"`   // quantification preferee
	VerifyHash   bool   `json:"verifyHash"`  // verifier le SHA-256 des modeles
	NightStart   string `json:"nightStart"`  // "01:00"
	NightEnd     string `json:"nightEnd"`    // "07:00"
	NightRate    int    `json:"nightRate"`   // Mo/s pendant la plage (0 = illimite)
	NightAfter   string `json:"nightAfter"`  // "" | "sleep" | "shutdown" quand la file de nuit est finie
}

type Setup struct {
	Ready   bool    `json:"ready"`
	Msg     string  `json:"msg"`
	Pct     float64 `json:"pct"`
	FFmpeg  string  `json:"ffmpeg"` // ok | installing | missing
	Deno    string  `json:"deno"`   // moteur JavaScript requis par yt-dlp pour YouTube
	Version string  `json:"version"`
	Fatal   string  `json:"fatal"`
}

type jobOpts struct {
	OutDir    string
	Audio     bool
	Cookies   string
	Gif       bool
	Format    string      // auto | mp4 | mkv | gif | mp3
	Jar       []extCookie // cookies envoyes par l'extension pour ce lien
	PixivSess string

	MaxHeight   int
	Mp3Quality  string
	Subs, Meta  bool
	Cover       bool
	GifMaxSec   int
	GifWidth    int
	GifFps      int
	RateLimit   int
	PlaylistMax int
	NameTmpl    string
	Proxy       string
	Extra       []string
}

// Cookie tel que renvoye par chrome.cookies.getAll
type extCookie struct {
	Domain     string  `json:"domain"`
	Path       string  `json:"path"`
	Name       string  `json:"name"`
	Value      string  `json:"value"`
	Secure     bool    `json:"secure"`
	HTTPOnly   bool    `json:"httpOnly"`
	HostOnly   bool    `json:"hostOnly"`
	Expiration float64 `json:"expirationDate"`
}

type PixivState struct {
	Connected bool   `json:"connected"`
	Name      string `json:"name"`
	Premium   bool   `json:"premium"`
	Checking  bool   `json:"checking"`
	Err       string `json:"err"`
}

var validFormats = map[string]bool{"auto": true, "mp4": true, "mkv": true, "gif": true, "mp3": true, "file": true}

type Job struct {
	ID       int      `json:"id"`
	URL      string   `json:"url"`
	Site     string   `json:"site"`
	Status   string   `json:"status"` // pending | running | done | error | canceled
	Title    string   `json:"title"`
	Uploader string   `json:"uploader"`
	Thumb    string   `json:"thumb"`
	Pct      float64  `json:"pct"`
	Part     int      `json:"part"`
	Count    int      `json:"count"`
	Files    []string `json:"files"`
	Err      string   `json:"err"`
	Phase    string   `json:"phase"`
	Format   string   `json:"format"`
	Time     int64    `json:"time"` // fin du telechargement (unix)
	Old      bool     `json:"old"`  // vient de l'historique d'une session precedente

	// v4 : fichiers (moteur accelere) et modeles IA
	Kind     string       `json:"kind"`  // "" (video/media) | file | model
	Queue    string       `json:"queue"` // "" (tout de suite) | night
	Target   string       `json:"target"`
	Size     int64        `json:"size"`
	Done     int64        `json:"done"`
	Speed    float64      `json:"speed"` // octets/s
	ETA      int          `json:"eta"`   // s (-1 = inconnu)
	Conns    int          `json:"conns"`
	Ranges   bool         `json:"ranges"`
	SegMap   [][3]float64 `json:"segMap,omitempty"`
	Hist     []float64    `json:"hist,omitempty"`
	AvgSpeed float64      `json:"avgSpeed"`
	Took     int          `json:"took"`
	Sha      string       `json:"sha"` // computing | ok | bad | done
	ShaVal   string       `json:"shaVal"`
	Dest     string       `json:"dest"`              // modele : dossier choisi
	Choices  []ModelFile  `json:"choices,omitempty"` // modele : fichiers proposes
	Note     string       `json:"note"`

	req                             *FileReq
	pausing                         bool
	choosing                        bool
	buddyStart, buddyFast, buddyBig bool // scènes des compagnons déjà jouées pour ce téléchargement

	opts     jobOpts
	cmd      *exec.Cmd
	stop     context.CancelFunc
	canceled bool
}

type State struct {
	Jobs       []*Job            `json:"jobs"`
	Cfg        Config            `json:"cfg"`
	Setup      Setup             `json:"setup"`
	ClipHint   string            `json:"clipHint"`
	Platform   string            `json:"platform"`
	Startup    bool              `json:"startup"`
	CanStartup bool              `json:"canStartup"`
	Pixiv      PixivState        `json:"pixiv"`
	Roots      map[string]string `json:"roots"`
	Version    string            `json:"version"`
	Update     *UpdateInfo       `json:"update"`

	AfterDone   string       `json:"afterDone"`
	Power       string       `json:"power"`     // extinction / veille programmee
	PowerLeft   int          `json:"powerLeft"` // secondes
	Night       bool         `json:"night"`     // dans la plage de nuit
	ModelDirs   ModelDirs    `json:"modelDirs"`
	Speed       float64      `json:"speed"` // vitesse totale
	WatchGroups []watchGroup `json:"watchGroups"`
	HotkeyErr   string       `json:"hotkeyErr"`
	UICmd       string       `json:"uiCmd"`
	UICmdSeq    int          `json:"uiCmdSeq"`
	DataDir     string       `json:"dataDir"`
	MaxWorkers  int          `json:"maxWorkers"`
	DiskFree    int64        `json:"diskFree"` // octets libres sur le disque du dossier KasumiDL (-1 = inconnu)
}

type App struct {
	mu        sync.Mutex
	cfg       Config
	jobs      []*Job
	nextID    int
	setup     Setup
	clipHint  string
	seen      map[string]bool
	clients   map[chan []byte]struct{}
	lastSeen  time.Time
	started   time.Time
	setupBusy bool
	startup   bool // lancement auto a l'ouverture de session (= reste en arriere-plan)
	keepAlive bool // lance par l'extension : reste en arriere-plan
	uiFocused bool // la fenetre ClipDL est au premier plan
	upd       *UpdateInfo
	pixiv     PixivState
	slot      *sync.Cond // telechargements simultanes (cfg.Parallel)
	running   int
	histSave  chan struct{}
	hotkeyErr string
	uiCmd     string
	uiCmdSeq  int
	uiCmdAt   time.Time

	limit      limiter
	clientOnce sync.Once
	client     *http.Client
	hostMu     sync.Mutex
	hosts      map[string]int
	afterDone  string // "" | sleep | shutdown (une fois, quand tout est fini)
	buddy      buddyHub
	powerAt    time.Time
	powerWhat  string
	mdirs      *ModelDirs
	mdirsCfg   string

	dataDir, binDir, ytdlp string
	ffmpegDir              string
	hasFFmpeg              bool
	denoPath               string
	denoDone               chan struct{}
	offline                bool

	queue   chan int
	ready   chan struct{}
	changed chan struct{}
	host    string
}

// ------------------------------------------------------------------ main

func main() {
	startupLaunch, installExt, protoLaunch, restartLaunch := false, false, false, false
	var argURLs []string
	argFormat := "auto"
	for _, arg := range os.Args[1:] {
		low := strings.ToLower(arg)
		switch {
		case arg == "--startup" || arg == "/startup":
			startupLaunch = true
		case arg == "--install-extension":
			installExt = true
		case arg == "--restart": // relance demandee par KasumiDL lui-meme : on laisse l'ancien se fermer
			time.Sleep(1500 * time.Millisecond)
			restartLaunch = true
		case strings.HasPrefix(low, "clipdl:"): // lance par l'extension (clipdl://start ou clipdl://add?url=…)
			protoLaunch = true
			if u, f := parseProto(arg); u != "" {
				argURLs, argFormat = append(argURLs, u), f
			}
		case strings.HasPrefix(low, "http://") || strings.HasPrefix(low, "https://"):
			argURLs = append(argURLs, arg)
		}
	}
	a := newApp()
	if installExt {
		a.installExtension()
		return
	}
	ensureProtocol()

	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", fixedPort))
	if err != nil {
		if pingExisting(fixedPort) { // deja lance : on lui transmet les liens / on rouvre la fenetre
			if len(argURLs) > 0 {
				forwardAdd(fixedPort, argURLs, argFormat)
			} else if !startupLaunch && !protoLaunch && !focusAppWindow() { // une seule fenetre
				openAppWindow(fmt.Sprintf("http://127.0.0.1:%d/", fixedPort))
			}
			return
		}
		if ln, err = net.Listen("tcp", "127.0.0.1:0"); err != nil {
			fatalBox("KasumiDL", "Impossible de démarrer : "+err.Error())
			return
		}
	}
	port := ln.Addr().(*net.TCPAddr).Port
	a.host = fmt.Sprintf("127.0.0.1:%d", port)

	go a.broadcaster()
	go a.setupRoutine()
	for i := 0; i < maxWorkers; i++ {
		go a.worker()
	}
	go a.historyWriter()
	go a.scheduler()
	go a.watchClipboard()
	go a.idleExit()
	go runTray(a)
	a.keepAlive = protoLaunch
	if len(argURLs) > 0 {
		a.addURLsWith(argURLs, argFormat, nil)
	}
	if a.cfg.PixivSession != "" && !a.offline {
		go a.verifyPixiv(a.cfg.PixivSession)
	}
	if !a.offline {
		go a.updateLoop()
	}
	if _, err := os.Stat(a.extensionDir()); err == nil {
		go func() { _, _ = a.writeExtension() }() // extension deja installee : on la tient a jour
	}

	go a.buddyLoop()
	if os.Getenv("CLIPDL_NOWINDOW") == "" && !startupLaunch && !protoLaunch {
		go func() {
			wait := 150 * time.Millisecond
			if restartLaunch {
				wait = 4 * time.Second // la fenetre deja ouverte se reconnecte toute seule
			}
			time.Sleep(wait)
			a.mu.Lock()
			connected := len(a.clients) > 0
			a.mu.Unlock()
			if !connected {
				openAppWindow("http://" + a.host + "/")
			}
		}()
	}
	_ = http.Serve(ln, a.routes())
}

func newApp() *App {
	base, _ := os.UserCacheDir() // %LOCALAPPDATA% sous Windows
	dataDir := filepath.Join(base, "KasumiDL")
	if d := os.Getenv("CLIPDL_DATA"); d != "" {
		dataDir = d
	}
	binDir := filepath.Join(dataDir, "bin")
	_ = os.MkdirAll(binDir, 0o755)
	ytdlp := filepath.Join(binDir, exeName("yt-dlp"))
	if p := os.Getenv("CLIPDL_YTDLP"); p != "" {
		ytdlp = p
	}
	a := &App{
		cfg:      defaultConfig(),
		histSave: make(chan struct{}, 1),
		seen:     map[string]bool{},
		clients:  map[chan []byte]struct{}{},
		buddy:    buddyHub{subs: map[chan []byte]struct{}{}, last: map[string]time.Time{}},
		dataDir:  dataDir,
		binDir:   binDir,
		ytdlp:    ytdlp,
		offline:  os.Getenv("CLIPDL_OFFLINE") != "",
		queue:    make(chan int, 4096),
		ready:    make(chan struct{}),
		denoDone: make(chan struct{}),
		changed:  make(chan struct{}, 1),
		started:  time.Now(),
		startup:  startupEnabled(),
		lastSeen: time.Now(),
		setup:    Setup{Pct: -1, FFmpeg: "missing", Msg: "Démarrage…"},
	}
	a.slot = sync.NewCond(&a.mu)
	a.loadConfig()
	a.loadHistory()
	a.loadQueue()
	setNotifySound(a.cfg.NotifySound)
	return a
}

func exeName(n string) string {
	if runtime.GOOS == "windows" {
		return n + ".exe"
	}
	return n
}

func pingExisting(port int) bool {
	c := http.Client{Timeout: 1500 * time.Millisecond}
	r, err := c.Get(fmt.Sprintf("http://127.0.0.1:%d/api/ping", port))
	if err != nil {
		return false
	}
	defer r.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(r.Body, 64))
	return strings.TrimSpace(string(b)) == "clipdl"
}

// ------------------------------------------------------------------ config

func (a *App) cfgPath() string { return filepath.Join(a.dataDir, "config.json") }

func (a *App) loadConfig() {
	b, err := os.ReadFile(a.cfgPath())
	if err == nil {
		_ = json.Unmarshal(b, &a.cfg)
	}
	if err == nil && !strings.Contains(string(b), `"watchSites"`) {
		a.cfg.WatchSites = defaultWatchSites() // config d'avant la v3.8
	}
	sanitizeConfig(&a.cfg)
	if a.cfg.ThemeV < 2 { // une seule fois : le nouveau fond remplace l'ancien thème par défaut
		if a.cfg.Theme == "plage" {
			a.cfg.Theme = "bureau"
		}
		a.cfg.ThemeV = 2
		if err == nil {
			a.saveConfigLocked()
		}
	}
	if !a.themeOK(a.cfg.Theme) {
		a.cfg.Theme = themeIDs[0]
	}
}

// a appeler avec a.mu verrouille
func (a *App) saveConfigLocked() {
	b, _ := json.MarshalIndent(a.cfg, "", "  ")
	_ = os.WriteFile(a.cfgPath(), b, 0o644)
}

// a appeler avec a.mu verrouille (ou avant le demarrage)
func (a *App) themeOK(t string) bool {
	for _, x := range themeIDs {
		if x == t {
			return true
		}
	}
	return a.customTheme(t) != nil
}

var browsers = []string{"firefox", "chrome", "edge", "brave", "opera", "vivaldi"}

func validBrowser(b string) bool {
	if b == "" {
		return true
	}
	for _, x := range browsers {
		if x == b {
			return true
		}
	}
	return false
}

// ------------------------------------------------------------------ etat / diffusion

func (a *App) notify() {
	select {
	case a.changed <- struct{}{}:
	default:
	}
}

func (a *App) stateJSON() []byte {
	a.mu.Lock()
	defer a.mu.Unlock()
	jobs := a.jobs
	if jobs == nil {
		jobs = []*Job{}
	}
	cmd := ""
	if time.Since(a.uiCmdAt) < 6*time.Second {
		cmd = a.uiCmd
	}
	left := 0
	if a.powerWhat != "" {
		left = max(0, int(time.Until(a.powerAt).Seconds()))
	}
	total := 0.0
	for _, j := range jobs {
		if j.Status == "running" {
			total += j.Speed
		}
	}
	b, _ := json.Marshal(State{AfterDone: a.afterDone, Power: a.powerWhat, PowerLeft: left, Night: a.inNightLocked(time.Now()),
		ModelDirs: a.modelDirsLocked(), Speed: total, Jobs: jobs, Cfg: a.cfg, Setup: a.setup, ClipHint: a.clipHint, Platform: runtime.GOOS,
		Startup: a.startup, CanStartup: startupSupported(), Pixiv: a.pixiv, Version: appVersion, Roots: a.rootsLocked(), Update: a.upd,
		WatchGroups: watchGroups, HotkeyErr: a.hotkeyErr, UICmd: cmd, UICmdSeq: a.uiCmdSeq, DataDir: a.dataDir, MaxWorkers: maxWorkers, DiskFree: cachedDiskFree(a.cfg.OutDir)})
	return b
}

func (a *App) broadcaster() {
	for range a.changed {
		time.Sleep(120 * time.Millisecond) // regroupe les mises a jour rapprochees
		msg := a.stateJSON()
		a.mu.Lock()
		for ch := range a.clients {
			select {
			case ch <- msg:
			default:
			}
		}
		a.mu.Unlock()
	}
}

func (a *App) setSetup(f func(s *Setup)) {
	a.mu.Lock()
	f(&a.setup)
	a.mu.Unlock()
	a.notify()
}

// Ferme l'appli quand la fenetre est fermee et qu'il n'y a plus rien en cours.
func (a *App) idleExit() {
	for range time.Tick(5 * time.Second) {
		a.mu.Lock()
		busy := a.setupBusy || a.startup || a.keepAlive || a.cfg.Background // on reste dans la zone de notification
		for _, j := range a.jobs {
			if j.Status == "pending" || j.Status == "running" {
				busy = true
			}
		}
		idle := len(a.clients) == 0 && time.Since(a.lastSeen) > 20*time.Second &&
			time.Since(a.started) > 45*time.Second && !busy
		a.mu.Unlock()
		if idle {
			os.Exit(0)
		}
	}
}

// ------------------------------------------------------------------ liens

var urlRe = regexp.MustCompile("https?://[^\\s<>\"'\\[\\]{}|\\\\^`]+")

func extractURLs(s string) []string {
	var out []string
	seen := map[string]bool{}
	for _, u := range urlRe.FindAllString(s, -1) {
		u = strings.TrimRight(u, ".,;:!?)")
		if len(u) > 2048 || seen[u] {
			continue
		}
		seen[u] = true
		out = append(out, u)
	}
	return out
}

func hostOf(u string) string {
	p, err := url.Parse(u)
	if err != nil {
		return ""
	}
	return strings.ToLower(p.Hostname())
}

func hostMatch(h, d string) bool { return h == d || strings.HasSuffix(h, "."+d) }

var watchedHosts = []string{"x.com", "twitter.com", "fxtwitter.com", "vxtwitter.com", "fixupx.com",
	"instagram.com", "tiktok.com", "pixiv.net", "giphy.com", "tenor.com", "imgur.com", "bsky.app"}

// Liens surveilles dans le presse-papiers : sites connus + tout lien direct vers un GIF/une video.
func isWatched(u string) bool {
	h := hostOf(u)
	for _, d := range watchedHosts {
		if hostMatch(h, d) {
			return true
		}
	}
	return mediaExt(u) != ""
}

var siteNames = [][2]string{
	{"x.com", "X"}, {"twitter.com", "X"}, {"instagram.com", "Instagram"}, {"tiktok.com", "TikTok"},
	{"youtube.com", "YouTube"}, {"youtu.be", "YouTube"}, {"reddit.com", "Reddit"},
	{"twitch.tv", "Twitch"}, {"facebook.com", "Facebook"}, {"vimeo.com", "Vimeo"},
	{"pixiv.net", "Pixiv"}, {"pximg.net", "Pixiv"}, {"giphy.com", "Giphy"}, {"tenor.com", "Tenor"},
	{"imgur.com", "Imgur"}, {"tumblr.com", "Tumblr"}, {"bsky.app", "Bluesky"},
	{"discordapp.com", "Discord"}, {"discordapp.net", "Discord"}, {"discord.com", "Discord"},
	{"fxtwitter.com", "X"}, {"vxtwitter.com", "X"}, {"fixupx.com", "X"},
}

func siteLabel(u string) string {
	h := hostOf(u)
	for _, s := range siteNames {
		if hostMatch(h, s[0]) {
			return s[1]
		}
	}
	return strings.TrimPrefix(h, "www.")
}

// ------------------------------------------------------------------ file d'attente

func (a *App) addURLs(urls []string) int { return a.addURLsWith(urls, "auto", nil) }

// a appeler avec a.mu verrouille
func (a *App) snapshotOpts(format string, jar []extCookie) jobOpts {
	sess := a.cfg.PixivSession
	for _, c := range jar {
		if c.Name == "PHPSESSID" && hostMatch(strings.TrimPrefix(c.Domain, "."), "pixiv.net") && c.Value != "" {
			sess = c.Value
		}
	}
	c := a.cfg
	return jobOpts{OutDir: c.OutDir, Cookies: c.Cookies, Gif: c.Gif, Format: format, Jar: jar, PixivSess: sess,
		MaxHeight: c.MaxHeight, Mp3Quality: c.Mp3Quality, Subs: c.EmbedSubs, Meta: c.EmbedMeta, Cover: c.Mp3Cover,
		GifMaxSec: c.GifMaxSec, GifWidth: c.GifWidth, GifFps: c.GifFps, RateLimit: c.RateLimit,
		PlaylistMax: c.PlaylistMax, NameTmpl: c.NameTmpl, Proxy: c.Proxy, Extra: splitArgs(c.ExtraArgs)}
}

// Liens copies / extension : "auto" suit le format par defaut choisi dans les parametres.
func (a *App) addURLsWith(urls []string, format string, jar []extCookie) int {
	return a.addJobs(urls, format, jar, false)
}

// explicit = format choisi a la main dans la fenetre (on le respecte tel quel).
func (a *App) addJobs(urls []string, format string, jar []extCookie, explicit bool) int {
	return a.addJobsOpt(urls, addOpts{Format: format, Jar: jar, Explicit: explicit})
}

type addOpts struct {
	Format   string
	Jar      []extCookie
	Explicit bool
	Queue    string // "" | night
	Name     string // fichier capture : nom propose par le navigateur
	Referrer string
	Size     int64
}

func (a *App) addJobsOpt(urls []string, ao addOpts) int {
	format, jar, explicit := ao.Format, ao.Jar, ao.Explicit
	if !validFormats[format] {
		format = "auto"
	}
	if ao.Queue != "night" {
		ao.Queue = ""
	}
	a.mu.Lock()
	if format == "auto" && !explicit {
		format = a.cfg.DefaultFormat
	}
	added := 0
	for _, u := range urls {
		a.seen[u] = true
		if a.clipHint == u {
			a.clipHint = ""
		}
		dup := false
		for _, j := range a.jobs {
			active := j.Status == "pending" || j.Status == "running"
			if j.URL == u && (active || (a.cfg.SkipDupes && j.Status == "done" && j.Format == format && format != "file")) {
				dup = true
				break
			}
		}
		if dup {
			continue
		}
		a.nextID++
		j := &Job{ID: a.nextID, URL: u, Site: siteLabel(u), Status: "pending", Pct: -1, Format: format, ETA: -1,
			Queue: ao.Queue, opts: a.snapshotOpts(format, jar)}
		if format == "file" { // envoye par l'extension (telechargement du navigateur)
			hdr := map[string]string{}
			if ao.Referrer != "" {
				hdr["Referer"] = ao.Referrer
			}
			j.Kind, j.req = "file", &FileReq{URL: u, Name: ao.Name, Headers: hdr, Size: ao.Size}
			if ao.Name != "" {
				j.Title = ao.Name
			}
		}
		if isModelURL(u) {
			j.Kind = "model"
		}
		if j.Queue == "night" && !a.inNightLocked(time.Now()) {
			j.Status = "scheduled"
		} else {
			a.queue <- j.ID
		}
		a.jobs = append(a.jobs, j)
		added++
	}
	a.mu.Unlock()
	a.notify()
	if added > 0 {
		a.saveQueue()
		if ao.Queue == "night" {
			name := ao.Name
			if name == "" && len(urls) > 0 {
				name = siteLabel(urls[0])
			}
			go a.buddyEmit("dl.night", map[string]any{"name": name}, 5*time.Second)
		}
	}
	return added
}

func (a *App) find(id int) *Job {
	for _, j := range a.jobs {
		if j.ID == id {
			return j
		}
	}
	return nil
}

func (a *App) worker() {
	<-a.ready
	for id := range a.queue {
		a.mu.Lock()
		j := a.find(id)
		if j == nil || j.Status != "pending" {
			a.mu.Unlock()
			continue
		}
		a.acquireSlotLocked()      // respecte le nombre de telechargements simultanes
		if j.Status != "pending" { // annule pendant l'attente
			a.mu.Unlock()
			a.releaseSlot()
			continue
		}
		j.Status, j.Pct, j.Part, j.Count, j.Err, j.Files, j.Phase = "running", -1, 0, 0, "", nil, ""
		j.pausing, j.Speed, j.ETA, j.Hist, j.Sha, j.ShaVal = false, 0, -1, nil, "", ""
		ctx, stop := context.WithCancel(context.Background())
		j.stop = stop
		opts, ffDir, hasFF := j.opts, a.ffmpegDir, a.hasFFmpeg
		a.mu.Unlock()
		a.notify()
		a.saveQueue()
		files, msg := a.process(ctx, j, opts, ffDir, hasFF)
		if len(files) > 0 && !a.isCanceled(j) && msg == "" && (j.req == nil || !j.req.NoSort) {
			files = a.sortFiles(j, opts, files)
		}
		stop()
		a.finish(j, files, msg)
		a.releaseSlot()
	}
}

func buildArgs(u string, o jobOpts, ffDir string, hasFF bool, cookieFile string) []string {
	tmpl := nameTemplates[o.NameTmpl]
	if tmpl == "" {
		tmpl = outTmpl
	}
	args := []string{
		"--ignore-config", "--newline", "--progress", "--no-simulate",
		"--progress-template", "download:CLIPDL_PROG %(progress.downloaded_bytes)s %(progress.total_bytes)s %(progress.total_bytes_estimate)s %(progress.fragment_index)s %(progress.fragment_count)s %(progress.speed)s %(progress.eta)s",
		"--print", "video:CLIPDL_INFO %(id)j %(title)j %(uploader,uploader_id,channel)j %(thumbnail)j",
		"--print", "after_move:CLIPDL_DONE %(filepath)j",
		"--paths", "home:" + o.OutDir,
		"-o", tmpl,
		"--windows-filenames", "--trim-filenames", "150", "--no-mtime",
		"--retries", "5", "--fragment-retries", "5", "-N", "4",
	}
	if o.PlaylistMax > 0 {
		args = append(args, "--playlist-end", strconv.Itoa(o.PlaylistMax))
	}
	sortKey := "res,fps,vcodec:h264,acodec:aac"
	if o.MaxHeight > 0 {
		sortKey = fmt.Sprintf("res:%d,fps,vcodec:h264,acodec:aac", o.MaxHeight)
	}
	args = append(args, "-S", sortKey)
	if ffDir != "" {
		args = append(args, "--ffmpeg-location", ffDir)
	}
	if o.RateLimit > 0 {
		args = append(args, "-r", fmt.Sprintf("%dM", o.RateLimit))
	}
	if o.Proxy != "" {
		args = append(args, "--proxy", o.Proxy)
	}
	if o.Meta && hasFF {
		args = append(args, "--embed-metadata")
	}
	audio := o.Format == "mp3" || ((o.Format == "auto" || o.Format == "") && o.Audio)
	video := !audio && o.Format != "gif"
	if o.Subs && hasFF && video {
		args = append(args, "--write-subs", "--sub-langs", "fr.*,en.*,-live_chat", "--embed-subs")
	}
	switch {
	case audio && hasFF:
		q := "0"
		if o.Mp3Quality != "" && o.Mp3Quality != "best" {
			q = o.Mp3Quality + "K"
		}
		args = append(args, "-f", "ba/b", "-x", "--audio-format", "mp3", "--audio-quality", q)
		if o.Cover {
			args = append(args, "--embed-thumbnail", "--convert-thumbnails", "jpg")
		}
	case o.Format == "mkv" && hasFF:
		args = append(args, "-f", "bv*+ba/b", "--merge-output-format", "mkv", "--remux-video", "mkv")
	case (o.Format == "mp4" || o.Format == "gif") && hasFF:
		args = append(args, "-f", "bv*+ba/b", "--merge-output-format", "mp4", "--remux-video", "mp4")
	case hasFF:
		args = append(args, "-f", "bv*+ba/b", "--merge-output-format", "mp4")
	default:
		args = append(args, "-f", "b[ext=mp4]/b")
	}
	if cookieFile != "" {
		args = append(args, "--cookies", cookieFile)
	} else if o.Cookies != "" {
		args = append(args, "--cookies-from-browser", o.Cookies)
	}
	args = append(args, o.Extra...) // arguments avances ajoutes a la main
	return append(args, "--", u)
}

func (a *App) runYtdlp(j *Job, o jobOpts, ffDir string, hasFF bool) ([]string, string) {
	_ = os.MkdirAll(o.OutDir, 0o755)
	cookieFile := ""
	if len(o.Jar) > 0 {
		cookieFile = filepath.Join(a.dataDir, fmt.Sprintf("cookies-%d.txt", j.ID))
		if writeCookieFile(cookieFile, o.Jar) == nil {
			defer os.Remove(cookieFile)
		} else {
			cookieFile = ""
		}
	}
	args := buildArgs(j.URL, o, ffDir, hasFF, cookieFile)
	a.mu.Lock()
	if a.denoPath != "" { // YouTube : yt-dlp a besoin d'un moteur JavaScript
		args = append([]string{"--js-runtimes", "deno:" + a.denoPath}, args...)
	}
	a.mu.Unlock()
	cmd := exec.Command(a.ytdlp, args...)
	hideWindow(cmd)
	cmd.Env = append(os.Environ(), "PYTHONIOENCODING=utf-8", "PYTHONUTF8=1")
	stdout, _ := cmd.StdoutPipe()
	stderr, _ := cmd.StderrPipe()
	if err := cmd.Start(); err != nil {
		return nil, "Impossible de lancer yt-dlp : " + err.Error()
	}
	a.mu.Lock()
	j.cmd = cmd
	a.mu.Unlock()

	var errLines, tail []string
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		sc := bufio.NewScanner(stderr)
		sc.Buffer(make([]byte, 64*1024), 1024*1024)
		for sc.Scan() {
			l := strings.TrimSpace(sc.Text())
			if l == "" {
				continue
			}
			if strings.HasPrefix(l, "ERROR:") {
				errLines = append(errLines, l)
			}
			tail = append(tail, l)
			if len(tail) > 15 {
				tail = tail[1:]
			}
		}
	}()

	var files []string
	var lastD float64 = -1
	lastHist := time.Time{}
	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for sc.Scan() {
		line := sc.Text()
		switch {
		case strings.HasPrefix(line, "CLIPDL_PROG "):
			f := strings.Fields(line[len("CLIPDL_PROG "):])
			for len(f) < 7 {
				f = append(f, "NA")
			}
			spd, eta := num(f[5]), num(f[6])
			d, t, te, fi, fc := num(f[0]), num(f[1]), num(f[2]), num(f[3]), num(f[4])
			if t <= 0 {
				t = te
			}
			pct := -1.0
			if t > 0 && d >= 0 {
				pct = d * 100 / t
			} else if fc > 0 && fi >= 0 {
				pct = fi * 100 / fc
			}
			if pct > 100 {
				pct = 100
			}
			a.mu.Lock()
			if lastD > 0 && d >= 0 && d < lastD*0.5 { // nouveau fichier (piste audio, video suivante…)
				j.Part++
			}
			lastD = d
			j.Pct = pct
			if spd >= 0 {
				j.Speed = spd
				if time.Since(lastHist) >= time.Second {
					lastHist = time.Now()
					j.Hist = append(j.Hist, spd)
					if len(j.Hist) > 120 {
						j.Hist = j.Hist[len(j.Hist)-120:]
					}
				}
			}
			if eta >= 0 {
				j.ETA = int(eta)
			}
			if t > 0 {
				j.Size, j.Done = int64(t), int64(d)
			}
			a.mu.Unlock()
			a.notify()
		case strings.HasPrefix(line, "CLIPDL_INFO "):
			t := parseTokens(line[len("CLIPDL_INFO "):])
			for len(t) < 4 {
				t = append(t, "")
			}
			a.mu.Lock()
			j.Count++
			if j.Count == 1 {
				j.Title = cleanTitle(t[1], t[0])
				j.Uploader = t[2]
				if strings.HasPrefix(t[3], "http") {
					j.Thumb = t[3]
				}
			}
			a.mu.Unlock()
			a.notify()
		case strings.HasPrefix(line, "CLIPDL_DONE "):
			t := parseTokens(line[len("CLIPDL_DONE "):])
			if len(t) > 0 && t[0] != "" {
				files = append(files, t[0])
			}
		}
	}
	err := cmd.Wait()
	wg.Wait()

	msg := ""
	if err != nil {
		switch {
		case len(errLines) > 0:
			msg = errLines[len(errLines)-1]
		case len(tail) > 0:
			msg = tail[len(tail)-1]
		default:
			msg = err.Error()
		}
	}
	if err != nil && len(files) > 0 { // playlist partiellement reussie
		msg = ""
	}
	return files, msg
}

func (a *App) finish(j *Job, files []string, errMsg string) {
	a.mu.Lock()
	j.cmd, j.stop, j.Phase = nil, nil, ""
	j.Files = files
	j.Speed, j.Conns, j.ETA = 0, 0, -1
	switch {
	case j.canceled:
		j.Status, j.Err = "canceled", ""
		dropPartial(j)
	case j.choosing: // modele : choix des fichiers (ou deja remplace par les fichiers)
		j.choosing = false
		if j.Status != "removed" {
			j.Status, j.Err = "choose", ""
		}
	case j.pausing:
		j.Status, j.Err = "paused", ""
		if j.Queue == "night" && !a.inNightLocked(time.Now()) {
			j.Status = "scheduled" // fin de la plage de nuit : reprise la nuit prochaine
		}
	case errMsg != "":
		j.Status, j.Err = "error", errMsg
	default:
		j.Status, j.Pct = "done", 100
		j.Time, j.Old = time.Now().Unix(), false
	}
	status, title, nFiles, quiet := j.Status, j.Title, len(files), a.uiFocused
	if (status == "done" && !a.cfg.NotifyDone) || (status == "error" && !a.cfg.NotifyError) {
		quiet = true
	}
	if status == "done" && len(files) > 0 {
		j.Target = files[len(files)-1]
		if j.Size <= 0 { // videos : taille des fichiers pour les statistiques
			var tot int64
			for _, f := range files {
				if fi, err := os.Stat(f); err == nil {
					tot += fi.Size()
				}
			}
			j.Size = tot
		}
	}
	if status != "done" && status != "error" {
		quiet = true
	}
	kind := j.Kind
	showDone := status == "done" && kind != "" && a.cfg.DoneWindow && !a.buddyActiveLocked()
	a.mu.Unlock()
	a.notify()
	a.saveHistory() // historique + file d'attente
	if status == "done" || status == "error" {
		go a.buddyFinished(j, status)
	}
	if showDone {
		openDoneWindow(a.host, j.ID)
	}
	if quiet { // fenetre ouverte (ou notification desactivee)
		return
	}
	if title == "" {
		title = j.URL
	}
	switch status {
	case "done":
		head := "Vidéo téléchargée ✓"
		if nFiles > 1 {
			head = fmt.Sprintf("%d vidéos téléchargées ✓", nFiles)
		}
		trayNotify(head, title)
	case "error":
		trayNotify("Échec du téléchargement", title+"\nOuvre KasumiDL pour voir le détail.")
	}
}

// Ouvre la fenetre directement sur les parametres (menu de l'icone).
func (a *App) openSettings() {
	a.mu.Lock()
	a.uiCmd, a.uiCmdAt = "settings", time.Now()
	a.uiCmdSeq++
	a.mu.Unlock()
	a.notify()
	a.openWindow()
}

// Ramene la fenetre existante au premier plan, ou en ouvre une s'il n'y en a pas.
func (a *App) openWindow() {
	if !focusAppWindow() {
		openAppWindow("http://" + a.host + "/")
	}
}

func (a *App) setWatch(on bool) {
	a.mu.Lock()
	a.cfg.Watch = on
	if on {
		a.clipHint = ""
	}
	a.saveConfigLocked()
	a.mu.Unlock()
	a.notify()
}

func (a *App) setStartupMode(on bool) error {
	if err := setStartup(on); err != nil {
		return errors.New("impossible de modifier le démarrage automatique")
	}
	a.mu.Lock()
	a.startup = startupEnabled()
	a.mu.Unlock()
	a.notify()
	return nil
}

func (a *App) quit() {
	a.mu.Lock()
	for _, j := range a.jobs {
		if j.cmd != nil && j.cmd.Process != nil {
			killTree(j.cmd.Process.Pid)
		}
	}
	a.mu.Unlock()
	trayRemove()
	hostQuit() // ferme aussi les fenetres Tauri
	os.Exit(0)
}

func num(s string) float64 {
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return -1
	}
	return v
}

// Decoupe "\"a b\" NA \"c\"" en ["a b", "", "c"] (chaines JSON ou mots nus).
func parseTokens(s string) []string {
	var out []string
	for {
		s = strings.TrimLeft(s, " \t")
		if s == "" {
			return out
		}
		if s[0] == '"' {
			dec := json.NewDecoder(strings.NewReader(s))
			var v string
			if err := dec.Decode(&v); err == nil {
				out = append(out, v)
				s = s[dec.InputOffset():]
				continue
			}
		}
		i := strings.IndexAny(s, " \t")
		if i < 0 {
			i = len(s)
		}
		w := s[:i]
		if w == "NA" || w == "null" || w == "None" {
			w = ""
		}
		out = append(out, w)
		s = s[i:]
	}
}

func cleanTitle(t, id string) string {
	t = strings.Join(strings.Fields(t), " ")
	if t == "" {
		t = id
	}
	if r := []rune(t); len(r) > 140 {
		t = string(r[:139]) + "…"
	}
	return t
}

var ansiRe = regexp.MustCompile(`\x1b\[[0-9;]*m`)
var prefixRe = regexp.MustCompile(`^\[[^\]]+\]\s*[^:\s]*:\s*`)

func humanizeError(m string) string {
	m = ansiRe.ReplaceAllString(m, "")
	m = strings.TrimSpace(strings.TrimPrefix(m, "ERROR:"))
	if s := prefixRe.ReplaceAllString(m, ""); s != "" {
		m = s
	}
	if i := strings.Index(m, " Use --"); i > 0 { // conseils en ligne de commande : inutiles ici
		m = strings.TrimSpace(m[:i])
	}
	if i := strings.Index(m, ". See  https://"); i > 0 {
		m = m[:i+1]
	}
	low := strings.ToLower(m)
	has := func(ks ...string) bool {
		for _, k := range ks {
			if strings.Contains(low, k) {
				return true
			}
		}
		return false
	}
	switch {
	case has("requested format is not available", "no supported javascript runtime", "challenge"):
		return "YouTube n'a donné aucun format téléchargeable.\n" +
			"Si l'installation du « module YouTube » est en cours (en haut à droite), attends qu'elle finisse puis Réessayer. " +
			"Sinon relance KasumiDL : yt-dlp se mettra à jour."
	case has("confirm you") && has("bot"):
		return "YouTube demande de prouver que tu n'es pas un robot.\n" +
			"Astuce : télécharge la vidéo avec l'extension KasumiDL (elle transmet ta connexion YouTube), puis Réessayer."
	case has("unsupported url"):
		return "Aucune vidéo ni GIF trouvé sur cette page."
	case has("no video"):
		return "Ce post ne contient pas de vidéo."
	case has("could not copy") && has("cookie"):
		return m + "\n\nAstuce : ferme complètement le navigateur choisi dans « Cookies », puis Réessayer."
	case has("cookie") && has("decrypt", "dpapi", "app-bound"):
		return m + "\n\nAstuce : Chrome/Edge chiffrent leurs cookies. Utilise Firefox dans « Cookies »."
	case has("login", "log in", "sign in", "cookies", "private", "rate-limit", "rate limit", "authentication", "not available"):
		return "Le site demande d'être connecté (ou limite les téléchargements).\n" +
			"Astuce : dans « Cookies » en bas, choisis le navigateur où tu es connecté à ce site (Firefox marche le mieux), puis Réessayer."
	case has("ffmpeg"):
		return m + "\n\nffmpeg semble manquer : attends la fin de son installation puis Réessayer."
	}
	return m
}

// ------------------------------------------------------------------ installation yt-dlp / ffmpeg

func (a *App) setupRoutine() {
	a.mu.Lock()
	a.setupBusy = true
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		a.setupBusy = false
		a.mu.Unlock()
		a.notify()
	}()

	if _, err := os.Stat(a.ytdlp); err != nil {
		if a.offline || runtime.GOOS != "windows" {
			a.setSetup(func(s *Setup) { s.Fatal = "yt-dlp introuvable (" + a.ytdlp + ")" })
			return
		}
		a.setSetup(func(s *Setup) { s.Msg, s.Pct = "Installation de yt-dlp…", 0 })
		err := download(context.Background(), ytdlpURL, a.ytdlp, nil, func(p float64) { a.setSetup(func(s *Setup) { s.Pct = p }) })
		if err != nil {
			a.setSetup(func(s *Setup) {
				s.Fatal = "Impossible de télécharger yt-dlp (" + err.Error() + "). Vérifie ta connexion puis relance KasumiDL."
			})
			return
		}
		a.mu.Lock()
		a.cfg.LastUpdate = time.Now().Unix()
		a.saveConfigLocked()
		a.mu.Unlock()
	} else if !a.offline && time.Since(time.Unix(a.cfg.LastUpdate, 0)) > updateEach {
		a.setSetup(func(s *Setup) { s.Msg, s.Pct = "Mise à jour de yt-dlp…", -1 })
		_, _ = runQuiet(90*time.Second, a.ytdlp, "-U")
		a.mu.Lock()
		a.cfg.LastUpdate = time.Now().Unix()
		a.saveConfigLocked()
		a.mu.Unlock()
	}
	ver, _ := runQuiet(30*time.Second, a.ytdlp, "--version")

	// ffmpeg : systeme > deja installe > a installer
	ffDir, ffState := "", "missing"
	if _, err := exec.LookPath(exeName("ffmpeg")); err == nil {
		ffState = "ok"
	} else if _, err := os.Stat(filepath.Join(a.binDir, exeName("ffmpeg"))); err == nil {
		ffDir, ffState = a.binDir, "ok"
	}
	a.mu.Lock()
	a.ffmpegDir, a.hasFFmpeg = ffDir, ffState == "ok"
	a.setup.Ready, a.setup.Msg, a.setup.Pct = true, "", -1
	a.setup.Version = strings.TrimSpace(ver)
	a.setup.FFmpeg = ffState
	a.mu.Unlock()
	close(a.ready)
	a.notify()

	a.setupDeno()
	if ffState == "ok" || a.offline || runtime.GOOS != "windows" {
		return
	}
	a.setSetup(func(s *Setup) {
		s.FFmpeg, s.Msg, s.Pct = "installing", "Installation de ffmpeg (meilleure qualité)…", 0
	})
	zipPath := filepath.Join(a.binDir, "ffmpeg.zip")
	err := download(context.Background(), ffmpegURL, zipPath, nil, func(p float64) { a.setSetup(func(s *Setup) { s.Pct = p }) })
	if err == nil {
		err = extractFiles(zipPath, a.binDir, "ffmpeg.exe", "ffprobe.exe")
	}
	_ = os.Remove(zipPath)
	a.mu.Lock()
	if err == nil {
		a.ffmpegDir, a.hasFFmpeg = a.binDir, true
		a.setup.FFmpeg = "ok"
	} else {
		a.setup.FFmpeg = "missing"
	}
	a.setup.Msg, a.setup.Pct = "", -1
	a.mu.Unlock()
	a.notify()
}

func runQuiet(timeout time.Duration, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	hideWindow(cmd)
	out, err := cmd.Output()
	return string(out), err
}

func download(ctx context.Context, src, dst string, hdr map[string]string, progress func(float64)) error {
	resp, err := httpGet(ctx, src, hdr)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("HTTP %d sur %s", resp.StatusCode, shortURL(src))
	}
	tmp := dst + ".part"
	f, err := os.Create(tmp)
	if err != nil {
		return err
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
				return werr
			}
			done += float64(n)
			if progress != nil && total > 0 && time.Since(last) > 250*time.Millisecond {
				progress(done * 100 / total)
				last = time.Now()
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			f.Close()
			return rerr
		}
	}
	if err := f.Close(); err != nil {
		return err
	}
	if total > 0 && done < total {
		return errors.New("téléchargement incomplet")
	}
	_ = os.Remove(dst)
	return os.Rename(tmp, dst)
}

func extractFiles(zipPath, dir string, names ...string) error {
	r, err := zip.OpenReader(zipPath)
	if err != nil {
		return err
	}
	defer r.Close()
	found := 0
	for _, f := range r.File {
		base := path.Base(f.Name)
		wanted := false
		for _, n := range names {
			wanted = wanted || base == n
		}
		if !wanted {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		tmp := filepath.Join(dir, base+".part")
		out, err := os.Create(tmp)
		if err != nil {
			rc.Close()
			return err
		}
		_, err = io.Copy(out, rc)
		rc.Close()
		out.Close()
		if err != nil {
			return err
		}
		_ = os.Remove(filepath.Join(dir, base))
		if err := os.Rename(tmp, filepath.Join(dir, base)); err != nil {
			return err
		}
		found++
	}
	if found == 0 {
		return errors.New(names[0] + " absent de l'archive")
	}
	return nil
}

// ------------------------------------------------------------------ presse-papiers

func (a *App) watchClipboard() {
	last := clipboardSeq()
	if t, ok := clipboardText(); ok {
		a.mu.Lock()
		for _, u := range extractURLs(t) {
			if a.watchedLocked(u) {
				a.seen[u] = true
				if a.clipHint == "" {
					a.clipHint = u // propose le lien deja copie au lancement
				}
			}
		}
		a.mu.Unlock()
	}
	for range time.Tick(450 * time.Millisecond) {
		s := clipboardSeq()
		if s == last {
			continue
		}
		last = s
		t, ok := clipboardText()
		if !ok {
			continue
		}
		var urls []string
		a.mu.Lock()
		watch := a.cfg.Watch
		for _, u := range extractURLs(t) {
			if a.watchedLocked(u) && !a.seen[u] {
				urls = append(urls, u)
			}
		}
		if len(urls) > 0 && !watch {
			a.clipHint = urls[0]
			go a.buddyEmit("dl.link", map[string]any{"site": siteLabel(urls[0])}, 8*time.Second)
		}
		a.mu.Unlock()
		if len(urls) == 0 {
			continue
		}
		a.mu.Lock()
		show := a.cfg.NotifyDetect && !a.uiFocused
		a.mu.Unlock()
		what := siteLabel(urls[0])
		if len(urls) > 1 {
			what = fmt.Sprintf("%d liens", len(urls))
		}
		if watch {
			if n := a.addURLs(urls); n > 0 && show {
				trayNotify("Lien détecté ↓", what+" · téléchargement lancé")
			}
		} else {
			a.notify()
			if show {
				trayNotify("Lien copié", what+" · clique ici pour le télécharger")
			}
		}
	}
}

// ------------------------------------------------------------------ HTTP

func (a *App) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		b, _ := assets.ReadFile("ui.html")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(b)
	})
	page := func(name string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			b, _ := assets.ReadFile(name)
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			_, _ = w.Write(b)
		}
	}
	mux.HandleFunc("/mini", page("mini.html"))
	mux.HandleFunc("/done", page("done.html"))
	// icone de la fenetre / barre des taches : nouvelle adresse pour que le navigateur oublie l'ancien logo
	for route, file := range map[string]string{"/kasumi-icon-256.png": "icon256.png", "/kasumi-icon.png": "icon.png"} {
		file := file
		mux.HandleFunc(route, func(w http.ResponseWriter, r *http.Request) {
			b, _ := assets.ReadFile(file)
			w.Header().Set("Content-Type", "image/png")
			w.Header().Set("Cache-Control", "no-cache")
			_, _ = w.Write(b)
		})
	}
	mux.HandleFunc("/icon.png", func(w http.ResponseWriter, r *http.Request) {
		b, _ := assets.ReadFile("icon.png")
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(b)
	})
	mux.HandleFunc("/themes/custom/", a.serveCustomTheme)
	mux.HandleFunc("/themes/", func(w http.ResponseWriter, r *http.Request) {
		b, err := assets.ReadFile("themes/" + path.Base(r.URL.Path))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "image/jpeg")
		w.Header().Set("Cache-Control", "max-age=86400")
		_, _ = w.Write(b)
	})
	mux.HandleFunc("/api/ping", func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "clipdl") })
	mux.HandleFunc("/api/events", a.handleEvents)
	a.buddyRoutes(mux)
	mux.HandleFunc("/api/thumb", handleThumb)

	post := func(p string, h func(body map[string]any) (any, error)) {
		mux.HandleFunc(p, func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost || r.Header.Get("X-ClipDL") != "1" {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
			body := map[string]any{}
			_ = json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body)
			res, err := h(body)
			w.Header().Set("Content-Type", "application/json")
			if err != nil {
				w.WriteHeader(http.StatusBadRequest)
				_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
				return
			}
			_ = json.NewEncoder(w).Encode(res)
		})
	}

	post("/api/add", func(b map[string]any) (any, error) {
		s, _ := b["text"].(string)
		format, _ := b["format"].(string)
		var jar []extCookie
		if raw, ok := b["cookies"]; ok {
			bs, _ := json.Marshal(raw)
			_ = json.Unmarshal(bs, &jar)
		}
		for _, c := range jar { // l'extension nous donne la session Pixiv au passage
			if c.Name == "PHPSESSID" && hostMatch(strings.TrimPrefix(c.Domain, "."), "pixiv.net") {
				a.maybeSetPixiv(c.Value)
			}
		}
		urls := extractURLs(expandBatch(s))
		ao := addOpts{Format: format, Jar: jar}
		ao.Explicit, _ = b["explicit"].(bool)
		ao.Queue, _ = b["queue"].(string)
		ao.Name, _ = b["name"].(string)
		ao.Referrer, _ = b["referrer"].(string)
		ao.Size = int64(toFloat(b["size"]))
		return map[string]int{"found": len(urls), "added": a.addJobsOpt(urls, ao)}, nil
	})
	// reglages lus par l'extension (capture des telechargements du navigateur)
	post("/api/extcfg", func(map[string]any) (any, error) {
		a.mu.Lock()
		defer a.mu.Unlock()
		return map[string]any{"capture": a.cfg.Capture, "minMB": a.cfg.CaptureMinMB, "skip": a.cfg.CaptureSkip, "version": appVersion}, nil
	})
	post("/api/power", func(b map[string]any) (any, error) {
		if c, _ := b["cancel"].(bool); c {
			a.cancelPower()
			return nil, nil
		}
		v, _ := b["afterDone"].(string)
		if v != "" && v != "sleep" && v != "shutdown" {
			return nil, errors.New("choix inconnu")
		}
		a.mu.Lock()
		a.afterDone = v
		a.mu.Unlock()
		a.notify()
		return nil, nil
	})
	post("/api/model", func(b map[string]any) (any, error) {
		id := int(toFloat(b["id"]))
		var files []string
		if raw, ok := b["files"].([]any); ok {
			for _, x := range raw {
				if s, ok := x.(string); ok {
					files = append(files, s)
				}
			}
		}
		dest, _ := b["dest"].(string)
		return nil, a.chooseModelFiles(id, files, dest)
	})
	post("/api/pixiv", func(b map[string]any) (any, error) {
		switch act, _ := b["action"].(string); act {
		case "set":
			sess, _ := b["session"].(string)
			sess = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(sess), "PHPSESSID="))
			if sess == "" {
				return nil, errors.New("session vide")
			}
			a.setPixivSession(sess)
		case "sync": // envoye par l'extension quand la session change
			sess, _ := b["session"].(string)
			a.maybeSetPixiv(sess)
		case "logout":
			a.mu.Lock()
			a.cfg.PixivSession = ""
			a.pixiv = PixivState{}
			a.saveConfigLocked()
			a.mu.Unlock()
			a.notify()
		case "openlogin":
			return nil, shellOpen("https://accounts.pixiv.net/login")
		}
		return nil, nil
	})
	post("/api/openroot", func(b map[string]any) (any, error) {
		cat, _ := b["cat"].(string)
		a.mu.Lock()
		d, ok := a.rootsLocked()[cat]
		a.mu.Unlock()
		if !ok {
			return nil, errors.New("dossier inconnu")
		}
		_ = os.MkdirAll(d, 0o755)
		return nil, shellOpen(d)
	})
	post("/api/focus", func(b map[string]any) (any, error) {
		f, _ := b["focused"].(bool)
		a.mu.Lock()
		a.uiFocused = f
		a.mu.Unlock()
		return nil, nil
	})
	post("/api/update", func(b map[string]any) (any, error) {
		switch act, _ := b["action"].(string); act {
		case "install":
			go a.installUpdate()
		case "check":
			return nil, a.checkUpdate(true)
		case "page":
			page := "https://github.com/KaisukeSieg/KasumiDL/releases"
			a.mu.Lock()
			if a.upd != nil && a.upd.Page != "" {
				page = a.upd.Page
			}
			a.mu.Unlock()
			return nil, shellOpen(page)
		case "dismiss":
			a.mu.Lock()
			if a.upd != nil && a.upd.State != "downloading" && a.upd.State != "installing" {
				a.upd = nil
			}
			a.mu.Unlock()
			a.notify()
		}
		return nil, nil
	})
	post("/api/theme", func(b map[string]any) (any, error) {
		switch act, _ := b["action"].(string); act {
		case "add":
			id, err := a.addCustomTheme()
			return map[string]string{"id": id}, err
		case "remove":
			id, _ := b["id"].(string)
			a.removeCustomTheme(id)
		}
		return nil, nil
	})
	post("/api/open", func(map[string]any) (any, error) {
		a.openWindow()
		return nil, nil
	})
	post("/api/extension", func(map[string]any) (any, error) {
		go a.installExtension()
		return nil, nil
	})
	post("/api/action", func(b map[string]any) (any, error) {
		id := int(toFloat(b["id"]))
		act, _ := b["action"].(string)
		return nil, a.action(id, act)
	})
	post("/api/clear", func(map[string]any) (any, error) {
		a.mu.Lock()
		keep := a.jobs[:0]
		for _, j := range a.jobs {
			if j.Status != "done" && j.Status != "canceled" {
				keep = append(keep, j)
			}
		}
		a.jobs = keep
		a.mu.Unlock()
		a.notify()
		a.saveHistory()
		return nil, nil
	})
	post("/api/maint", func(b map[string]any) (any, error) {
		act, _ := b["action"].(string)
		return a.maintenance(act)
	})
	post("/api/config", func(b map[string]any) (any, error) {
		err := a.applyConfig(b)
		if _, ok := b["buddy"]; ok {
			go a.buddySync()
		} else if _, ok := b["buddyCorner"]; ok {
			go a.buddySync()
		}
		return nil, err
	})
	post("/api/buddy/test", func(b map[string]any) (any, error) {
		id, _ := b["id"].(string)
		if !strings.HasPrefix(id, "dl.") {
			id = "dl.done"
		}
		a.mu.Lock()
		on, open := a.cfg.Buddy, a.buddy.open || os.Getenv("CLIPDL_BUDDY_TEST") != ""
		delete(a.buddy.last, id)
		a.mu.Unlock()
		if !on {
			return nil, errors.New("active d'abord les compagnons")
		}
		if !open {
			go a.buddySync()
			time.Sleep(1500 * time.Millisecond)
		}
		a.buddyEmit(id, map[string]any{"name": "Kasumi & Béa.mp4", "count": 12, "err": "Ce post ne contient pas de vidéo.", "site": "X",
			"speed": "24,0 Mo/s", "size": "3,20 Go", "free": "4,2 Go", "version": appVersion, "dest": "ComfyUI › loras"}, 0)
		return nil, nil
	})
	post("/api/buddy/folder", func(map[string]any) (any, error) {
		_ = os.MkdirAll(a.chibiDir(), 0o755)
		return nil, shellOpen(a.chibiDir())
	})
	post("/api/hint", func(b map[string]any) (any, error) {
		a.mu.Lock()
		h := a.clipHint
		a.clipHint = ""
		a.mu.Unlock()
		if accept, _ := b["accept"].(bool); accept && h != "" {
			a.addURLs([]string{h})
		}
		a.notify()
		return nil, nil
	})
	post("/api/closewin", func(b map[string]any) (any, error) {
		label, _ := b["label"].(string)
		if strings.HasPrefix(label, "done-") || label == "mini" {
			closeWindow(label)
		}
		return nil, nil
	})
	post("/api/mini", func(map[string]any) (any, error) {
		openMiniWindow(a.host)
		return nil, nil
	})
	post("/api/pickdir", func(b map[string]any) (any, error) {
		target, _ := b["target"].(string)
		a.mu.Lock()
		cur := a.cfg.OutDir
		switch target {
		case "comfyDir":
			cur = a.modelDirsLocked().Comfy
		case "lmstudioDir":
			cur = a.modelDirsLocked().LMStudio
		}
		a.mu.Unlock()
		d, err := pickFolder(cur)
		if err != nil || d == "" {
			return map[string]bool{"changed": false}, err
		}
		if target == "comfyDir" || target == "lmstudioDir" {
			return map[string]bool{"changed": true}, a.applyConfig(map[string]any{target: d})
		}
		a.mu.Lock()
		a.cfg.OutDir = d
		a.saveConfigLocked()
		a.mu.Unlock()
		a.notify()
		return map[string]bool{"changed": true}, nil
	})
	post("/api/quit", func(map[string]any) (any, error) {
		go func() { time.Sleep(200 * time.Millisecond); a.quit() }()
		return nil, nil
	})
	post("/api/opendir", func(map[string]any) (any, error) {
		a.mu.Lock()
		d := a.cfg.OutDir
		a.mu.Unlock()
		_ = os.MkdirAll(d, 0o755)
		return nil, shellOpen(d)
	})

	// protection : uniquement depuis notre propre origine (anti DNS-rebinding)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := r.Host
		if h != a.host && h != strings.Replace(a.host, "127.0.0.1", "localhost", 1) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func toFloat(v any) float64 {
	f, _ := v.(float64)
	return f
}

func (a *App) action(id int, act string) error {
	a.mu.Lock()
	j := a.find(id)
	if j == nil {
		a.mu.Unlock()
		return errors.New("introuvable")
	}
	var file string
	if len(j.Files) > 0 {
		file = j.Files[len(j.Files)-1]
	}
	switch act {
	case "retry": // aussi « re-telecharger » un fichier deja termine
		if j.Status == "error" || j.Status == "canceled" || j.Status == "done" {
			if j.Status == "done" && j.req != nil {
				j.req.Target = "" // nouveau fichier (l'ancien reste)
			}
			j.Status, j.Err, j.Pct, j.Part, j.canceled, j.Files, j.Old = "pending", "", -1, 0, false, nil, false
			j.opts = a.snapshotOpts(j.Format, j.opts.Jar)
			a.queue <- j.ID
		}
	case "pause":
		a.pauseLocked(j)
	case "resume":
		a.resumeLocked(j)
	case "night": // a faire cette nuit
		if j.Status == "pending" || j.Status == "paused" || j.Status == "error" || j.Status == "scheduled" {
			j.Queue, j.Err = "night", ""
			if a.inNightLocked(time.Now()) {
				if j.Status != "pending" {
					j.Status = "pending"
					a.queue <- j.ID
				}
			} else {
				j.Status = "scheduled"
			}
		}
	case "now": // sortir de la file de nuit
		j.Queue = ""
		if j.Status == "scheduled" || j.Status == "paused" {
			j.Status, j.Err = "pending", ""
			a.queue <- j.ID
		}
	case "verify": // empreinte SHA-256 d'un fichier termine
		if j.Status != "done" || file == "" {
			a.mu.Unlock()
			return errors.New("aucun fichier")
		}
		go func() { _ = a.verifyFile(context.Background(), j, file, "") }()
	case "cancel":
		switch j.Status {
		case "pending", "paused", "scheduled", "choose":
			j.Status = "canceled"
			dropPartial(j)
		case "running":
			j.canceled = true
			if j.stop != nil {
				j.stop()
			}
			if j.cmd != nil && j.cmd.Process != nil {
				killTree(j.cmd.Process.Pid)
			}
		}
	case "remove":
		if j.Status == "running" {
			a.mu.Unlock()
			return errors.New("en cours")
		}
		dropPartial(j)
		j.Status = "removed"
		for i, x := range a.jobs {
			if x.ID == id {
				a.jobs = append(a.jobs[:i], a.jobs[i+1:]...)
				break
			}
		}
		defer a.saveHistory()
	case "open", "reveal":
		a.mu.Unlock()
		if file == "" {
			return errors.New("aucun fichier")
		}
		if _, err := os.Stat(file); err != nil {
			return errors.New("fichier déplacé ou supprimé")
		}
		if act == "open" {
			return shellOpen(file)
		}
		return reveal(file)
	}
	a.mu.Unlock()
	a.notify()
	a.saveQueue()
	return nil
}

func (a *App) handleEvents(w http.ResponseWriter, r *http.Request) {
	fl, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "no stream", 500)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	ch := make(chan []byte, 8)
	a.mu.Lock()
	a.clients[ch] = struct{}{}
	a.lastSeen = time.Now()
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		delete(a.clients, ch)
		a.lastSeen = time.Now()
		if len(a.clients) == 0 {
			a.uiFocused = false
		}
		a.mu.Unlock()
		go a.maybeTellBackground()
	}()
	fmt.Fprintf(w, "retry: 1000\ndata: %s\n\n", a.stateJSON())
	fl.Flush()
	ping := time.NewTicker(15 * time.Second)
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
}

// Premiere fermeture de la fenetre : on explique que ClipDL continue en arriere-plan.
func (a *App) maybeTellBackground() {
	time.Sleep(3 * time.Second)
	a.mu.Lock()
	tell := len(a.clients) == 0 && a.cfg.Background && !a.cfg.ToldBack
	if tell {
		a.cfg.ToldBack = true
		a.saveConfigLocked()
	}
	a.mu.Unlock()
	if tell {
		trayNotify("KasumiDL reste actif ici", "Il continue d'attraper les liens copiés. Clic sur l'icône pour le rouvrir, clic droit → Quitter pour le fermer.")
	}
}

// Deno : moteur JavaScript dont yt-dlp a besoin pour YouTube (depuis fin 2025).
func (a *App) setupDeno() {
	defer close(a.denoDone)
	local := filepath.Join(a.binDir, exeName("deno"))
	path, state := "", "missing"
	if _, err := os.Stat(local); err == nil {
		path, state = local, "ok"
	} else if p, err := exec.LookPath(exeName("deno")); err == nil {
		path, state = p, "ok"
	}
	if state != "ok" && !a.offline && runtime.GOOS == "windows" {
		a.setSetup(func(s *Setup) { s.Deno, s.Msg, s.Pct = "installing", "Installation du module YouTube…", 0 })
		zipPath := filepath.Join(a.binDir, "deno.zip")
		err := download(context.Background(), denoURL, zipPath, nil, func(p float64) { a.setSetup(func(s *Setup) { s.Pct = p }) })
		if err == nil {
			err = extractFiles(zipPath, a.binDir, "deno.exe")
		}
		_ = os.Remove(zipPath)
		if err == nil {
			path, state = local, "ok"
		}
	}
	a.mu.Lock()
	a.denoPath = path
	a.setup.Deno = state
	a.setup.Msg, a.setup.Pct = "", -1
	a.mu.Unlock()
	a.notify()
}

var (
	diskMu   sync.Mutex
	diskPath string
	diskAt   time.Time
	diskVal  int64 = -1
)

// cachedDiskFree : espace libre du disque, rafraichi toutes les 15 s au plus.
func cachedDiskFree(path string) int64 {
	diskMu.Lock()
	defer diskMu.Unlock()
	if path != diskPath || time.Since(diskAt) > 15*time.Second {
		diskPath, diskAt = path, time.Now()
		if v, err := diskFree(path); err == nil {
			diskVal = v
		} else {
			diskVal = -1
		}
	}
	return diskVal
}
