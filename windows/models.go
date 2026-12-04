package main

// v4 : modèles IA depuis Hugging Face et Civitai, rangés directement dans ComfyUI / LM Studio.
// - lien vers un fichier : téléchargé tout de suite (avec vérification SHA-256) ;
// - lien vers un dépôt / un modèle : KasumiDL propose les fichiers, avec une présélection
//   intelligente (une seule quantification GGUF, un seul format de poids…).

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

type ModelFile struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
	Sha  string `json:"sha,omitempty"`
	URL  string `json:"url"`
	Sel  bool   `json:"sel"`
	Sub  string `json:"sub"` // dossier ComfyUI deviné (checkpoints, loras…) ou "lmstudio"
	Note string `json:"note,omitempty"`
}

type ModelDirs struct {
	Comfy    string `json:"comfy"`    // dossier models de ComfyUI trouvé
	LMStudio string `json:"lmstudio"` // dossier models de LM Studio trouvé
}

var comfySubs = []string{"checkpoints", "loras", "vae", "embeddings", "controlnet", "upscale_models",
	"diffusion_models", "text_encoders", "clip_vision", "hypernetworks", "animatediff_models", "ipadapter", "unet", "clip"}

func envOrDefault(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return strings.TrimRight(v, "/")
	}
	return d
}

// ------------------------------------------------------------------ dossiers ComfyUI / LM Studio

func isDir(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.IsDir()
}

// a appeler avec a.mu verrouille
func (a *App) modelDirsLocked() ModelDirs {
	if a.mdirsCfg == a.cfg.ComfyDir+"|"+a.cfg.LMStudioDir && a.mdirs != nil {
		return *a.mdirs
	}
	d := ModelDirs{Comfy: findComfy(a.cfg.ComfyDir), LMStudio: findLMStudio(a.cfg.LMStudioDir)}
	a.mdirs, a.mdirsCfg = &d, a.cfg.ComfyDir+"|"+a.cfg.LMStudioDir
	return d
}

func findComfy(custom string) string {
	var cands []string
	if custom != "" {
		cands = append(cands, custom, filepath.Join(custom, "models"))
	}
	// ComfyUI Desktop : %APPDATA%\ComfyUI\config.json -> basePath
	if ad := os.Getenv("APPDATA"); ad != "" {
		if b, err := os.ReadFile(filepath.Join(ad, "ComfyUI", "config.json")); err == nil {
			var c struct {
				BasePath string `json:"basePath"`
			}
			if json.Unmarshal(b, &c) == nil && c.BasePath != "" {
				cands = append(cands, filepath.Join(c.BasePath, "models"))
			}
		}
	}
	home, _ := os.UserHomeDir()
	cands = append(cands, filepath.Join(home, "Documents", "ComfyUI", "models"), filepath.Join(home, "ComfyUI", "models"),
		`C:\ComfyUI\models`, `C:\ComfyUI_windows_portable\ComfyUI\models`)
	for _, c := range cands {
		if filepath.Base(c) == "models" && isDir(c) {
			return c
		}
		if isDir(filepath.Join(c, "checkpoints")) {
			return c
		}
	}
	return ""
}

func findLMStudio(custom string) string {
	home, _ := os.UserHomeDir()
	var cands []string
	if custom != "" {
		cands = append(cands, custom)
	}
	if b, err := os.ReadFile(filepath.Join(home, ".lmstudio", "settings.json")); err == nil {
		var c struct {
			Folder string `json:"downloadsFolder"`
		}
		if json.Unmarshal(b, &c) == nil && c.Folder != "" {
			cands = append(cands, c.Folder)
		}
	}
	cands = append(cands, filepath.Join(home, ".lmstudio", "models"), filepath.Join(home, ".cache", "lm-studio", "models"))
	for _, c := range cands {
		if isDir(c) {
			return c
		}
	}
	return ""
}

