package lesson

import (
	"archive/zip"
	"context"
	"encoding/xml"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/labstack/echo/v5"

	"lms/internal/actor"
	"lms/internal/compat"
	"lms/internal/files"
	"lms/internal/platform"
	"lms/internal/store"
)

// Archive limits (course_import_export.py).
const (
	maxArchiveBytes     = 1024 * 1024 * 1024
	maxArchiveMembers   = 10_000
	maxCompressionRatio = 100
	minRatioCheckBytes  = 1024 * 1024
)

// scormRoots are tried in order: private (gated, current) then public (legacy).
var scormRoots = []string{"private", "public"}

// scormStore owns SCORM packages under <site>/{private,public}/scorm.
type scormStore struct {
	site  string // the site dir: files.Files.Dir
	files *files.Files
}

func invalidName() error { return compat.Validation("Invalid course or chapter name") }

func realpath(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	// Resolve the longest existing prefix, like os.path.realpath.
	dir, base := filepath.Split(filepath.Clean(p))
	if dir == "" || dir == p {
		return filepath.Clean(p)
	}
	return filepath.Join(realpath(filepath.Clean(dir)), base)
}

func within(p, root string) bool { return strings.HasPrefix(p, root+string(os.PathSeparator)) }

// extractPath ports api._scorm_extract_path.
func (s *scormStore) extractPath(course, title string) (string, error) {
	scormRoot := realpath(filepath.Join(s.site, "private", "scorm"))
	courseRoot := realpath(filepath.Join(s.site, "private", "scorm", course))
	if !within(courseRoot, scormRoot) {
		return "", invalidName()
	}
	segments := strings.Split(title, "/")
	for _, seg := range segments {
		if seg == "" || seg == "." || seg == ".." {
			return "", invalidName()
		}
	}
	p := realpath(filepath.Join(courseRoot, strings.Join(segments, "-")))
	if !within(p, courseRoot) {
		return "", invalidName()
	}
	return p, nil
}

// scormURL ports api._scorm_url: disk path → "/scorm/<course>/<dir>/...".
func (s *scormStore) scormURL(abs string) any {
	if abs == "" {
		return nil
	}
	rel, err := filepath.Rel(realpath(filepath.Join(s.site, "private")), abs)
	if err != nil {
		return nil
	}
	return "/" + filepath.ToSlash(rel)
}

func validateArchive(zr *zip.Reader) error {
	if len(zr.File) > maxArchiveMembers {
		return compat.Validation("The archive has more than %d files", maxArchiveMembers)
	}
	var total uint64
	for _, f := range zr.File {
		total += f.UncompressedSize64
	}
	if total > maxArchiveBytes {
		return compat.Validation("The archive expands to more than %d MB", maxArchiveBytes/1048576)
	}
	for _, f := range zr.File {
		if f.UncompressedSize64 > max(minRatioCheckBytes, maxCompressionRatio*f.CompressedSize64) {
			return compat.Validation("%s in the archive is compressed too heavily to extract safely", f.Name)
		}
	}
	return nil
}

// extract ports api.extract_package: unpack zipPath into the chapter's dir via a
// temporary sibling, swapped in only once every check passed.
func (s *scormStore) extract(course, key, zipPath string) (string, error) {
	dest, err := s.extractPath(course, key)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return "", err
	}
	tmp := dest + ".tmp-" + store.RandomHash(8)
	if err := unzipInto(zipPath, tmp); err != nil {
		_ = os.RemoveAll(tmp)
		return "", err
	}
	if _, err := launchFile(tmp); err != nil {
		_ = os.RemoveAll(tmp)
		return "", err
	}
	if err := os.RemoveAll(dest); err != nil {
		_ = os.RemoveAll(tmp)
		return "", err
	}
	if err := os.Rename(tmp, dest); err != nil {
		_ = os.RemoveAll(tmp)
		return "", err
	}
	return dest, nil
}

