package main

// Storage choice in the Home Assistant app: where recordings are stored – Home Assistant's own disk or a network drive
// added in HA (Settings → System → Storage, usage "Media", shown under /media/<name>).
// The choice is stored in <data>/storage.json and takes effect when the app restarts (it does that itself).
// If the storage is on a network drive, it is watched that the drive is mounted. If it is not, recording
// falls back to local storage or pauses – otherwise the empty folder on HA's own disk would fill up without anyone noticing.
// The storage choice exists only in the Home Assistant app ("ingress": true). The watch also works on an ordinary server
// with "storage_mount" in the configuration (e.g. "/mnt/nas").

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
)

const localStorageDir = "/media/argus"

type storageChoice struct {
	Path     string   `json:"path"`
	Mount    string   `json:"mount"`    // the dedicated drive's mount point ("" = HA's own disk)
	Kind     string   `json:"kind"`     // "network" or "disk" (empty in files from before 1.2.5 = network)
	Previous []string `json:"previous"` // earlier places: their recordings are still played back and cleaned up by age
}

type storagePlace struct {
	Path    string  `json:"path"`
	Name    string  `json:"name"`
	Type    string  `json:"type"` // "local" (Home Assistant's own disk), "network" or "disk" (a USB drive or other local disk)
	Mounted bool    `json:"mounted"`
	Current bool    `json:"current"`
	FreeGB  float64 `json:"free_gb"`
	TotalGB float64 `json:"total_gb"`
}

func storageChoiceFile(cfg *Config) string {
	p := filepath.Join(cfg.Data, "storage.json")
	if _, err := os.Stat(p); err != nil { // before 2026-11-20 the file was called lager.json
		if old := filepath.Join(cfg.Data, "lager.json"); fileExists(old) {
			os.Rename(old, p)
		}
	}
	return p
}

func fileExists(p string) bool { _, err := os.Stat(p); return err == nil }

// applyStorageChoice reads the stored choice (Home Assistant app) and sets cfg.Storage/StorageMount.
func applyStorageChoice(cfg *Config) {
	b, err := os.ReadFile(storageChoiceFile(cfg))
	if err != nil {
		return
	}
	var v storageChoice
	if json.Unmarshal(b, &v) == nil && v.Path != "" {
		cfg.Storage, cfg.StorageMount, cfg.PreviousStorage, cfg.StorageKind = v.Path, v.Mount, v.Previous, v.Kind
	}
}

// Kinds of drive under /media. Network drives (cifs/nfs) are added in Home Assistant as network storage; local disks
// (a USB drive or a second internal disk) as local storage – Supervisor 2026.10.1 and newer mounts them the same way,
// directly under /media/<name>. Both are dedicated drives that can go away, unlike Home Assistant's own disk.
var networkFS = map[string]bool{"cifs": true, "smb3": true, "nfs": true, "nfs4": true}
var diskFS = map[string]bool{"ext2": true, "ext3": true, "ext4": true, "vfat": true, "exfat": true, "ntfs": true, "ntfs3": true,
	"btrfs": true, "f2fs": true, "xfs": true, "fuseblk": true}

// driveKind: "network", "disk" or "" for a file system type from /proc/mounts.
func driveKind(fsType string) string {
	switch {
	case networkFS[fsType]:
		return "network"
	case diskFS[fsType]:
		return "disk"
	}
	return ""
}

// wakeMount: Home Assistant mounts its storages on first access (systemd automount – /proc/mounts shows only "autofs" until
// then, and a USB drive that was pulled out and put back is mounted again on the next access). statfs triggers it; a
// network drive that does not answer must not hold us up.
func wakeMount(p string) {
	withTimeout("wake:"+p, 3*time.Second, func() bool {
		var st syscall.Statfs_t
		return syscall.Statfs(p, &st) == nil
	})
}

