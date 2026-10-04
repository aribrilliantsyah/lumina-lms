package logging

import (
	"compress/gzip"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"sync"
	"time"
)

// Rotator is an io.Writer over <dir>/<name>.log. At the first write of a new
// day the current file is renamed to <name>-YYYY-MM-DD.log (the day it holds)
// and a fresh one is opened. Daily files older than archiveAfter are gzipped
// into <dir>/archive/YYYY-MM/ and removed; archives older than keepArchive are
// deleted.
//
//	logs/
//	  lumina.log                     today, being written
//	  lumina-2026-10-03.log          recent days, plain text, easy to grep
//	  archive/2026-08/lumina-2026-08-14.log.gz   older than a month
type Rotator struct {
	mu           sync.Mutex
	dir, name    string
	archiveAfter time.Duration
	keepArchive  time.Duration
	f            *os.File
	day          string // YYYY-MM-DD of the open file
	now          func() time.Time
	archiving    sync.WaitGroup
}

// NewRotator opens (creating) the log directory and current file.
func NewRotator(dir, name string, archiveAfter, keepArchive time.Duration) (*Rotator, error) {
	if archiveAfter <= 0 {
		archiveAfter = 30 * 24 * time.Hour
	}
	r := &Rotator{dir: dir, name: name, archiveAfter: archiveAfter, keepArchive: keepArchive, now: time.Now}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, fmt.Errorf("log dir: %w", err)
	}
	if err := r.open(); err != nil {
		return nil, err
	}
	r.archiveAsync()
	return r, nil
}

func (r *Rotator) current() string { return filepath.Join(r.dir, r.name+".log") }

// open opens the current file. A file left over from an earlier day (the
// server was down at midnight) is rotated first.
func (r *Rotator) open() error {
	today := r.now().Format("2006-01-02")
	if st, err := os.Stat(r.current()); err == nil && st.Size() > 0 {
		if d := st.ModTime().Format("2006-01-02"); d != today {
			_ = os.Rename(r.current(), r.dated(d))
		}
	}
	f, err := os.OpenFile(r.current(), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o640)
	if err != nil {
		return fmt.Errorf("log file: %w", err)
	}
	r.f, r.day = f, today
	return nil
}

func (r *Rotator) dated(day string) string {
	p := filepath.Join(r.dir, r.name+"-"+day+".log")
	// Two rotations on one day (a restart after a manual rename): don't overwrite.
	for i := 1; ; i++ {
		if _, err := os.Stat(p); os.IsNotExist(err) {
			return p
		}
		p = filepath.Join(r.dir, fmt.Sprintf("%s-%s.%d.log", r.name, day, i))
	}
}

func (r *Rotator) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.f == nil {
		return 0, os.ErrClosed
	}
	if today := r.now().Format("2006-01-02"); today != r.day {
		if err := r.rotate(); err != nil {
			fmt.Fprintln(os.Stderr, "log rotate:", err)
		}
	}
	return r.f.Write(p)
}

// Rotate closes the current file under its date and opens a new one.
func (r *Rotator) Rotate() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.rotate()
}

func (r *Rotator) rotate() error {
	old := r.day
	if err := r.f.Close(); err != nil {
		return err
	}
	if err := os.Rename(r.current(), r.dated(old)); err != nil && !os.IsNotExist(err) {
		return err
	}
	if err := r.open(); err != nil {
		return err
	}
	r.archiveAsync()
	return nil
}

// Close flushes and closes the file, waiting for a running archive pass.
func (r *Rotator) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.archiving.Wait()
	if r.f == nil {
		return nil
	}
	err := r.f.Close()
	r.f = nil
	return err
}

var datedRe = regexp.MustCompile(`^(.+)-(\d{4}-\d{2}-\d{2})(\.\d+)?\.log$`)

func (r *Rotator) archiveAsync() {
	r.archiving.Add(1)
	go func() {
		defer r.archiving.Done()
		if err := r.Archive(); err != nil {
			slog.Warn("log archive failed", "dir", r.dir, "err", err)
		}
	}()
}

// Archive gzips daily files older than archiveAfter into archive/YYYY-MM/ and
// prunes archives past keepArchive. Safe to call any time.
func (r *Rotator) Archive() error {
	now := r.now()
	ents, err := os.ReadDir(r.dir)
	if err != nil {
		return err
	}
	for _, e := range ents {
		m := datedRe.FindStringSubmatch(e.Name())
		if e.IsDir() || m == nil || m[1] != r.name {
			continue
		}
		day, err := time.ParseInLocation("2006-01-02", m[2], now.Location())
		if err != nil || now.Sub(day) < r.archiveAfter {
			continue
		}
		dst := filepath.Join(r.dir, "archive", day.Format("2006-01"))
		if err := os.MkdirAll(dst, 0o750); err != nil {
			return err
		}
		if err := gzipFile(filepath.Join(r.dir, e.Name()), filepath.Join(dst, e.Name()+".gz")); err != nil {
			return err
		}
	}
	if r.keepArchive > 0 {
		r.pruneArchive(now)
	}
	return nil
}

func (r *Rotator) pruneArchive(now time.Time) {
	root := filepath.Join(r.dir, "archive")
	months, _ := os.ReadDir(root)
	sort.Slice(months, func(i, j int) bool { return months[i].Name() < months[j].Name() })
	for _, m := range months {
		t, err := time.ParseInLocation("2006-01", m.Name(), now.Location())
		if err != nil || !m.IsDir() {
			continue
		}
		// The whole month must be past the retention window.
		if now.Sub(t.AddDate(0, 1, 0)) > r.keepArchive {
			_ = os.RemoveAll(filepath.Join(root, m.Name()))
		}
	}
}

func gzipFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dst + ".tmp"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o640)
	if err != nil {
		return err
	}
	zw := gzip.NewWriter(out)
	zw.Name = filepath.Base(src)
	if _, err := io.Copy(zw, in); err != nil {
		out.Close()
		os.Remove(tmp)
		return err
	}
	if err := zw.Close(); err != nil {
		out.Close()
		os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, dst); err != nil {
		return err
	}
	return os.Remove(src)
}