func unzipInto(zipPath, dir string) error {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return compat.Validation("Invalid SCORM package: %s", err.Error())
	}
	defer zr.Close()
	if err := validateArchive(&zr.Reader); err != nil {
		return err
	}
	root := filepath.Clean(dir)
	for _, f := range zr.File {
		target := filepath.Join(root, f.Name)
		if f.Mode()&fs.ModeSymlink != 0 || filepath.IsAbs(f.Name) || (target != root && !within(target, root)) {
			return compat.Validation("Invalid file path in package")
		}
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return err
	}
	for _, f := range zr.File {
		target := filepath.Join(root, f.Name)
		if f.FileInfo().IsDir() || strings.HasSuffix(f.Name, "/") {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
			continue
		}
		if err := writeMember(f, target); err != nil {
			return err
		}
	}
	return nil
}

func writeMember(f *zip.File, target string) error {
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	rc, err := f.Open()
	if err != nil {
		return err
	}
	defer rc.Close()
	out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, io.LimitReader(rc, int64(f.UncompressedSize64)))
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	return err
}

// manifestFile ports api.get_manifest_file (first imsmanifest.xml in walk order).
func manifestFile(dir string) string {
	found := ""
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || found != "" {
			return fs.SkipDir
		}
		if !d.IsDir() && d.Name() == "imsmanifest.xml" {
			found = p
			return fs.SkipAll
		}
		return nil
	})
	return found
}

// launchFile ports api.get_launch_file. Go's XML decoder never resolves DTD
// entities, so external entities and entity amplification fail the parse.
func launchFile(dir string) (string, error) {
	mf := manifestFile(dir)
	if mf == "" {
		return "", nil
	}
	data, err := os.ReadFile(mf)
	if err != nil {
		return "", err
	}
	dec := xml.NewDecoder(strings.NewReader(string(data)))
	href := ""
	for href == "" {
		tok, err := dec.RawToken()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", compat.Validation("Invalid SCORM manifest: %s", err.Error())
		}
		el, ok := tok.(xml.StartElement)
		if !ok || el.Name.Local != "resource" {
			continue
		}
		var scormType, h string
		for _, at := range el.Attr {
			if at.Name.Space == "adlcp" && (at.Name.Local == "scormtype" || at.Name.Local == "scormType") && scormType == "" {
				scormType = at.Value
			}
			if at.Name.Space == "" && at.Name.Local == "href" {
				h = at.Value
			}
		}
		if scormType == "sco" {
			href = h
			if href == "" {
				break
			}
		}
	}
	if href == "" {
		return "", nil
	}
	if filepath.IsAbs(href) {
		return href, nil
	}
	return filepath.Join(filepath.Dir(mf), href), nil
}

// packageDir ports api._scorm_package_dir.
func (s *scormStore) packageDir(root, course, stored string) string {
	var segs []string
	for _, seg := range strings.Split(strings.Trim(stored, "/"), "/") {
		if seg != "" && seg != "." {
			segs = append(segs, seg)
		}
	}
	if len(segs) != 3 || segs[0] != "scorm" || segs[1] != course {
		return ""
	}
	courseRoot := filepath.Join(realpath(filepath.Join(s.site, root, "scorm")), course)
	dir := realpath(filepath.Join(courseRoot, segs[2]))
	if filepath.Dir(dir) != courseRoot {
		return ""
	}
	return dir
}

// deletePackage ports api.delete_scorm_package.
func (s *scormStore) deletePackage(ctx context.Context, q store.DB, chapter string) error {
	row, err := queryMap(ctx, q, `SELECT course, scorm_package_path FROM course_chapter WHERE name = $1`, chapter)
	if err != nil || row == nil || row.Str("scorm_package_path") == "" {
		return err
	}
	course := row.Str("course")
	dirs := map[string]string{}
	any := false
	for _, r := range scormRoots {
		dirs[r] = s.packageDir(r, course, row.Str("scorm_package_path"))
		any = any || dirs[r] != ""
	}
	if !any {
		return nil
	}
	siblings, err := pluck(ctx, q, `SELECT scorm_package_path FROM course_chapter WHERE course = $1 AND name != $2`, course, chapter)
	if err != nil {
		return err
	}
	for _, sib := range siblings {
		if sib == "" {
			continue
		}
		for r, d := range dirs {
			if d != "" && d == s.packageDir(r, course, sib) {
				return nil
			}
		}
	}
	for _, d := range dirs {
		if st, err := os.Stat(d); d != "" && err == nil && st.IsDir() {
			if err := os.RemoveAll(d); err != nil {
				return err
			}
		}
	}
	return nil
}

