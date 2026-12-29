package main

// Storage with a local fallback: recordings normally live on the NAS (cfg.Storage). If the NAS stops responding
// (not mounted, or no answer within 5 s), recording continues locally instead (cfg.FallbackStorage), and when the NAS
// is back, the local files are moved over. Playback, timeline and thumbnails read from both places.
// If there is no room locally, the oldest HD files (main) are deleted first and then the oldest SD files (sub), so
// at least one day of SD can be kept (depends on the disk size). Without "fallback_storage" = pause as before.

import (
	"errors"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

type Store struct {
	main, local string
	previous    []string // earlier storage places (after a change of storage): still played back and cleaned up
	useLocal    atomic.Bool
	moveMu      sync.Mutex
	minFreeGB   float64
}

var store = &Store{}

func initStore(cfg *Config) {
	store.main, store.local = cfg.Storage, cfg.FallbackStorage
	store.previous = cfg.PreviousStorage
	store.minFreeGB = cfg.FallbackMinFreeGB
	if store.minFreeGB <= 0 {
		store.minFreeGB = 3
	}
	if store.local != "" {
		os.MkdirAll(store.local, 0o755)
	}
}

// Active: where recording happens right now.
func (st *Store) Active() string {
	if st.useLocal.Load() {
		return st.local
	}
	return st.main
}

// Roots: all places where recordings may be (the active one first, earlier storage places last).
func (st *Store) Roots() []string {
	var out []string
	switch {
	case st.local == "":
		out = []string{st.main}
	case st.useLocal.Load():
		out = []string{st.local, st.main}
	default:
		out = []string{st.main, st.local}
	}
	out = slices.DeleteFunc(out, hung)
	for _, p := range st.previous {
		if fi, err := os.Stat(filepath.Join(p, "rec")); err == nil && fi.IsDir() {
			out = append(out, p)
		}
	}
	if len(out) == 0 {
		out = []string{st.Active()}
	}
	return out
}

// hung: a check of this drive has not returned for 5 s (see withTimeout). Whoever looks for a file there would hang too, and
// each would hold a thread.
func hung(root string) bool {
	for _, k := range []string{"stat:", "write:", "thumb:"} {
		if v, ok := probesBusy.Load(k + root); ok {
			if t := v.(*atomic.Int64).Load(); t != 0 && time.Now().UnixNano()-t > int64(5*time.Second) {
				return true
			}
		}
	}
	return false
}

// Find: the full path of a file (relative to the storage root), where it exists.
func (st *Store) Find(rel string) string {
	roots := st.Roots()
	for _, r := range roots {
		p := filepath.Join(r, rel)
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return filepath.Join(roots[0], rel)
}

// Remove removes a file everywhere.
func (st *Store) Remove(rel string) {
	for _, r := range st.Roots() {
		os.Remove(filepath.Join(r, rel))
	}
}

// statTimeout: does the path answer within the time? (a hanging NAS must not lock ArgusSen)
func statTimeout(p string, d time.Duration) bool {
	return withTimeout("stat:"+p, d, func() bool { _, err := os.Stat(p); return err == nil })
}

var probesBusy sync.Map // key → *atomic.Int64: when the file system call that has not returned yet began (0 = none)

// retryHung: after this long, a new call is tried although the old one still hangs – the drive may have been mounted
// again since. At most 144 extra threads a day.
var retryHung = 10 * time.Minute

// withTimeout runs fn and gives up after d (false). A call on a hanging drive never returns and holds an OS thread, so
// while the previous call for the same key still hangs, no new one is started (false at once) – otherwise every check
// (every 20 s) would leave one more thread, and Go stops the program at 10,000 threads.
func withTimeout(key string, d time.Duration, fn func() bool) bool {
	v, _ := probesBusy.LoadOrStore(key, new(atomic.Int64))
	busy := v.(*atomic.Int64)
	now, old := time.Now().UnixNano(), busy.Load()
	if old != 0 && now-old < int64(retryHung) || !busy.CompareAndSwap(old, now) {
		return false
	}
	ch := make(chan bool, 1)
	go func() {
		ok := fn()
		busy.CompareAndSwap(now, 0) // before the answer, so the caller can ask again at once
		ch <- ok
	}()
	select {
	case ok := <-ch:
		return ok
	case <-time.After(d):
		return false
	}
}

// mainOK: is the NAS mounted and does it answer?
// ARGUS_TEST_NAS_DOWN=<file>: for testing only – if the file exists, act as if the NAS is gone.
func (s *Server) mainOK() bool {
	if p := os.Getenv("ARGUS_TEST_NAS_DOWN"); p != "" {
		if _, err := os.Stat(p); err == nil {
			return false
		}
	}
	return storageMounted(s.cfg.StorageMount) && statTimeout(s.cfg.Storage, 5*time.Second) && writeProbe(s.cfg.Storage, 5*time.Second)
}

// writeProbe: can the drive be written to? A USB drive pulled out stays in /proc/mounts (Home Assistant still calls it
// active) while every write fails with "Input/output error", and stat answers from cache – so only a real write shows it.
// One fixed file is overwritten in place (no new file every 20 s in a NAS recycle bin). A FULL drive counts as present:
// it answers, and the disk guard must be allowed to free space on it (it skips a storage that is "gone").
func writeProbe(dir string, d time.Duration) bool {
	return withTimeout("write:"+dir, d, func() bool {
		f, err := os.OpenFile(filepath.Join(dir, ".argus-probe"), os.O_WRONLY|os.O_CREATE, 0o644)
		if err == nil {
			if _, err = f.WriteAt([]byte{1}, 0); err == nil {
				err = f.Sync()
			}
			if cerr := f.Close(); err == nil {
				err = cerr
			}
		}
		return err == nil || errors.Is(err, syscall.ENOSPC) || errors.Is(err, syscall.EDQUOT)
	})
}

// switchStorage switches between NAS and local storage; the cameras restart so ffmpeg writes to the new place.
func (s *Server) switchStorage(local bool) {
	store.useLocal.Store(local)
	s.stopCams()
	os.MkdirAll(store.Active(), 0o755)
	for _, c := range cams.All() {
		s.startCam(c)
	}
}

// moveLocal moves local recordings and thumbnails to the NAS (after an outage). Stops on errors.
func moveLocal() {
	if store.local == "" || store.useLocal.Load() || !store.moveMu.TryLock() {
		return
	}
	defer store.moveMu.Unlock()
	var n int
	var bytes int64
	var moveErr error
	filepath.WalkDir(store.local, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || moveErr != nil {
			return nil
		}
		if store.useLocal.Load() { // the NAS disappeared again
			moveErr = os.ErrClosed
			return filepath.SkipAll
		}
		rel, _ := filepath.Rel(store.local, p)
		dst := filepath.Join(store.main, rel)
		if fi, err := os.Stat(dst); err == nil && fi.Size() >= info(d).Size() {
			os.Remove(p)
			return nil
		}
		if err := copyFile(p, dst); err != nil {
			moveErr = err
			return filepath.SkipAll
		}
		bytes += info(d).Size()
		n++
		os.Remove(p)
		return nil
	})
	removeEmptyDirs(store.local)
	if n > 0 || moveErr != nil {
		msg := ""
		if moveErr != nil {
			msg = " – stopped: " + moveErr.Error() + " (will retry later)"
		}
		log.Printf("Local storage: %d files (%.1f GB) moved back to the storage%s", n, float64(bytes)/1e9, msg)
	}
}

func info(d fs.DirEntry) fs.FileInfo {
	fi, err := d.Info()
	if err != nil {
		return zeroInfo{}
	}
	return fi
}

type zeroInfo struct{ fs.FileInfo }

func (zeroInfo) Size() int64 { return 0 }

func copyFile(src, dst string) error {
	os.MkdirAll(filepath.Dir(dst), 0o755)
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dst + ".moving"
	out, err := os.Create(tmp)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, dst)
}

func removeEmptyDirs(root string) {
	var dirs []string
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() && p != root {
			dirs = append(dirs, p)
		}
		return nil
	})
	sort.Slice(dirs, func(i, j int) bool { return len(dirs[i]) > len(dirs[j]) }) // deepest first
	for _, d := range dirs {
		os.Remove(d) // only if empty
	}
}

func freeGB(p string) float64 {
	var st syscall.Statfs_t
	if syscall.Statfs(p, &st) != nil {
		return -1
	}
	return float64(st.Bavail) * float64(st.Bsize) / 1e9
}