// Dossier final d'un fichier de modèle.
func (a *App) modelDest(sub, repo string) string {
	a.mu.Lock()
	md, out := a.modelDirsLocked(), a.cfg.OutDir
	a.mu.Unlock()
	repoDir := sanitizeName(strings.ReplaceAll(repo, "/", " - "), 80)
	switch {
	case sub == "lmstudio" && md.LMStudio != "":
		parts := strings.SplitN(repo, "/", 2)
		if len(parts) == 2 {
			return filepath.Join(md.LMStudio, sanitizeName(parts[0], 60), sanitizeName(parts[1], 80))
		}
		return filepath.Join(md.LMStudio, repoDir)
	case sub == "lmstudio" || sub == "" || sub == "downloads":
		return filepath.Join(out, "Modèles", repoDir)
	case md.Comfy != "":
		return filepath.Join(md.Comfy, sub)
	default:
		return filepath.Join(out, "Modèles", sub)
	}
}

// ------------------------------------------------------------------ reconnaissance des liens

var hfRe = regexp.MustCompile(`^/([^/]+)/([^/]+)(?:/(blob|resolve|tree)/([^/]+)(?:/(.*))?)?$`)
var civRe = regexp.MustCompile(`^/models/(\d+)`)
var civDlRe = regexp.MustCompile(`^/api/download/models/(\d+)`)

func isHF(h string) bool {
	return hostMatch(h, "huggingface.co") || hostMatch(h, "hf.co") || hostMatch(h, "hf-mirror.com")
}

func isModelURL(u string) bool {
	p, err := url.Parse(u)
	if err != nil {
		return false
	}
	h := strings.ToLower(p.Hostname())
	switch {
	case isHF(h):
		m := hfRe.FindStringSubmatch(p.Path)
		if m == nil {
			return false
		}
		switch m[1] { // pages du site, pas des modèles
		case "datasets", "spaces", "docs", "blog", "models", "papers", "settings", "login", "join", "pricing", "collections", "api", "organizations", "posts":
			return false
		}
		return true
	case hostMatch(h, "civitai.com") || hostMatch(h, "civitai.green"):
		return civRe.MatchString(p.Path) || civDlRe.MatchString(p.Path)
	}
	return false
}

// ------------------------------------------------------------------ Hugging Face

func (a *App) hfBase() string {
	a.mu.Lock()
	mirror := a.cfg.HFMirror
	a.mu.Unlock()
	if mirror {
		return envOrDefault("CLIPDL_HF_BASE", "https://hf-mirror.com")
	}
	return envOrDefault("CLIPDL_HF_BASE", "https://huggingface.co")
}

func (a *App) hfHeaders() map[string]string {
	a.mu.Lock()
	tok := strings.TrimSpace(a.cfg.HFToken)
	a.mu.Unlock()
	if tok == "" {
		return map[string]string{}
	}
	return map[string]string{"Authorization": "Bearer " + tok}
}

type hfSibling struct {
	Name string `json:"rfilename"`
	Size int64  `json:"size"`
	LFS  *struct {
		Sha  string `json:"sha256"`
		Size int64  `json:"size"`
	} `json:"lfs"`
}

func (a *App) hfRepo(ctx context.Context, repo, rev string) ([]hfSibling, error) {
	api := a.hfBase() + "/api/models/" + repo
	if rev != "" && rev != "main" {
		api += "/revision/" + url.PathEscape(rev)
	}
	b, err := fetchBytes(ctx, api+"?blobs=true", a.hfHeaders(), 32<<20)
	if err != nil {
		if strings.Contains(err.Error(), "HTTP 401") || strings.Contains(err.Error(), "HTTP 403") {
			return nil, errors.New("modèle protégé ou privé : accepte ses conditions sur huggingface.co, puis ajoute ton jeton dans Paramètres › Modèles IA")
		}
		if strings.Contains(err.Error(), "HTTP 404") {
			return nil, errors.New("modèle introuvable sur Hugging Face (lien ou nom incorrect ?)")
		}
		return nil, err
	}
	var info struct {
		Siblings []hfSibling `json:"siblings"`
	}
	if err := json.Unmarshal(b, &info); err != nil {
		return nil, err
	}
	return info.Siblings, nil
}

var quantRe = regexp.MustCompile(`(?i)(IQ[1-4]_[A-Z0-9_]+|Q[2-8]_K(?:_[SML]|_XL)?|Q[4-8]_[01]|F16|BF16|F32|Q8_0|MXFP4)`)
var splitRe = regexp.MustCompile(`-\d{5}-of-\d{5}\.gguf$`)
var upscaleRe = regexp.MustCompile(`^\d?x[-_]`)

