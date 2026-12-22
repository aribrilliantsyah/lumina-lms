// Package files handles uploads and serves /files and /private/files.
package files

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"

	"github.com/labstack/echo/v5"

	"lms/internal/actor"
	"lms/internal/compat"
	"lms/internal/document"
	"lms/internal/model"
	"lms/internal/perm"
	"lms/internal/store"
)

// MaxUpload is the per-file size limit.
const MaxUpload = 256 << 20

// AccessFn decides whether actor may read a private file record.
type AccessFn func(ctx context.Context, a actor.Actor, file document.Doc) bool

// Files is the file service.
type Files struct {
	M   *model.Model
	Dir string   // root data dir; public files in Dir/public/files, private in Dir/private/files
	S3  *S3Store // optional S3 backend; nil uses local disk only

	mu     sync.RWMutex
	access []AccessFn
}

// New returns a file service rooted at dir.
func New(m *model.Model, dir string) *Files {
	_ = os.MkdirAll(filepath.Join(dir, "public", "files"), 0o755)
	_ = os.MkdirAll(filepath.Join(dir, "private", "files"), 0o755)
	return &Files{M: m, Dir: dir}
}

// RegisterAccess adds a rule granting read access to a private file (OR-ed).
func (f *Files) RegisterAccess(fn AccessFn) {
	f.mu.Lock()
	f.access = append(f.access, fn)
	f.mu.Unlock()
}

// PathFor returns the disk path of a file URL ("" if not a local file URL).
func (f *Files) PathFor(fileURL string) string {
	u := strings.SplitN(fileURL, "?", 2)[0]
	switch {
	case strings.HasPrefix(u, "/private/files/"):
		return f.safeJoin(filepath.Join(f.Dir, "private", "files"), strings.TrimPrefix(u, "/private/files/"))
	case strings.HasPrefix(u, "/files/"):
		return f.safeJoin(filepath.Join(f.Dir, "public", "files"), strings.TrimPrefix(u, "/files/"))
	}
	return ""
}

// s3KeyFor maps a /files/... or /private/files/... URL to its S3 object key.
func s3KeyFor(fileURL string) (string, string) {
	u := strings.SplitN(fileURL, "?", 2)[0]
	switch {
	case strings.HasPrefix(u, "/files/"):
		rel := strings.TrimPrefix(u, "/files/")
		return "lms/public/" + strings.TrimLeft(path.Clean("/"+rel), "/"), filepath.Ext(rel)
	case strings.HasPrefix(u, "/private/files/"):
		rel := strings.TrimPrefix(u, "/private/files/")
		return "lms/private/" + strings.TrimLeft(path.Clean("/"+rel), "/"), filepath.Ext(rel)
	}
	return "", ""
}

// ReadBytes reads a local or S3-backed file URL and returns its bytes and MIME content-type.
func (f *Files) ReadBytes(ctx context.Context, fileURL string) ([]byte, string, error) {
	p := f.PathFor(fileURL)
	if p == "" {
		return nil, "", os.ErrNotExist
	}
	ext := filepath.Ext(strings.SplitN(fileURL, "?", 2)[0])
	if data, err := os.ReadFile(p); err == nil {
		ct := mime.TypeByExtension(ext)
		if ct == "" {
			ct = http.DetectContentType(data)
		}
		return data, ct, nil
	}
	if f.S3 != nil {
		if key, keyExt := s3KeyFor(fileURL); key != "" {
			body, ct, err := f.S3.Get(ctx, key)
			if err != nil {
				return nil, "", err
			}
			defer body.Close()
			data, err := io.ReadAll(io.LimitReader(body, MaxUpload+1))
			if err != nil {
				return nil, "", err
			}
			if ct == "" {
				ct = mime.TypeByExtension(keyExt)
			}
			if ct == "" {
				ct = http.DetectContentType(data)
			}
			return data, ct, nil
		}
	}
	return nil, "", os.ErrNotExist
}

func (f *Files) safeJoin(root, rel string) string {
	clean := path.Clean("/" + rel)
	p := filepath.Join(root, filepath.FromSlash(clean))
	if !strings.HasPrefix(p, root+string(filepath.Separator)) {
		return ""
	}
	return p
}

var unsafeName = strings.NewReplacer("/", "_", "\\", "_", "\x00", "", "..", "_")