// mediaDrives: network drives and local disks mounted directly under /media (mount point → "network"/"disk").
// wake: first touch every folder in /media so storages that have not been used yet get mounted (the storage page);
// the disk guard and the retention only ask about the drive in use, which is mounted already.
func mediaDrives(wake bool) map[string]string {
	if ents, err := os.ReadDir("/media"); wake && err == nil {
		for _, e := range ents {
			if e.IsDir() {
				wakeMount(filepath.Join("/media", e.Name()))
			}
		}
	}
	f, err := os.Open("/proc/mounts")
	if err != nil {
		return map[string]string{}
	}
	defer f.Close()
	return parseMediaDrives(f)
}

// parseMediaDrives: the drives directly under /media in a /proc/mounts listing ("autofs" entries – a storage not mounted
// yet – are left out).
func parseMediaDrives(r io.Reader) map[string]string {
	out := map[string]string{}
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		p := strings.Fields(sc.Text())
		if len(p) < 3 {
			continue
		}
		mp := strings.ReplaceAll(p[1], `\040`, " ")
		if k := driveKind(p[2]); k != "" && filepath.Dir(mp) == "/media" {
			out[mp] = k
		}
	}
	return out
}

// storageMounted: is the dedicated drive (network drive or local disk) mounted on mount? Used both in the HA app
// (/media/<drive>) and on an ordinary server ("storage_mount": "/mnt/nas"). "" = nothing to check.
func storageMounted(mount string) bool {
	if mount == "" {
		return true
	}
	wakeMount(mount)
	f, err := os.Open("/proc/mounts")
	if err != nil {
		return true // cannot check – do not stop the recording
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		p := strings.Fields(sc.Text())
		if len(p) >= 3 && strings.ReplaceAll(p[1], `\040`, " ") == mount && driveKind(p[2]) != "" {
			return true
		}
	}
	return false
}

func diskGB(p string) (free, total float64) {
	var st syscall.Statfs_t
	if syscall.Statfs(p, &st) != nil {
		return 0, 0
	}
	return float64(st.Bavail) * float64(st.Bsize) / 1e9, float64(st.Blocks) * float64(st.Bsize) / 1e9
}

func (s *Server) storagePlaces() []storagePlace {
	if !s.cfg.Ingress { // the standalone server: the folder is chosen outside ArgusSen (a Docker volume)
		typ := "local"
		if s.cfg.StorageMount != "" || isNetwork(s.cfg.Storage) {
			typ = "network"
		}
		p := storagePlace{Path: s.cfg.Storage, Name: "The recordings folder", Type: typ, Current: true, Mounted: true}
		p.FreeGB, p.TotalGB = diskGB(s.cfg.Storage)
		return []storagePlace{p}
	}
	places := []storagePlace{{Path: localStorageDir, Name: "Home Assistant's own disk", Type: "local", Mounted: true}}
	for mp, kind := range mediaDrives(true) {
		name := "Network drive "
		if kind == "disk" {
			name = "Local disk "
		}
		places = append(places, storagePlace{Path: filepath.Join(mp, "argus"), Name: name + filepath.Base(mp), Type: kind, Mounted: true})
	}
	sort.Slice(places[1:], func(i, j int) bool { return places[1+i].Path < places[1+j].Path })
	found := false
	for i := range places {
		if places[i].Path == s.cfg.Storage {
			places[i].Current, found = true, true
		}
	}
	if !found { // the current location no longer exists (e.g. network drive not mounted)
		typ, placeName := "local", "Current storage"
		if s.cfg.StorageMount != "" {
			typ, placeName = "network", "Network drive "+filepath.Base(s.cfg.StorageMount)
			if s.cfg.StorageKind == "disk" {
				typ, placeName = "disk", "Local disk "+filepath.Base(s.cfg.StorageMount)
			}
		}
		places = append(places, storagePlace{Path: s.cfg.Storage, Name: placeName, Type: typ, Current: true, Mounted: storageMounted(s.cfg.StorageMount)})
	}
	for i := range places {
		p := places[i].Path
		if places[i].Type == "local" {
			p = "/media"
		} else if !places[i].Mounted {
			continue
		} else {
			p = filepath.Dir(p)
		}
		places[i].FreeGB, places[i].TotalGB = diskGB(p)
	}
	return places
}