// Devine le dossier ComfyUI d'un fichier d'après son chemin et son nom.
func guessSub(p string) string {
	low := strings.ToLower(p)
	if strings.HasSuffix(low, ".gguf") {
		if strings.Contains(low, "diffusion") || strings.Contains(low, "unet") || strings.Contains(low, "wan") || strings.Contains(low, "flux") {
			return "unet" // GGUF d'image/vidéo pour ComfyUI-GGUF
		}
		return "lmstudio"
	}
	for _, d := range comfySubs { // dépôts « split_files/<dossier>/… » de Comfy-Org
		if strings.Contains(low, "/"+d+"/") || strings.HasPrefix(low, d+"/") {
			return d
		}
	}
	base := path.Base(low)
	switch {
	case strings.Contains(base, "lora"):
		return "loras"
	case strings.Contains(base, "vae"):
		return "vae"
	case strings.Contains(base, "controlnet") || strings.HasPrefix(base, "control_"):
		return "controlnet"
	case strings.Contains(base, "clip_vision"):
		return "clip_vision"
	case strings.Contains(base, "esrgan") || strings.Contains(base, "upscale") || upscaleRe.MatchString(base):
		return "upscale_models"
	case strings.Contains(base, "t5xxl") || strings.Contains(base, "umt5") || strings.Contains(base, "clip_l") || strings.Contains(base, "clip_g") || strings.Contains(base, "text_encoder") || strings.Contains(base, "qwen_2.5_vl"):
		return "text_encoders"
	case strings.Contains(base, "unet") || strings.Contains(base, "diffusion_model") || strings.Contains(base, "_dit"):
		return "diffusion_models"
	case strings.Contains(base, "embedding") || strings.HasSuffix(base, ".pt") && strings.Contains(low, "embed"):
		return "embeddings"
	}
	return "checkpoints"
}

var weightExts = map[string]int{".safetensors": 3, ".gguf": 3, ".ckpt": 1, ".pt": 1, ".pth": 1, ".bin": 1, ".onnx": 2}

// Présélection façon gestionnaire intelligent : une seule quantification, un seul format.
func (a *App) preselect(files []ModelFile) {
	a.mu.Lock()
	pref := strings.ToUpper(a.cfg.GGUFQuant)
	a.mu.Unlock()
	var ggufs []int
	for i, f := range files {
		if strings.HasSuffix(strings.ToLower(f.Path), ".gguf") && !strings.Contains(strings.ToLower(path.Base(f.Path)), "mmproj") {
			ggufs = append(ggufs, i)
		}
	}
	if len(ggufs) > 0 {
		pick := ""
		order := []string{pref, "Q4_K_M", "Q5_K_M", "Q4_K_S", "Q6_K", "Q8_0", "Q4_0", "IQ4_XS"}
		for _, want := range order {
			for _, i := range ggufs {
				if q := quantRe.FindString(path.Base(files[i].Path)); strings.EqualFold(q, want) {
					pick = files[i].Path
					break
				}
			}
			if pick != "" {
				break
			}
		}
		if pick == "" {
			pick = files[ggufs[0]].Path
		}
		stem := splitRe.ReplaceAllString(pick, "")
		for _, i := range ggufs {
			if files[i].Path == pick || (splitRe.MatchString(files[i].Path) && splitRe.ReplaceAllString(files[i].Path, "") == stem) {
				files[i].Sel = true
			}
		}
		// modèle de vision : son projecteur (mmproj), en F16 de préférence
		best := -1
		for i, f := range files {
			b := strings.ToLower(path.Base(f.Path))
			if strings.Contains(b, "mmproj") && strings.HasSuffix(b, ".gguf") && (best < 0 || strings.Contains(b, "f16")) {
				best = i
			}
		}
		if best >= 0 {
			files[best].Sel = true
		}
		return
	}
	// poids d'un seul format (safetensors avant tout), à la racine du dépôt
	bestRank := 0
	for _, f := range files {
		if r := weightExts[strings.ToLower(path.Ext(f.Path))]; r > bestRank {
			bestRank = r
		}
	}
	var cand []int
	for i, f := range files {
		if weightExts[strings.ToLower(path.Ext(f.Path))] == bestRank && bestRank > 0 {
			cand = append(cand, i)
		}
	}
	var root []int
	for _, i := range cand {
		if !strings.Contains(files[i].Path, "/") {
			root = append(root, i)
		}
	}
	if len(root) > 0 && len(root) <= 3 {
		for _, i := range root {
			files[i].Sel = true
		}
	} else if len(cand) == 1 {
		files[cand[0]].Sel = true
	}
}

