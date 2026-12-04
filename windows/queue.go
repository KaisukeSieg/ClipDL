package main

// v4 : file d'attente persistante (reprise après redémarrage), pause / reprise,
// file « cette nuit » avec plage horaire et limite de vitesse, extinction / veille à la fin,
// ajout en lot (https://site/image[001-120].jpg).

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type queued struct {
	Job  *Job     `json:"job"`
	Opts jobOpts  `json:"opts"`
	Req  *FileReq `json:"req,omitempty"`
}

func (a *App) queuePath() string { return filepath.Join(a.dataDir, "queue.json") }

// La file est enregistrée avec l'historique (même écrivain, regroupé).
func (a *App) saveQueue() { a.saveHistory() }

// a appeler avec a.mu verrouille
func (a *App) queueSnapshotLocked() []byte {
	var q []queued
	for _, j := range a.jobs {
		switch j.Status {
		case "pending", "running", "paused", "scheduled", "error", "choose":
			c := *j
			c.SegMap, c.Hist = nil, nil
			q = append(q, queued{Job: &c, Opts: j.opts, Req: j.req})
		}
	}
	if q == nil {
		q = []queued{}
	}
	b, _ := json.MarshalIndent(q, "", " ")
	return b
}

func writeAtomic(p string, b []byte) {
	tmp := p + ".tmp"
	if os.WriteFile(tmp, b, 0o644) == nil {
		_ = os.Rename(tmp, p)
	}
}

// Reprend les téléchargements non terminés de la dernière session.
func (a *App) loadQueue() {
	b, err := os.ReadFile(a.queuePath())
	if err != nil {
		return
	}
	var q []queued
	if json.Unmarshal(b, &q) != nil {
		return
	}
	for _, e := range q {
		j := e.Job
		if j == nil || j.URL == "" {
			continue
		}
		a.nextID++
		j.ID = a.nextID
		j.opts, j.req = e.Opts, e.Req
		j.Speed, j.Conns, j.ETA, j.Phase, j.SegMap, j.Hist = 0, 0, -1, "", nil, nil
		switch j.Status {
		case "running", "pending":
			j.Status = "pending"
			if j.Queue == "night" && !a.inNightLocked(time.Now()) {
				j.Status = "scheduled"
			}
		case "paused", "scheduled", "error", "choose":
		default:
			continue
		}
		a.jobs = append(a.jobs, j)
		if j.Status == "pending" {
			a.queue <- j.ID
		}
	}
}

// ------------------------------------------------------------------ pause / reprise

// a appeler avec a.mu verrouille
func (a *App) pauseLocked(j *Job) {
	switch j.Status {
	case "pending", "scheduled":
		j.Status = "paused"
	case "running":
		j.pausing = true
		if j.stop != nil {
			j.stop()
		}
		if j.cmd != nil && j.cmd.Process != nil {
			killTree(j.cmd.Process.Pid)
		}
	}
}

// a appeler avec a.mu verrouille
func (a *App) resumeLocked(j *Job) {
	if j.Status != "paused" && j.Status != "scheduled" {
		return
	}
	j.Status, j.Err, j.pausing, j.canceled = "pending", "", false, false
	if j.Queue == "night" && !a.inNightLocked(time.Now()) {
		j.Queue = "" // « reprendre » = tout de suite
	}
	a.queue <- j.ID
}

// Supprime les morceaux d'un fichier abandonné.
func dropPartial(j *Job) {
	if j.req != nil && j.req.Target != "" && j.Status != "done" {
		_ = os.Remove(j.req.Target + ".part")
		_ = os.Remove(statePath(j.req.Target))
	}
}

// ------------------------------------------------------------------ plage de nuit

func parseHM(s string) (int, bool) {
	h, m, ok := strings.Cut(strings.TrimSpace(s), ":")
	if !ok {
		return 0, false
	}
	hh, e1 := strconv.Atoi(h)
	mm, e2 := strconv.Atoi(m)
	if e1 != nil || e2 != nil || hh < 0 || hh > 23 || mm < 0 || mm > 59 {
		return 0, false
	}
	return hh*60 + mm, true
}

// a appeler avec a.mu verrouille
func (a *App) inNightLocked(t time.Time) bool {
	s, ok1 := parseHM(a.cfg.NightStart)
	e, ok2 := parseHM(a.cfg.NightEnd)
	if !ok1 || !ok2 || s == e {
		return false
	}
	m := t.Hour()*60 + t.Minute()
	if s < e {
		return m >= s && m < e
	}
	return m >= s || m < e // passe minuit
}