func (s *Server) getStorage(w http.ResponseWriter, r *http.Request) {
	if !s.cfg.Ingress && !s.cfg.Standalone {
		http.NotFound(w, r)
		return
	}
	writeJSON(w, map[string]any{"current": s.cfg.Storage, "ok": !s.storagePaused.Load(), "places": s.storagePlaces(),
		"retention": s.ev.settings.Retention(), "estimate_gb": s.estimateGB(s.ev.settings.Retention()), "min_free_gb": minFreeFor(s.cfg, store.main),
		"retention_default": s.ev.settings.RetentionIsDefault(), "default_retention": s.ev.settings.DefaultRetention(),
		"used_gb": currentUsedGB(), "used_pending": usage.Load() < 0, "max_gb": s.ev.settings.MaxGB()})
}

// usedGB: the space ArgusSen's recordings and thumbnails take in root (-1 if it takes longer than limit,
// e.g. on a slow network drive).
func usedGB(root string, limit time.Duration) float64 {
	b := usedBytes(root, limit)
	if b < 0 {
		return -1
	}
	return math.Round(float64(b)/1e9*10) / 10
}

// currentUsedGB: ArgusSen's use of the main storage from the background measurement (-1 until the first one is
// done – walking the recordings here made the storage page wait for seconds on a network drive).
func currentUsedGB() float64 {
	if b := usage.Load(); b >= 0 {
		return math.Round(float64(b)/1e9*10) / 10
	}
	return -1
}

// usedBytes: the bytes ArgusSen's recordings and thumbnails take in root (-1 if it takes longer than limit).
func usedBytes(root string, limit time.Duration) int64 {
	deadline := time.Now().Add(limit)
	var total int64
	stop := errors.New("stop")
	for _, d := range []string{"rec", "events"} {
		err := filepath.WalkDir(filepath.Join(root, d), func(p string, e fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if time.Now().After(deadline) {
				return stop
			}
			if !e.IsDir() {
				if fi, err := e.Info(); err == nil {
					total += fi.Size()
				}
			}
			return nil
		})
		if err == stop {
			return -1
		}
	}
	return total
}

// estimateGB: the space the recordings will take with the retention rt, from the size of each camera's newest
// complete one-minute files (SD for sub_days, HD for main_hours). HD around events comes on top.
// The sizes come from measureMinuteSizes (every 5 minutes in the background): reading the day folders on a network
// drive took ~0.7 s for 7 cameras, and the storage page waited for it.
func (s *Server) estimateGB(rt Retention) float64 {
	var total float64
	for _, id := range s.camIDs() {
		sz, ok := minuteSizes.Load(id)
		if !ok { // a camera added since the last measurement
			rn := s.runner(id)
			if rn == nil {
				continue
			}
			sz = s.minuteSize(rn)
		}
		v := sz.([2]int64)
		total += float64(v[0])*1440*float64(rt.SubDays) + float64(v[1])*60*float64(rt.MainHours)
	}
	return math.Round(total/1e9*10) / 10
}

// minuteSizes: per camera the size of the newest complete one-minute files {sub, main} in bytes.
var minuteSizes sync.Map

func (s *Server) minuteSize(rn *CamRunner) [2]int64 {
	v := [2]int64{lastCompleteSize(rn.segDir("sub")), lastCompleteSize(rn.segDir("main"))}
	minuteSizes.Store(rn.cam.ID, v)
	return v
}

