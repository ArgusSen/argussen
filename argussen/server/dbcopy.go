package main

// The database's safety copy. A database can be damaged by a power cut on a bad disk or an SD card. Once a day, and a minute
// after an administrator has changed something, a checked copy is written next to it (argus.db.backup). At the start the
// database is checked: a damaged one is put aside (argus.db.damaged-<time>) and the copy is used instead.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"modernc.org/sqlite"
)

var (
	dbWriteFailed atomic.Bool              // the last write failed, e.g. because the disk is full (shown on Status)
	copySoon      = make(chan struct{}, 1) // an administrator changed something: copy the database in a moment
	errDamaged    = errors.New("the database is damaged")
)

// damaged: whether an error means that the file itself is broken (SQLITE_CORRUPT, SQLITE_NOTADB) – not that the disk is
// full, busy or does not answer.
func damaged(err error) bool {
	var e *sqlite.Error
	return errors.Is(err, errDamaged) || errors.As(err, &e) && (e.Code()&0xff == 11 || e.Code()&0xff == 26)
}

func checkDB(db *sql.DB) error {
	var answer string
	if err := db.QueryRow(`PRAGMA quick_check(1)`).Scan(&answer); err != nil {
		return err
	}
	if answer != "ok" {
		return fmt.Errorf("%w: %s", errDamaged, strings.ReplaceAll(answer, "\n", " "))
	}
	return nil
}

func checkFile(path string) error {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return err
	}
	defer db.Close()
	return checkDB(db)
}

// openCheckedDB opens the database for the server (not for "argus user", which runs beside it).
func openCheckedDB(path string) (*sql.DB, error) {
	copied, fresh := path+".backup", path+".new"
	if !fileExists(path) && fileExists(fresh) { // the power went in the middle of the exchange below
		os.Rename(fresh, path)
	}
	var err error
	if fi, e := os.Stat(path); e == nil && fi.Size() == 0 && fileExists(copied) {
		err = errDamaged // empty although there is a copy: cut off
	} else if e == nil {
		err = checkFile(path) // before anything is written to it
	}
	if !damaged(err) {
		return openDB(path)
	}
	fi, e := os.Stat(copied)
	if e != nil {
		return nil, fmt.Errorf("%s is damaged, and there is no copy of it (%w)", path, err)
	}
	// the copy is made ready first: whatever happens here, the next start finds one of the two
	if e = copyFile(copied, fresh); e == nil {
		e = checkFile(fresh)
	}
	if e != nil {
		os.Remove(fresh)
		return nil, fmt.Errorf("%s is damaged (%w), and its copy cannot be used: %v", path, err, e)
	}
	old, _ := filepath.Glob(path + ".damaged-*") // only the newest is kept
	for _, p := range old {
		os.Remove(p)
	}
	aside := path + ".damaged-" + time.Now().UTC().Format("20060102-150405")
	for _, end := range []string{"-wal", "-shm", ""} {
		if e := os.Rename(path+end, aside+end); e != nil && !errors.Is(e, os.ErrNotExist) {
			return nil, e
		}
	}
	if e := os.Rename(fresh, path); e != nil {
		return nil, e
	}
	log.Printf("ERROR: the database was damaged – the copy from %s is used, what was saved later is missing", fi.ModTime().In(localTZ).Format("2006-01-02 15:04"))
	return openDB(path)
}

// copyDB writes the checked copy. It has a connection of its own, so nobody waits for it.
func copyDB(path string) error {
	db, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(5000)")
	if err != nil {
		return err
	}
	defer db.Close()
	if err := checkDB(db); err != nil {
		return err
	}
	tmp := path + ".backup.new"
	os.Remove(tmp)
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_RDWR, 0o600) // it holds the cameras' passwords; SQLite fills an empty file
	if err != nil {
		return err
	}
	defer f.Close()
	defer os.Remove(tmp)
	if _, err = db.Exec(`VACUUM INTO ?`, tmp); err == nil {
		if err = checkFile(tmp); err != nil {
			err = fmt.Errorf("the new copy: %v", err) // not the database itself
		}
	}
	if err == nil {
		err = f.Sync()
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp, path+".backup")
}

// keepDBCopy makes the copy a minute after the start if the last one is old, then once a day and after changes.
func (s *Server) keepDBCopy(ctx context.Context, path string) {
	wait := 24 * time.Hour
	if fi, err := os.Stat(path + ".backup"); err != nil {
		wait = time.Minute
	} else {
		wait = max(time.Minute, wait-time.Since(fi.ModTime()))
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		case <-copySoon:
			select { // several changes in a row give one copy
			case <-ctx.Done():
				return
			case <-time.After(time.Minute):
			}
			select {
			case <-copySoon:
			default:
			}
		}
		wait = 24 * time.Hour
		if err := copyDB(path); damaged(err) && fileExists(path+".backup") {
			log.Printf("ERROR: the database is damaged – ArgusSen restarts and uses its copy")
			os.Exit(1) // started again by run_server (models.sh) or by Docker; openCheckedDB does the rest
		} else if err != nil {
			log.Printf("ERROR: the copy of the database could not be made: %v", err)
			wait = time.Hour
		}
	}
}

// dbOK: the database can be written to, and its disk has a little room.
func (s *Server) dbOK() bool {
	free := freeGB(s.cfg.Data)
	return !dbWriteFailed.Load() && (free < 0 || free > 0.05)
}