// Limite de vitesse en Mo/s en ce moment (a appeler avec a.mu verrouille).
func (a *App) currentRateLocked() int {
	if a.inNightLocked(time.Now()) {
		return a.cfg.NightRate
	}
	return a.cfg.RateLimit
}

// Démarre la file de nuit à l'heure dite, la met en pause à la fin de la plage,
// et gère « éteindre / veille quand tout est fini ».
func (a *App) scheduler() {
	wasNight := false
	nightWork := false
	for range time.Tick(15 * time.Second) {
		now := time.Now()
		a.mu.Lock()
		night := a.inNightLocked(now)
		changed := false
		for _, j := range a.jobs {
			if j.Queue != "night" {
				continue
			}
			switch {
			case night && j.Status == "scheduled":
				j.Status = "pending"
				a.queue <- j.ID
				changed, nightWork = true, true
			case !night && wasNight && (j.Status == "pending" || j.Status == "running"):
				a.pauseLocked(j) // fin de la plage : on reprendra la nuit prochaine
				if j.Status == "paused" {
					j.Status = "scheduled"
				}
				changed = true
			}
		}
		busy, nightBusy := false, false
		for _, j := range a.jobs {
			if j.Status == "pending" || j.Status == "running" || (j.Status == "scheduled" && j.Queue == "") {
				busy = true
				if j.Queue == "night" {
					nightBusy = true
				}
			}
		}
		act := ""
		if !busy && a.afterDone != "" && a.powerWhat == "" {
			act, a.afterDone = a.afterDone, ""
		}
		if act == "" && night && nightWork && !nightBusy && a.cfg.NightAfter != "" && a.powerWhat == "" {
			act = a.cfg.NightAfter
			nightWork = false
		}
		if !night {
			nightWork = false
		}
		wasNight = night
		a.mu.Unlock()
		if changed {
			a.notify()
			a.saveQueue()
		}
		if act != "" {
			a.schedulePower(act)
		}
	}
}

// ------------------------------------------------------------------ extinction / veille

const powerDelay = 60 * time.Second

func (a *App) schedulePower(what string) {
	a.mu.Lock()
	a.powerWhat, a.powerAt = what, time.Now().Add(powerDelay)
	a.mu.Unlock()
	a.notify()
	label := map[string]string{"shutdown": "Extinction du PC", "sleep": "Mise en veille"}[what]
	trayNotify(label+" dans 1 minute", "Tous les téléchargements sont finis. Ouvre KasumiDL pour annuler.")
	go func() {
		time.Sleep(powerDelay)
		a.mu.Lock()
		go_ := a.powerWhat == what && !a.powerAt.IsZero() && time.Now().After(a.powerAt.Add(-time.Second))
		if go_ {
			a.powerWhat = ""
		}
		a.mu.Unlock()
		a.notify()
		if go_ {
			a.updLog("%s apres la fin des telechargements", what)
			powerAction(what)
		}
	}()
}

func (a *App) cancelPower() {
	a.mu.Lock()
	a.powerWhat, a.powerAt = "", time.Time{}
	a.mu.Unlock()
	a.notify()
}

// ------------------------------------------------------------------ ajout en lot

var batchRe = regexp.MustCompile(`\[(\d+)-(\d+)\]|\[([a-z])-([a-z])\]`)

// Développe https://site/img[001-120].jpg en 120 liens (zéros conservés). Max 2000 liens.
func expandBatch(text string) string {
	var out []string
	for _, tok := range strings.Fields(text) {
		if !strings.HasPrefix(tok, "http") || !batchRe.MatchString(tok) {
			out = append(out, tok)
			continue
		}
		list := []string{tok}
		for batchRe.MatchString(list[0]) && len(list) < 2000 {
			var next []string
			for _, u := range list {
				loc := batchRe.FindStringSubmatchIndex(u)
				m := batchRe.FindStringSubmatch(u)
				var vals []string
				if m[1] != "" {
					lo, _ := strconv.Atoi(m[1])
					hi, _ := strconv.Atoi(m[2])
					if hi < lo {
						lo, hi = hi, lo
					}
					width := 0
					if strings.HasPrefix(m[1], "0") {
						width = len(m[1])
					}
					for i := lo; i <= hi && len(vals) < 2000; i++ {
						vals = append(vals, fmt.Sprintf("%0*d", width, i))
					}
				} else {
					for c := m[3][0]; c <= m[4][0]; c++ {
						vals = append(vals, string(c))
					}
				}
				for _, v := range vals {
					next = append(next, u[:loc[0]]+v+u[loc[1]:])
					if len(next) >= 2000 {
						break
					}
				}
			}
			list = next
		}
		out = append(out, list...)
	}
	return strings.Join(out, "\n")
}
