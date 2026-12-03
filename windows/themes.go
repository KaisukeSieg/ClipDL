package main

// Themes perso : n'importe quelle image devient un fond, avec des couleurs tirees de l'image.

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"math"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type CustomTheme struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	File string `json:"file"`
	A1   string `json:"a1"`
	A2   string `json:"a2"`
}

func (a *App) themesDir() string { return filepath.Join(a.dataDir, "themes") }

// a appeler avec a.mu verrouille
func (a *App) customTheme(id string) *CustomTheme {
	for i := range a.cfg.CustomThemes {
		if a.cfg.CustomThemes[i].ID == id {
			return &a.cfg.CustomThemes[i]
		}
	}
	return nil
}

func (a *App) addCustomTheme() (string, error) {
	src, err := pickImageFile()
	if err != nil || src == "" {
		return "", err
	}
	b, err := os.ReadFile(src)
	if err != nil {
		return "", err
	}
	if len(b) > 40<<20 {
		return "", errors.New("image trop lourde (40 Mo max)")
	}
	ext := strings.ToLower(filepath.Ext(src))
	switch ext {
	case ".jpg", ".jpeg", ".png", ".gif", ".webp":
	default:
		return "", errors.New("format d'image non pris en charge")
	}
	id := fmt.Sprintf("perso-%d", time.Now().UnixNano()/1e6)
	if err := os.MkdirAll(a.themesDir(), 0o755); err != nil {
		return "", err
	}
	file := id + ext
	if err := os.WriteFile(filepath.Join(a.themesDir(), file), b, 0o644); err != nil {
		return "", err
	}
	a1, a2 := accentColors(b)
	name := strings.TrimSuffix(filepath.Base(src), filepath.Ext(src))
	if r := []rune(name); len(r) > 40 {
		name = string(r[:40])
	}
	a.mu.Lock()
	a.cfg.CustomThemes = append(a.cfg.CustomThemes, CustomTheme{ID: id, Name: name, File: file, A1: a1, A2: a2})
	a.cfg.Theme = id
	a.saveConfigLocked()
	a.mu.Unlock()
	a.notify()
	return id, nil
}

func (a *App) removeCustomTheme(id string) {
	a.mu.Lock()
	keep := a.cfg.CustomThemes[:0]
	for _, t := range a.cfg.CustomThemes {
		if t.ID == id {
			_ = os.Remove(filepath.Join(a.themesDir(), t.File))
			continue
		}
		keep = append(keep, t)
	}
	a.cfg.CustomThemes = keep
	if a.cfg.Theme == id {
		a.cfg.Theme = themeIDs[0]
	}
	a.saveConfigLocked()
	a.mu.Unlock()
	a.notify()
}

func (a *App) serveCustomTheme(w http.ResponseWriter, r *http.Request) {
	id := path.Base(r.URL.Path)
	a.mu.Lock()
	t := a.customTheme(id)
	var file string
	if t != nil {
		file = t.File
	}
	a.mu.Unlock()
	if file == "" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "max-age=86400")
	http.ServeFile(w, r, filepath.Join(a.themesDir(), file))
}

// Deux couleurs vives et differentes de l'image (pour les boutons et la progression).
func accentColors(b []byte) (string, string) {
	const d1, d2 = "#ff5f6d", "#ffb347"
	img, _, err := image.Decode(bytes.NewReader(b))
	if err != nil {
		return d1, d2
	}
	bd := img.Bounds()
	type bucket struct {
		score   float64
		r, g, b float64
		n       float64
	}
	var hues [12]bucket
	const grid = 64
	for gy := 0; gy < grid; gy++ {
		for gx := 0; gx < grid; gx++ {
			x := bd.Min.X + gx*bd.Dx()/grid
			y := bd.Min.Y + gy*bd.Dy()/grid
			R, G, B, _ := img.At(x, y).RGBA()
			r, g, bl := float64(R>>8)/255, float64(G>>8)/255, float64(B>>8)/255
			mx, mn := math.Max(r, math.Max(g, bl)), math.Min(r, math.Min(g, bl))
			v := mx
			if mx == 0 {
				continue
			}
			s := (mx - mn) / mx
			if s < .35 || v < .4 {
				continue
			}
			var h float64
			switch {
			case mx == r:
				h = math.Mod((g-bl)/(mx-mn), 6)
			case mx == g:
				h = (bl-r)/(mx-mn) + 2
			default:
				h = (r-g)/(mx-mn) + 4
			}
			h *= 60
			if h < 0 {
				h += 360
			}
			k := int(h/30) % 12
			w := s * v * s
			hb := &hues[k]
			hb.score += w
			hb.r += r * w
			hb.g += g * w
			hb.b += bl * w
			hb.n += w
		}
	}
	idx := []int{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11}
	sort.Slice(idx, func(i, j int) bool { return hues[idx[i]].score > hues[idx[j]].score })
	hex := func(k int) string {
		hb := hues[k]
		// un peu plus lumineux pour les boutons
		f := func(c float64) int { return int(math.Min(255, c/hb.n*255*1.08)) }
		return fmt.Sprintf("#%02x%02x%02x", f(hb.r), f(hb.g), f(hb.b))
	}
	if hues[idx[0]].n == 0 {
		return d1, d2
	}
	first := idx[0]
	second := -1
	for _, k := range idx[1:] {
		dist := (k - first + 12) % 12
		if dist >= 2 && dist <= 10 && hues[k].n > 0 {
			second = k
			break
		}
	}
	if second < 0 {
		return hex(first), d2
	}
	return hex(first), hex(second)
}