func uniqueName(dir, name string) string {
	name = strings.TrimSpace(unsafeName.Replace(name))
	if name == "" || name == "." {
		name = "file"
	}
	ext := filepath.Ext(name)
	base := strings.TrimSuffix(name, ext)
	cand := name
	for i := 0; ; i++ {
		if _, err := os.Stat(filepath.Join(dir, cand)); os.IsNotExist(err) {
			return cand
		}
		cand = fmt.Sprintf("%s%s%s", base, store.RandomHash(6), ext)
		if i > 20 {
			return store.RandomHash(10) + ext
		}
	}
}

// Save writes content and creates a File record. When S3 is configured, objects
// are stored in S3 under lms/public/ or lms/private/ while keeping /files/ and
// /private/files/ URLs so permissions and XSS headers stay consistent.
func (f *Files) Save(ctx context.Context, fileName string, r io.Reader, private bool, attach document.Doc) (document.Doc, error) {
	dir := filepath.Join(f.Dir, "public", "files")
	prefix := "/files/"
	s3Prefix := "lms/public/"
	if private {
		dir = filepath.Join(f.Dir, "private", "files")
		prefix = "/private/files/"
		s3Prefix = "lms/private/"
	}

	tmp, err := os.CreateTemp(dir, ".upload-*")
	if err != nil {
		return nil, err
	}
	h := md5.New()
	n, err := io.Copy(io.MultiWriter(tmp, h), io.LimitReader(r, MaxUpload+1))
	if err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
		return nil, err
	}
	if n > MaxUpload {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
		return nil, compat.Validation("File too large")
	}

	var name string
	if f.S3 != nil {
		safeBase := strings.TrimSpace(unsafeName.Replace(fileName))
		if safeBase == "" || safeBase == "." {
			safeBase = "file"
		}
		ext := filepath.Ext(safeBase)
		base := strings.TrimSuffix(safeBase, ext)
		name = fmt.Sprintf("%s_%s%s", base, store.RandomHash(8), ext)
		if _, err := tmp.Seek(0, io.SeekStart); err != nil {
			_ = tmp.Close()
			_ = os.Remove(tmp.Name())
			return nil, err
		}
		ct := mime.TypeByExtension(ext)
		if err := f.S3.Put(ctx, s3Prefix+name, tmp, n, ct); err != nil {
			_ = tmp.Close()
			_ = os.Remove(tmp.Name())
			return nil, err
		}
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
	} else {
		_ = tmp.Close()
		name = uniqueName(dir, fileName)
		if err := os.Rename(tmp.Name(), filepath.Join(dir, name)); err != nil {
			_ = os.Remove(tmp.Name())
			return nil, err
		}
	}

	doc := document.Doc{
		"doctype":      "File",
		"file_name":    fileName,
		"file_url":     prefix + name,
		"is_private":   boolInt(private),
		"file_size":    n,
		"content_hash": hex.EncodeToString(h.Sum(nil)),
		"folder":       "Home/Attachments",
	}
	for _, k := range []string{"attached_to_doctype", "attached_to_name", "attached_to_field"} {
		if v := attach.Str(k); v != "" {
			doc[k] = v
		}
	}
	out, err := f.M.Insert(model.Sudo(ctx), doc)
	if err != nil {
		if f.S3 == nil {
			_ = os.Remove(filepath.Join(dir, name))
		}
		return nil, err
	}
	return out, nil
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// Register adds upload_file.
func (f *Files) Register(r *compat.Registry) {
	r.Register(compat.Method{Name: "upload_file", Methods: []string{http.MethodPost}, Handler: f.upload})
}

func (f *Files) upload(c *echo.Context, a compat.Args) (any, error) {
	ctx := c.Request().Context()
	ac := actor.From(ctx)
	attach := document.Doc{
		"attached_to_doctype": a.String("doctype"),
		"attached_to_name":    a.String("docname"),
		"attached_to_field":   a.String("fieldname"),
	}
	if dt := attach.Str("attached_to_doctype"); dt != "" {
		if _, err := f.M.Store.Meta(dt); err != nil {
			return nil, err
		}
		if dn := attach.Str("attached_to_name"); dn != "" {
			d, err := f.M.Store.Get(ctx, f.M.DB(ctx), dt, dn)
			if err != nil {
				return nil, err
			}
			if !f.M.Perm.Can(ctx, ac, dt, perm.Write, d) {
				return nil, compat.Permission("Not permitted to attach to %s %s", dt, dn)
			}
		}
	}
	private := a.Bool("is_private")
	fh, err := c.FormFile("file")
	if err != nil {
		if url := a.String("file_url"); url != "" {
			out, err := f.M.Insert(model.Sudo(ctx), document.Doc{"doctype": "File", "file_url": url, "file_name": a.String("file_name"), "is_private": boolInt(private)})
			return out, err
		}
		return nil, compat.Validation("No file attached")
	}
	if fh.Size > MaxUpload {
		return nil, compat.Validation("File too large")
	}
	src, err := fh.Open()
	if err != nil {
		return nil, err
	}
	defer src.Close()
	name := a.String("file_name")
	if name == "" {
		name = fh.Filename
	}
	out, err := f.Save(ctx, filepath.Base(name), src, private, attach)
	if err != nil {
		return nil, err
	}
	return out, nil
}

