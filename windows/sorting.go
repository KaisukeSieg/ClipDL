package main

// Rangement intelligent : chaque fichier va dans le dossier de son type
// (Images\ClipDL\GIF, Videos\ClipDL\MP4, Musique\ClipDL\MP3…), avec un sous-dossier par site.
// Le reste (programmes, archives, documents…) va dans Téléchargements, rangé en dossiers et sous-dossiers :
// Téléchargements\Programmes\Windows, Téléchargements\Archives\ZIP, Téléchargements\Documents\PDF…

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
		"programs":  ".exe .msi .msix .msixbundle .appx .appxbundle .apk .xapk .apks .dmg .pkg .deb .rpm .appimage .jar .bat .cmd .ps1 .reg",
		"documents": ".pdf .epub .mobi .azw3 .cbz .cbr .doc .docx .odt .rtf .xls .xlsx .ods .csv .ppt .pptx .odp .txt .md .json .xml .psd .clip .kra .ai .svg .ttf .otf .woff .woff2",
		"models":    ".safetensors .gguf .ckpt .pt .pth .onnx .blend .fbx .obj .glb .gltf .vrm .pmx .unitypackage .stl .3mf",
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

// Sous-dossiers parlants pour les fichiers hors images / vidéos / musique.
var groupOf = map[string]map[string]string{
	"programs": {
		".exe": "Windows", ".msi": "Windows", ".msix": "Windows", ".msixbundle": "Windows", ".appx": "Windows", ".appxbundle": "Windows",
		".bat": "Scripts", ".cmd": "Scripts", ".ps1": "Scripts", ".reg": "Scripts",
		".apk": "Android", ".xapk": "Android", ".apks": "Android",
		".dmg": "Mac", ".pkg": "Mac", ".deb": "Linux", ".rpm": "Linux", ".appimage": "Linux", ".jar": "Java",
	},
	"archives": {
		".zip": "ZIP", ".rar": "RAR", ".7z": "7Z", ".tar": "TAR", ".gz": "TAR", ".tgz": "TAR", ".bz2": "TAR", ".xz": "TAR", ".zst": "TAR",
		".iso": "Images disque", ".img": "Images disque",
	},
	"documents": {
		".pdf": "PDF", ".doc": "Word", ".docx": "Word", ".odt": "Word", ".rtf": "Word",
		".xls": "Excel", ".xlsx": "Excel", ".ods": "Excel", ".csv": "Excel",
		".ppt": "PowerPoint", ".pptx": "PowerPoint", ".odp": "PowerPoint",
		".epub": "Livres & BD", ".mobi": "Livres & BD", ".azw3": "Livres & BD", ".cbz": "Livres & BD", ".cbr": "Livres & BD",
		".txt": "Texte", ".md": "Texte", ".json": "Texte", ".xml": "Texte",
		".psd": "Dessin", ".clip": "Dessin", ".kra": "Dessin", ".ai": "Dessin", ".svg": "Dessin",
		".ttf": "Polices", ".otf": "Polices", ".woff": "Polices", ".woff2": "Polices",
	},
	"models": {
		".safetensors": "IA", ".gguf": "IA", ".ckpt": "IA", ".pt": "IA", ".pth": "IA", ".onnx": "IA",
		".blend": "3D", ".fbx": "3D", ".obj": "3D", ".glb": "3D", ".gltf": "3D", ".vrm": "3D", ".pmx": "3D", ".unitypackage": "3D", ".stl": "3D", ".3mf": "3D",
	},
}

// isMedia : images, vidéos et musique gardent leur rangement habituel (format + site).
func isMedia(cat string) bool { return cat == "images" || cat == "videos" || cat == "music" }

func subFolder(cat, ext string) string {
	if g := groupOf[cat][ext]; g != "" {
		return g
	}
	return formatFolder(ext)
}

// Dossiers racines par categorie (a appeler avec a.mu verrouille).
func (a *App) rootsLocked() map[string]string {
	out := map[string]string{}
	for cat, name := range catNames {
		base := ""
		if a.cfg.SortRoot == "windows" {
			if isMedia(cat) {
				if k := knownFolder(cat); k != "" {
					base = filepath.Join(k, "ClipDL")
				}
			} else if k := knownFolder("downloads"); k != "" {
				base = filepath.Join(k, name) // Téléchargements\Programmes, Téléchargements\Archives…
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
		dir := filepath.Join(roots[cat], subFolder(cat, ext))
		if withSite && site != "" && isMedia(cat) {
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