func (a *App) resolveHF(ctx context.Context, j *Job, u string) error {
	p, _ := url.Parse(u)
	m := hfRe.FindStringSubmatch(p.Path)
	repo, kind, rev, fpath := m[1]+"/"+m[2], m[3], m[4], m[5]
	if rev == "" {
		rev = "main"
	}
	sib, err := a.hfRepo(ctx, repo, rev)
	if err != nil {
		return err
	}
	base := a.hfBase()
	hasGGUF := false
	for _, s := range sib {
		hasGGUF = hasGGUF || strings.HasSuffix(strings.ToLower(s.Name), ".gguf")
	}
	var files []ModelFile
	for _, s := range sib {
		if s.Name == ".gitattributes" || strings.HasPrefix(s.Name, ".") {
			continue
		}
		sub := guessSub(s.Name)
		if weightExts[strings.ToLower(path.Ext(s.Name))] == 0 { // README, config… : avec le modèle
			sub = "downloads"
			if hasGGUF {
				sub = "lmstudio"
			}
		}
		f := ModelFile{Path: s.Name, Size: s.Size, Sub: sub,
			URL: base + "/" + repo + "/resolve/" + url.PathEscape(rev) + "/" + escapePath(s.Name)}
		if s.LFS != nil {
			f.Sha = s.LFS.Sha
			if f.Size == 0 {
				f.Size = s.LFS.Size
			}
		}
		files = append(files, f)
	}
	a.update(j, func() { j.Site, j.Title, j.Uploader = "Hugging Face", repo, strings.SplitN(repo, "/", 2)[0] })
	if (kind == "blob" || kind == "resolve") && fpath != "" { // un seul fichier
		for _, f := range files {
			if f.Path == fpath {
				return a.startModelFiles(j, repo, []ModelFile{f}, "auto")
			}
		}
		return a.startModelFiles(j, repo, []ModelFile{{Path: fpath, URL: base + "/" + repo + "/resolve/" + url.PathEscape(rev) + "/" + escapePath(fpath), Sub: guessSub(fpath)}}, "auto")
	}
	if kind == "tree" && fpath != "" { // un sous-dossier
		var in []ModelFile
		for _, f := range files {
			if strings.HasPrefix(f.Path, strings.TrimSuffix(fpath, "/")+"/") {
				in = append(in, f)
			}
		}
		files = in
	}
	if len(files) == 0 {
		return errors.New("aucun fichier dans ce dépôt")
	}
	sort.SliceStable(files, func(i, k int) bool { return files[i].Path < files[k].Path })
	if len(files) > 400 {
		files = files[:400]
	}
	a.preselect(files)
	a.update(j, func() { j.Choices, j.Dest, j.Kind = files, "auto", "model" })
	return errChoose
}

func escapePath(p string) string {
	parts := strings.Split(p, "/")
	for i := range parts {
		parts[i] = url.PathEscape(parts[i])
	}
	return strings.Join(parts, "/")
}

// ------------------------------------------------------------------ Civitai

var civTypes = map[string]string{"Checkpoint": "checkpoints", "LORA": "loras", "LoCon": "loras", "DoRA": "loras",
	"TextualInversion": "embeddings", "VAE": "vae", "Controlnet": "controlnet", "Upscaler": "upscale_models",
	"Hypernetwork": "hypernetworks", "MotionModule": "animatediff_models"}

type civVersion struct {
	ID        int    `json:"id"`
	Name      string `json:"name"`
	BaseModel string `json:"baseModel"`
	ModelID   int    `json:"modelId"`
	Model     *struct {
		Name string `json:"name"`
		Type string `json:"type"`
	} `json:"model"`
	Files []struct {
		Name    string  `json:"name"`
		SizeKB  float64 `json:"sizeKB"`
		Type    string  `json:"type"`
		Primary bool    `json:"primary"`
		URL     string  `json:"downloadUrl"`
		Hashes  struct {
			SHA256 string `json:"SHA256"`
		} `json:"hashes"`
		Meta struct {
			Fp     string `json:"fp"`
			Format string `json:"format"`
		} `json:"metadata"`
	} `json:"files"`
	Images []struct {
		URL string `json:"url"`
	} `json:"images"`
}

