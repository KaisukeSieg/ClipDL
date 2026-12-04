package main

// Rangement intelligent : chaque fichier va dans le dossier de son type
// (Images\ClipDL\GIF, Videos\ClipDL\MP4, Musique\ClipDL\MP3…), avec un sous-dossier par site.

import (
	"os"
	"path/filepath"
	"strings"
)

var typeOf = map[string]string{
	".gif": "images", ".png": "images", ".jpg": "images", ".jpeg": "images", ".webp": "images",
	".avif": "images", ".apng": "images", ".bmp": "images", ".jfif": "images",
	".mp4": "videos", ".mkv": "videos", ".webm": "videos", ".mov": "videos", ".m4v": "videos", ".avi": "videos",
	".mp3": "music", ".m4a": "music", ".opus": "music", ".flac": "music", ".wav": "music", ".ogg": "music", ".aac": "music",
}

var catNames = map[string]string{"images": "Images", "videos": "Vidéos", "music": "Musique", "other": "Autres",
	"archives": "Archives", "programs": "Programmes", "documents": "Documents", "models": "Modèles"}

func init() { // v4 : fichiers du moteur accéléré
	for cat, exts := range map[string]string{
		"archives":  ".zip .rar .7z .tar .gz .tgz .bz2 .xz .zst .iso .img",
		"programs":  ".exe .msi .msix .appx .apk .xapk .dmg .deb .rpm .appimage .jar .bat",
		"documents": ".pdf .epub .cbz .cbr .doc .docx .xls .xlsx .ppt .pptx .odt .ods .csv .txt .psd .clip .kra .ttf .otf",
		"models":    ".safetensors .gguf .ckpt .pt .pth .onnx .blend .fbx .obj .glb .vrm .pmx .unitypackage",
	} {
		for _, e := range strings.Fields(exts) {
			if typeOf[e] == "" {
				typeOf[e] = cat
			}
		}
	}
}

// Sous-dossier de format : .jpeg -> JPG, .gif -> GIF…
func formatFolder(ext string) string {
	e := strings.ToUpper(strings.TrimPrefix(ext, "."))
	switch e {
	case "JPEG", "JFIF":
		return "JPG"
	case "":
		return "Autres"
	}
	return e
}

// Dossiers racines par categorie (a appeler avec a.mu verrouille).
func (a *App) rootsLocked() map[string]string {
	out := map[string]string{}
	for cat, name := range catNames {
		base := ""
		if a.cfg.SortRoot == "windows" && cat != "other" {
			if k := knownFolder(cat); k != "" {
				base = filepath.Join(k, "ClipDL")
			}
		}
		if base == "" {
			base = filepath.Join(a.cfg.OutDir, name)
		}
		out[cat] = base
	}
	return out
}

func (a *App) sortFiles(j *Job, o jobOpts, files []string) []string {
	a.mu.Lock()
	mode, site, roots := a.cfg.Sort, j.Site, a.rootsLocked()
	withSite := a.cfg.SortSite
	a.mu.Unlock()
	if mode != "type" {
		return files
	}
	out := make([]string, 0, len(files))
	for _, f := range files {
		ext := strings.ToLower(filepath.Ext(f))
		cat := typeOf[ext]
		if cat == "" {
			cat = "other"
		}
		dir := filepath.Join(roots[cat], formatFolder(ext))
		if withSite && site != "" {
			dir = filepath.Join(dir, sanitizeName(site, 40))
		}
		if filepath.Clean(filepath.Dir(f)) == filepath.Clean(dir) {
			out = append(out, f)
			continue
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			out = append(out, f)
			continue
		}
		dst := uniquePath(filepath.Join(dir, filepath.Base(f)))
		if err := moveFile(f, dst); err != nil {
			out = append(out, f)
			continue
		}
		a.cleanupEmpty(filepath.Dir(f), o.OutDir)
		out = append(out, dst)
	}
	return out
}

// Supprime les dossiers vides laisses derriere (ex. ClipDL\Twitter), sans remonter au-dela de stop.
// Pas pendant qu'un autre telechargement tourne : il ecrit peut-etre dans ce dossier.
func (a *App) cleanupEmpty(dir, stop string) {
	a.mu.Lock()
	busy := 0
	for _, j := range a.jobs {
		if j.Status == "running" {
			busy++
		}
	}
	a.mu.Unlock()
	if busy <= 1 {
		removeEmptyParents(dir, stop)
	}
}

func removeEmptyParents(dir, stop string) {
	stop = filepath.Clean(stop)
	for d := filepath.Clean(dir); d != stop && strings.HasPrefix(d, stop+string(os.PathSeparator)); d = filepath.Dir(d) {
		if os.Remove(d) != nil { // echoue si non vide
			return
		}
	}
}