// CanRead reports whether actor may download a private file URL.
func (f *Files) CanRead(ctx context.Context, a actor.Actor, fileURL string) bool {
	if a.IsAdmin() {
		return true
	}
	rows, err := f.M.Store.List(ctx, f.M.DB(ctx), store.ListQuery{Doctype: "File", Fields: []string{"*"},
		Filters: store.Eq(map[string]any{"file_url": fileURL})})
	if err != nil || len(rows) == 0 {
		return false
	}
	f.mu.RLock()
	rules := append([]AccessFn{}, f.access...)
	f.mu.RUnlock()
	for _, file := range rows {
		if !a.IsGuest() && file.Str("owner") == a.User {
			return true
		}
		if a.HasAnyRole("System Manager", "Moderator") {
			return true
		}
		for _, fn := range rules {
			if fn(ctx, a, file) {
				return true
			}
		}
	}
	return false
}

// Mount registers static file routes.
func (f *Files) Mount(e *echo.Echo) {
	e.GET("/files/*", func(c *echo.Context) error {
		u := c.Request().URL.Path
		p := f.PathFor(u)
		if p == "" {
			return c.NoContent(http.StatusNotFound)
		}
		if f.S3 != nil {
			rel := strings.TrimPrefix(strings.SplitN(u, "?", 2)[0], "/files/")
			if served, err := f.serveS3(c, "lms/public/"+strings.TrimLeft(path.Clean("/"+rel), "/"), filepath.Ext(rel)); served {
				return err
			}
		}
		return serveFile(c, p)
	})
	e.GET("/private/files/*", func(c *echo.Context) error {
		u := c.Request().URL.Path
		p := f.PathFor(u)
		if p == "" {
			return c.NoContent(http.StatusNotFound)
		}
		ctx := c.Request().Context()
		if !f.CanRead(ctx, actor.From(ctx), u) {
			return c.NoContent(http.StatusForbidden)
		}
		c.Response().Header().Set("Cache-Control", "private, no-store")
		if f.S3 != nil {
			rel := strings.TrimPrefix(strings.SplitN(u, "?", 2)[0], "/private/files/")
			if served, err := f.serveS3(c, "lms/private/"+strings.TrimLeft(path.Clean("/"+rel), "/"), filepath.Ext(rel)); served {
				return err
			}
		}
		return serveFile(c, p)
	})
}

func (f *Files) serveS3(c *echo.Context, key, ext string) (bool, error) {
	body, ct, err := f.S3.Get(c.Request().Context(), key)
	if err != nil {
		return false, nil
	}
	defer body.Close()
	if ct == "" {
		ct = mime.TypeByExtension(ext)
	}
	if ct == "" || strings.HasPrefix(ct, "text/html") || strings.Contains(ct, "svg") || strings.Contains(ct, "javascript") {
		c.Response().Header().Set("Content-Disposition", "attachment")
	}
	if ct != "" {
		c.Response().Header().Set("Content-Type", ct)
	}
	c.Response().Header().Set("X-Content-Type-Options", "nosniff")
	c.Response().WriteHeader(http.StatusOK)
	_, err = io.Copy(c.Response(), body)
	return true, err
}

func serveFile(c *echo.Context, p string) error {
	st, err := os.Stat(p)
	if err != nil || st.IsDir() {
		return c.NoContent(http.StatusNotFound)
	}
	ct := mime.TypeByExtension(filepath.Ext(p))
	if ct == "" || strings.HasPrefix(ct, "text/html") || strings.Contains(ct, "svg") || strings.Contains(ct, "javascript") {
		// avoid stored XSS from uploaded html/svg
		c.Response().Header().Set("Content-Disposition", "attachment")
	}
	c.Response().Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeFile(c.Response(), c.Request(), p)
	return nil
}