func (a *App) civHeaders() map[string]string {
	a.mu.Lock()
	tok := strings.TrimSpace(a.cfg.CivitaiToken)
	a.mu.Unlock()
	if tok == "" {
		return map[string]string{}
	}
	return map[string]string{"Authorization": "Bearer " + tok}
}

func (a *App) resolveCivitai(ctx context.Context, j *Job, u string) error {
	base := envOrDefault("CLIPDL_CIVITAI_BASE", "https://civitai.com")
	p, _ := url.Parse(u)
	var ver civVersion
	modelName, modelType := "", ""
	if m := civDlRe.FindStringSubmatch(p.Path); m != nil {
		b, err := fetchBytes(ctx, base+"/api/v1/model-versions/"+m[1], a.civHeaders(), 8<<20)
		if err != nil {
			return civErr(err)
		}
		if err := json.Unmarshal(b, &ver); err != nil {
			return err
		}
	} else {
		id := civRe.FindStringSubmatch(p.Path)[1]
		b, err := fetchBytes(ctx, base+"/api/v1/models/"+id, a.civHeaders(), 16<<20)
		if err != nil {
			return civErr(err)
		}
		var model struct {
			Name     string       `json:"name"`
			Type     string       `json:"type"`
			Versions []civVersion `json:"modelVersions"`
		}
		if err := json.Unmarshal(b, &model); err != nil {
			return err
		}
		if len(model.Versions) == 0 {
			return errors.New("aucune version téléchargeable pour ce modèle")
		}
		ver = model.Versions[0] // la plus récente
		if v := p.Query().Get("modelVersionId"); v != "" {
			for _, x := range model.Versions {
				if fmt.Sprint(x.ID) == v {
					ver = x
				}
			}
		}
		modelName, modelType = model.Name, model.Type
	}
	if ver.Model != nil {
		modelName, modelType = ver.Model.Name, ver.Model.Type
	}
	sub := civTypes[modelType]
	if sub == "" {
		sub = "downloads"
	}
	title := strings.TrimSpace(modelName + " · " + ver.Name)
	note := strings.TrimSpace(strings.Join([]string{modelType, ver.BaseModel}, " · "))
	var files []ModelFile
	for _, f := range ver.Files {
		fs := sub
		switch f.Type {
		case "VAE":
			fs = "vae"
		case "Training Data", "Archive", "Config":
			fs = "downloads"
		}
		n := strings.TrimSpace(strings.Join([]string{f.Type, f.Meta.Fp, f.Meta.Format}, " "))
		files = append(files, ModelFile{Path: f.Name, Size: int64(f.SizeKB * 1024), Sha: strings.ToLower(f.Hashes.SHA256),
			URL: f.URL, Sel: f.Primary, Sub: fs, Note: n})
	}
	if len(files) == 0 {
		return errors.New("aucun fichier dans cette version")
	}
	thumb := ""
	if len(ver.Images) > 0 && !strings.HasSuffix(strings.ToLower(ver.Images[0].URL), ".mp4") {
		thumb = ver.Images[0].URL
	}
	a.update(j, func() { j.Site, j.Title, j.Note, j.Thumb = "Civitai", title, note, thumb })
	if len(files) == 1 || civDlRe.MatchString(p.Path) {
		var pick []ModelFile
		for _, f := range files {
			if f.Sel || len(files) == 1 {
				pick = append(pick, f)
			}
		}
		if len(pick) == 0 {
			pick = files[:1]
		}
		return a.startModelFiles(j, modelName, pick, "auto")
	}
	a.update(j, func() { j.Choices, j.Dest, j.Kind = files, "auto", "model" })
	return errChoose
}

func civErr(err error) error {
	switch {
	case strings.Contains(err.Error(), "HTTP 401") || strings.Contains(err.Error(), "HTTP 403"):
		return errors.New("Civitai demande d'être connecté : ajoute ta clé API dans Paramètres › Modèles IA")
	case strings.Contains(err.Error(), "HTTP 404"):
		return errors.New("modèle introuvable sur Civitai")
	}
	return err
}