// measureMinuteSizes keeps minuteSizes up to date (at the start and every 5 minutes).
func (s *Server) measureMinuteSizes(ctx context.Context) {
	for {
		for _, id := range s.camIDs() {
			if rn := s.runner(id); rn != nil {
				s.minuteSize(rn)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(5 * time.Minute):
		}
	}
}

// GET/PUT /api/admin/retention: how long recordings are kept (and the space it will take).
func (s *Server) retentionOut() map[string]any {
	rt := s.ev.settings.Retention()
	return map[string]any{"retention": rt, "estimate_gb": s.estimateGB(rt), "retention_default": s.ev.settings.RetentionIsDefault(),
		"default_retention": s.ev.settings.DefaultRetention(), "max_gb": s.ev.settings.MaxGB()}
}

func (s *Server) getRetention(w http.ResponseWriter, r *http.Request) { writeJSON(w, s.retentionOut()) }

// PUT {sub_days, main_hours, event_days} saves a choice; {"default": true} goes back to the default for the storage.
func (s *Server) putRetention(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Retention
		Default bool `json:"default"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if in.Default {
		if err := s.ev.settings.ResetRetention(); err != nil {
			jsonErr(w, 500, err.Error())
			return
		}
		rt := s.ev.settings.Retention()
		log.Printf("Recordings are kept: SD %d days, HD %d hours, events %d days (set by %s)", rt.SubDays, rt.MainHours, rt.EventDays, userOf(r).Name)
		writeJSON(w, s.retentionOut())
		return
	}
	rt := in.Retention
	if err := s.ev.settings.SetRetention(rt); err != nil {
		jsonErr(w, 400, err.Error())
		return
	}
	log.Printf("Recordings are kept: SD %d days, HD %d hours, events %d days (set by %s)", rt.SubDays, rt.MainHours, rt.EventDays, userOf(r).Name)
	writeJSON(w, s.retentionOut())
}

func (s *Server) putStorage(w http.ResponseWriter, r *http.Request) {
	if !s.cfg.Ingress {
		http.NotFound(w, r)
		return
	}
	var in struct{ Path string }
	if !readJSON(w, r, &in) {
		return
	}
	var chosen *storagePlace
	for _, st := range s.storagePlaces() {
		if st.Path == in.Path {
			chosen = &st
			break
		}
	}
	if chosen == nil || !chosen.Mounted {
		jsonErr(w, 400, "that location does not exist or is not available")
		return
	}
	if chosen.Path == s.cfg.Storage {
		writeJSON(w, map[string]any{"ok": true, "restart": false})
		return
	}
	v := storageChoice{Path: chosen.Path}
	for _, p := range append(append([]string{}, s.cfg.PreviousStorage...), s.cfg.Storage) {
		if p != chosen.Path && !contains(v.Previous, p) {
			v.Previous = append(v.Previous, p)
		}
	}
	if chosen.Type == "network" || chosen.Type == "disk" {
		v.Mount, v.Kind = filepath.Dir(chosen.Path), chosen.Type
	}
	if err := os.MkdirAll(v.Path, 0o755); err != nil {
		jsonErr(w, 500, "cannot write there: "+err.Error())
		return
	}
	b, _ := json.Marshal(v)
	if err := os.WriteFile(storageChoiceFile(s.cfg), b, 0o644); err != nil {
		jsonErr(w, 500, err.Error())
		return
	}
	log.Printf("Storage changed to %s (%s) by %s – ArgusSen restarts", v.Path, chosen.Name, userOf(r).Name)
	writeJSON(w, map[string]any{"ok": true, "restart": true})
	go func() {
		time.Sleep(time.Second)
		restartSelf()
	}()
}

// restartSelf asks the Supervisor to restart the app (requires hassio_api). If that fails, the program exits.
func restartSelf() {
	req, _ := http.NewRequest("POST", "http://supervisor/addons/self/restart", nil)
	req.Header.Set("Authorization", "Bearer "+os.Getenv("SUPERVISOR_TOKEN"))
	resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	if err == nil {
		resp.Body.Close()
		if resp.StatusCode == 200 {
			return
		}
		log.Printf("restart: Supervisor answered %d", resp.StatusCode)
	} else {
		log.Printf("restart: %v", err)
	}
	os.Exit(1)
}

// unstick starts the streams again whose recording hangs in a write that never returns, once the drive answers.
func (s *Server) unstick() {
	for _, id := range s.camIDs() {
		r := s.runner(id)
		if r == nil {
			continue
		}
		for _, st := range []string{"main", "sub"} {
			r.mu.Lock()
			stuck := r.recErr[st] == errStuck.Error()
			r.mu.Unlock()
			if stuck && s.mainOK() {
				r.restart(st, errStuck)
			}
		}
	}
}

// watchStorage keeps an eye on the NAS (network drive). With a local fallback (fallback_storage) recording continues locally
// while the NAS is gone, and the local files are moved over afterwards; without a fallback recording is paused.
// It only switches after 2 equal measurements in a row (40 s), so a single slow answer does not restart the cameras.
func (s *Server) watchStorage() {
	t := time.NewTicker(20 * time.Second)
	defer t.Stop()
	if s.cfg.StorageMount == "" { // an ordinary folder: nothing to switch to or to wait for
		for range t.C {
			if s.ctx.Err() != nil {
				return
			}
			s.unstick()
		}
	}
	var bad, good int
	for {
		if s.mainOK() {
			good, bad = good+1, 0
			s.unstick()
		} else {
			bad, good = bad+1, 0
		}
		// a local disk added in Home Assistant (/media/<name>, e.g. a USB drive) that fails: tell the integration, which can
		// have it mounted again. Not network drives: they reconnect by themselves, and a re-mount would also cut off other
		// apps using the same share every time the NAS is slow or down.
		if s.cfg.Ingress && s.cfg.StorageKind == "disk" && filepath.Dir(s.cfg.StorageMount) == "/media" {
			switch {
			case bad >= 2:
				s.driveDown.Store(filepath.Base(s.cfg.StorageMount))
			case good >= 1:
				s.driveDown.Store("")
			}
		}
		if store.local != "" {
			switch {
			case bad >= 2 && !store.useLocal.Load():
				log.Printf("ERROR: the storage (%s) is not responding – recording locally in %s until it is back", s.cfg.Storage, store.local)
				s.switchStorage(true)
			case good >= 2 && store.useLocal.Load():
				log.Printf("The storage (%s) is back – recording there again and moving the local recordings over", s.cfg.Storage)
				s.switchStorage(false)
				go moveLocal()
				go s.removeEmpty()
			case good >= 1 && !store.useLocal.Load():
				go moveLocal() // leftovers from an earlier outage (e.g. if ArgusSen was restarted meanwhile)
			}
		} else {
			paused := s.storagePaused.Load()
			switch {
			case bad >= 2 && !paused:
				s.storagePaused.Store(true)
				log.Printf("ERROR: storage %s is not available (the drive is not responding) – recording paused", s.cfg.Storage)
				s.stopCams()
			case good >= 1 && paused:
				os.MkdirAll(s.cfg.Storage, 0o755)
				s.storagePaused.Store(false)
				log.Printf("Storage %s is available again – recording resumed", s.cfg.Storage)
				for _, c := range cams.All() {
					s.startCam(c)
				}
				go s.removeEmpty()
			}
		}
		select {
		case <-s.ctx.Done():
			return
		case <-t.C:
		}
	}
}

// PUT /api/admin/storage/limit {max_gb}: the most space ArgusSen may take (0 = no limit).
func (s *Server) putStorageLimit(w http.ResponseWriter, r *http.Request) {
	var in struct {
		MaxGB float64 `json:"max_gb"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if err := s.ev.settings.SetMaxGB(math.Round(in.MaxGB)); err != nil {
		jsonErr(w, 400, err.Error())
		return
	}
	if v := s.ev.settings.MaxGB(); v > 0 {
		log.Printf("Storage limit for ArgusSen: %.0f GB (set by %s)", v, userOf(r).Name)
	} else {
		log.Printf("Storage limit for ArgusSen: none (set by %s)", userOf(r).Name)
	}
	writeJSON(w, s.retentionOut())
}