// isSafePath ports SCORMRenderer._is_safe_path.
func (s *scormStore) isSafePath(p string) bool {
	resolved := realpath(p)
	for _, base := range scormRoots {
		root := realpath(filepath.Join(s.site, base, "scorm"))
		if resolved == root || within(resolved, root) {
			return true
		}
	}
	return false
}

var errScormDenied = errors.New("scorm access denied")

// checkPermission ports SCORMRenderer._check_permission.
func (s *scormStore) checkPermission(ctx context.Context, p *platform.Platform, path, user string) error {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) < 3 || parts[0] != "scorm" {
		return errScormDenied
	}
	course, _ := url.PathUnescape(parts[1])
	dir, _ := url.PathUnescape(parts[2])
	q := p.Model.DB(ctx)
	// Packages are extracted under the chapter's docname (upsert_chapter); legacy
	// ones under its title, which is what the Python renderer looked up.
	chapter := scalar(ctx, q, `SELECT name FROM course_chapter WHERE course = $1 AND is_scorm_package = 1
		AND (scorm_package_path = $2 OR title = $3) ORDER BY (scorm_package_path = $2) DESC LIMIT 1`,
		course, "/scorm/"+course+"/"+dir, dir)
	if chapter == "" {
		return errScormDenied
	}
	canAccess, locked := resolveScormAccess(ctx, p, course, scormLesson(ctx, q, chapter), user)
	if !canAccess || locked {
		slog.Warn("SCORM resource access denied", "user", user, "path", path)
		return errScormDenied
	}
	return nil
}

// resolve ports SCORMRenderer._render_from_root: the file to serve, "" when absent.
func (s *scormStore) resolve(base, path string) (string, error) {
	p := filepath.Join(s.site, base, filepath.FromSlash(strings.TrimLeft(path, "/")))
	if !s.isSafePath(p) {
		return "", errScormDenied
	}
	if filepath.Ext(p) == "" {
		p += ".html"
	}
	if st, err := os.Stat(p); err == nil && !st.IsDir() {
		return p, nil
	}
	p = strings.Replace(p, ".html", "", 1)
	st, err := os.Stat(p)
	if err == nil && st.IsDir() {
		idx := filepath.Join(p, "index.html")
		if _, err := os.Stat(idx); err == nil {
			return idx, nil
		}
		return "", nil
	}
	if err == nil {
		return "", nil
	}
	parts := strings.Split(path, "/")
	if len(parts) > 3 {
		parts = parts[:3]
	}
	folder := realpath(filepath.Join(s.site, base, filepath.FromSlash(strings.Join(parts, "/"))))
	if !s.isSafePath(folder) {
		return "", errScormDenied
	}
	want := filepath.Base(p)
	found := ""
	_ = filepath.WalkDir(folder, func(fp string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if !d.IsDir() && d.Name() == want {
			found = fp
			return fs.SkipAll
		}
		return nil
	})
	if found != "" && s.isSafePath(found) {
		return found, nil
	}
	return "", nil
}

func (s *scormStore) serve(p *platform.Platform) echo.HandlerFunc {
	return func(c *echo.Context) error {
		ctx := c.Request().Context()
		path := strings.TrimPrefix(c.Request().URL.Path, "/")
		user := actor.From(ctx).User
		if user == "" {
			user = "Guest"
		}
		if err := s.checkPermission(ctx, p, path, user); err != nil {
			return c.String(http.StatusForbidden, "Not Permitted")
		}
		for _, base := range scormRoots {
			fp, err := s.resolve(base, path)
			if err != nil {
				return c.String(http.StatusForbidden, "Not Permitted")
			}
			if fp != "" {
				return serveScormFile(c, fp)
			}
		}
		return c.NoContent(http.StatusNotFound)
	}
}

// serveScormFile streams fp (http.ServeFile would redirect */index.html requests).
func serveScormFile(c *echo.Context, fp string) error {
	f, err := os.Open(fp)
	if err != nil {
		return c.NoContent(http.StatusNotFound)
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	if ct := mime.TypeByExtension(filepath.Ext(fp)); ct != "" {
		c.Response().Header().Set("Content-Type", ct)
	}
	http.ServeContent(c.Response(), c.Request(), st.Name(), st.ModTime(), f)
	return nil
}