// ------------------------------------------------------------------ lancement

var errChoose = errors.New("choix des fichiers")

// Résout un lien de modèle (étape 1). Les fichiers choisis deviennent ensuite des téléchargements.
func (a *App) runModel(ctx context.Context, j *Job, o jobOpts) ([]string, string) {
	a.update(j, func() { j.Phase = "model" })
	var err error
	if isHF(hostOf(j.URL)) {
		err = a.resolveHF(ctx, j, j.URL)
	} else {
		err = a.resolveCivitai(ctx, j, j.URL)
	}
	a.update(j, func() { j.Phase = "" })
	switch {
	case err == errChoose:
		a.mu.Lock()
		j.choosing = true
		a.mu.Unlock()
		return nil, ""
	case err == errStarted:
		a.mu.Lock()
		j.choosing = true // remplacé par les fichiers lancés
		a.mu.Unlock()
		return nil, ""
	case err != nil:
		return nil, err.Error()
	}
	return nil, ""
}

var errStarted = errors.New("fichiers lancés")

// Transforme les fichiers choisis en téléchargements (un par fichier) et retire la carte « choix ».
func (a *App) startModelFiles(j *Job, repo string, files []ModelFile, dest string) error {
	a.mu.Lock()
	verify := a.cfg.VerifyHash
	opts := j.opts
	site, thumb, note, title := j.Site, j.Thumb, j.Note, j.Title
	a.mu.Unlock()
	hdr := a.hfHeaders()
	if site == "Civitai" {
		hdr = a.civHeaders()
	}
	var created []*Job
	for _, f := range files {
		sub := f.Sub
		if dest != "" && dest != "auto" {
			sub = dest
		}
		r := &FileReq{URL: f.URL, Headers: hdr, Dir: a.modelDest(sub, repo), Name: path.Base(f.Path), Size: f.Size, NoSort: true}
		if verify {
			r.SHA256 = f.Sha
		}
		t := path.Base(f.Path)
		if len(files) == 1 && title != "" && site == "Civitai" {
			t = title
		}
		created = append(created, &Job{URL: f.URL, Site: site, Status: "pending", Pct: -1, ETA: -1, Format: "file",
			Kind: "model", Title: t, Uploader: repo, Thumb: thumb, Note: strings.TrimPrefix(note+" → "+subLabel(sub), " → "),
			Dest: sub, opts: opts, req: r})
	}
	a.mu.Lock()
	for _, c := range created {
		a.nextID++
		c.ID = a.nextID
		a.jobs = append(a.jobs, c)
		a.queue <- c.ID
	}
	for i, x := range a.jobs { // la carte de départ est remplacée par les fichiers
		if x == j {
			a.jobs = append(a.jobs[:i], a.jobs[i+1:]...)
			break
		}
	}
	j.Status = "removed"
	a.mu.Unlock()
	a.notify()
	a.saveQueue()
	return errStarted
}

func subLabel(sub string) string {
	switch sub {
	case "lmstudio":
		return "LM Studio"
	case "downloads", "":
		return "Téléchargements"
	}
	return "ComfyUI/" + sub
}

// Réponse de la fenêtre : fichiers cochés + dossier.
func (a *App) chooseModelFiles(id int, paths []string, dest string) error {
	a.mu.Lock()
	j := a.find(id)
	if j == nil || j.Status != "choose" {
		a.mu.Unlock()
		return errors.New("introuvable")
	}
	want := map[string]bool{}
	for _, p := range paths {
		want[p] = true
	}
	var pick []ModelFile
	for _, f := range j.Choices {
		if want[f.Path] {
			pick = append(pick, f)
		}
	}
	repo := j.Title
	if j.Site == "Civitai" {
		repo = strings.SplitN(j.Title, " · ", 2)[0]
	}
	a.mu.Unlock()
	if len(pick) == 0 {
		return errors.New("coche au moins un fichier")
	}
	if dest != "auto" && dest != "lmstudio" && dest != "downloads" {
		ok := false
		for _, s := range comfySubs {
			ok = ok || s == dest
		}
		if !ok {
			dest = "auto"
		}
	}
	_ = a.startModelFiles(j, repo, pick, dest)
	return nil
}
