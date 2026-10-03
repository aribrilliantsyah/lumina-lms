package course

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"log/slog"
	"os"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/labstack/echo/v5"

	"lms/internal/actor"
	"lms/internal/compat"
	"lms/internal/document"
	"lms/internal/domain/access"
	"lms/internal/domain/common"
	"lms/internal/files"
	"lms/internal/model"
	"lms/internal/platform"
	"lms/internal/schema"
	"lms/internal/store"
)

// allowedAssetExtensions is what a course legitimately embeds. Active-document
// types would be served inline from /files/ (stored XSS); SVG carries script.
var allowedAssetExtensions = map[string]bool{
	".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true, ".avif": true, ".bmp": true,
	".mp4": true, ".webm": true, ".ogg": true, ".mp3": true, ".wav": true, ".m4a": true, ".pdf": true,
}

// Archive bounds (vars so tests can lower them, as the Python tests patch them).
var (
	maxImportedAssetBytes int64 = 200 * 1024 * 1024
	maxArchiveBytes       int64 = 1024 * 1024 * 1024
	maxArchiveMembers           = 10_000
	maxCompressionRatio   int64 = 100
	minRatioCheckBytes    int64 = 1024 * 1024
	maxArchiveJSONBytes   int64 = 10 * 1024 * 1024
)

// assetMemberRoots maps archive root -> is_private, mirroring the cited URL.
var assetMemberRoots = []struct {
	root    string
	private int
}{{"assets/files/", 0}, {"assets/private/files/", 1}}

var assessmentMap = map[string]string{"quiz": "LMS Quiz", "assignment": "LMS Assignment", "program": "LMS Programming Exercise"}

func registerImportExport(p *platform.Platform, f *files.Files) {
	p.Methods.Register(compat.Method{Name: "lms.lms.api.export_course_as_zip", Raw: true, Handler: func(c *echo.Context, a compat.Args) (any, error) {
		ctx := common.Ctx(c)
		name := a.String("course_name")
		if !access.CanModifyCourse(ctx, db(ctx, p), name, actor.From(ctx).User) {
			return nil, compat.Permission("You do not have permission to export this course.")
		}
		data, filename, err := exportCourseZip(ctx, p, f, name)
		if err != nil {
			return nil, compat.Validation("Could not create the course ZIP file. Please try again later. Error: %s", err.Error())
		}
		c.Response().Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, sanitizeString(filename, true)))
		return nil, c.Blob(200, "application/zip", data)
	}})
	p.Methods.Add("lms.lms.api.import_course_from_zip", func(c *echo.Context, a compat.Args) (any, error) {
		ctx := common.Ctx(c)
		if err := common.OnlyFor(actor.From(ctx), "Moderator", "Course Creator"); err != nil {
			return nil, err
		}
		return importCourseZip(ctx, p, f, a.String("zip_file_path"))
	})
}

// ---------- shared helpers ----------

var (
	sanitizeInvalidSpaces = regexp.MustCompile(`[^a-zA-Z0-9\s\-\.]`)
	sanitizeValidSpaces   = regexp.MustCompile(`^[a-zA-Z0-9\s\-\.]+$`)
	assetUnsafe           = regexp.MustCompile(`[/\\%?#]`)
	emailRe               = regexp.MustCompile(`^[^@\s]+@[^@\s]+\.[^@\s]+$`)
)

// sanitizeString ports course_import_export.sanitize_string with its defaults.
func sanitizeString(v string, allowSpaces bool) string {
	if v == "" {
		return v
	}
	v = strings.TrimSpace(v)
	v = html.EscapeString(v)
	if allowSpaces {
		if !sanitizeValidSpaces.MatchString(v) {
			v = sanitizeInvalidSpaces.ReplaceAllString(v, "")
		}
		return v
	}
	return regexp.MustCompile(`[^a-zA-Z0-9_\-\.]`).ReplaceAllString(v, "")
}

func truncate(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

func baseName(p string) string { return p[strings.LastIndex(p, "/")+1:] }

// assetFileURL is where the site serves an asset: the URL the content cites.
func assetFileURL(name string, private int) string {
	safe := assetUnsafe.ReplaceAllString(name, "_")
	if private == 1 {
		return "/private/files/" + safe
	}
	return "/files/" + safe
}

// assetMemberPath is where the archive stores an asset, under the root that records its privacy.
func assetMemberPath(asset string) string {
	root := "assets/files/"
	if strings.HasPrefix(asset, "/private/") {
		root = "assets/private/files/"
	}
	return root + sanitizeString(baseName(asset), true)
}

// isSafeZipMember reports whether an archive member name may be reduced to a file name.
func isSafeZipMember(name string) bool {
	if name == "" || strings.HasPrefix(name, "/") || strings.Contains(name, `\`) {
		return false
	}
	parts := strings.Split(name, "/")
	for _, d := range parts[:len(parts)-1] {
		if d == "" || d == "." || d == ".." {
			return false
		}
	}
	b := parts[len(parts)-1]
	return b != "" && b != "." && b != ".."
}

// ---------- export ----------

func exportCourseZip(ctx context.Context, p *platform.Platform, f *files.Files, name string) ([]byte, string, error) {
	q := db(ctx, p)
	course, err := p.Store.Get(ctx, q, "LMS Course", name)
	if err != nil {
		return nil, "", err
	}
	course["doctype"] = "LMS Course"
	var chapters []document.Doc
	for _, row := range course.Children("chapters") {
		ch, err := p.Store.Get(ctx, q, "Course Chapter", row.Str("chapter"))
		if err != nil {
			return nil, "", err
		}
		ch["doctype"] = "Course Chapter"
		chapters = append(chapters, ch)
	}
	lessonNames, err := pluck(ctx, q, `SELECT name FROM course_lesson WHERE course = $1 ORDER BY creation`, name)
	if err != nil {
		return nil, "", err
	}
	var lessons []document.Doc
	for _, l := range lessonNames {
		d, err := p.Store.Get(ctx, q, "Course Lesson", l)
		if err != nil {
			return nil, "", err
		}
		d["doctype"] = "Course Lesson"
		lessons = append(lessons, d)
	}
	var instructors []document.Doc
	for _, row := range course.Children("instructors") {
		u, _ := queryMap(ctx, q, `SELECT name, full_name, first_name, last_name, email, user_image FROM "user" WHERE name = $1`, row.Str("instructor"))
		if u != nil {
			instructors = append(instructors, u)
		}
	}
	var evaluator document.Doc
	if ev := course.Str("evaluator"); ev != "" {
		if d, err := p.Store.Get(ctx, q, "Course Evaluator", ev); err == nil {
			d["doctype"] = "Course Evaluator"
			evaluator = d
		}
	}
	assets := []string{}
	if img := course.Str("image"); img != "" {
		assets = append(assets, img)
	}
	var assessments, questions, testCases []document.Doc
	for _, l := range lessons {
		for _, b := range editorJSBlocks(l.Str("content")) {
			data, _ := b["data"].(map[string]any)
			typ, _ := b["type"].(string)
			if typ == "upload" {
				if u, _ := data["file_url"].(string); u != "" {
					assets = append(assets, u)
				}
				continue
			}
			doctype, ok := assessmentMap[typ]
			if !ok {
				continue
			}
			field := typ
			if typ == "program" {
				field = "exercise"
			}
			an, _ := data[field].(string)
			doc, err := p.Store.Get(ctx, q, doctype, an)
			if err != nil {
				continue
			}
			doc["doctype"] = doctype
			assessments = append(assessments, doc)
			switch doctype {
			case "LMS Quiz":
				for _, qq := range doc.Children("questions") {
					if qd, err := p.Store.Get(ctx, q, "LMS Question", qq.Str("question")); err == nil {
						qd["doctype"] = "LMS Question"
						questions = append(questions, qd)
					}
				}
			case "LMS Programming Exercise":
				for _, tc := range doc.Children("test_cases") {
					tc["doctype"] = "LMS Test Case"
					testCases = append(testCases, tc)
				}
			}
		}
	}
	for _, i := range instructors {
		if img := i.Str("user_image"); img != "" {
			assets = append(assets, img)
		}
	}
	if evaluator != nil && evaluator.Str("user_image") != "" {
		assets = append(assets, evaluator.Str("user_image"))
	}

	buf := &bytes.Buffer{}
	zw := zip.NewWriter(buf)
	write := func(name string, v any) error {
		w, err := zw.Create(name)
		if err != nil {
			return err
		}
		enc := json.NewEncoder(w)
		enc.SetIndent("", "    ")
		enc.SetEscapeHTML(false)
		return enc.Encode(compat.Normalize(v))
	}
	if err := write("course.json", course); err != nil {
		return nil, "", err
	}
	for _, ch := range chapters {
		if err := write("chapters/"+sanitizeString(ch.Name(), true)+".json", ch); err != nil {
			return nil, "", err
		}
	}
	for _, l := range lessons {
		if err := write("lessons/"+sanitizeString(l.Name(), true)+".json", l); err != nil {
			return nil, "", err
		}
	}
	for _, qd := range questions {
		if err := write("assessments/questions/"+sanitizeString(qd.Name(), true)+".json", qd); err != nil {
			return nil, "", err
		}
	}
	for _, tc := range testCases {
		if err := write("assessments/test_cases/"+sanitizeString(tc.Name(), true)+".json", tc); err != nil {
			return nil, "", err
		}
	}
	for _, a := range assessments {
		dt := strings.Join(strings.Fields(strings.ToLower(a.Doctype())), "_")
		safe := strings.ReplaceAll(sanitizeString(a.Name(), true), " ", "_")
		if err := write("assessments/"+dt+"_"+safe+".json", a); err != nil {
			return nil, "", err
		}
	}
	seen := map[string]bool{}
	for _, a := range assets {
		if seen[a] {
			continue
		}
		seen[a] = true
		disk := f.PathFor(a)
		if disk == "" {
			continue
		}
		data, err := os.ReadFile(disk)
		if err != nil {
			slog.Warn("course export: asset unreadable", "asset", a, "err", err)
			continue
		}
		w, err := zw.Create(assetMemberPath(a))
		if err != nil {
			return nil, "", err
		}
		if _, err := w.Write(data); err != nil {
			return nil, "", err
		}
	}
	if instructors == nil {
		instructors = []document.Doc{}
	}
	if err := write("instructors.json", instructors); err != nil {
		return nil, "", err
	}
	if evaluator != nil {
		if err := write("evaluator.json", evaluator); err != nil {
			return nil, "", err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, "", err
	}
	filename := fmt.Sprintf("%s_%s_%s.zip", name, time.Now().Format("20060102_150405"), strings.ToLower(store.RandomHash(8)))
	return buf.Bytes(), filename, nil
}

// ---------- import ----------

type archive struct {
	r       *zip.Reader
	members map[string]*zip.File
}

func (z *archive) names() []string {
	out := make([]string, 0, len(z.r.File))
	for _, f := range z.r.File {
		out = append(out, f.Name)
	}
	return out
}

// validateArchive refuses an archive that would expand past the limits, judged
// from its central directory before any member is read.
func validateArchive(r *zip.Reader) error {
	if len(r.File) > maxArchiveMembers {
		return compat.Validation("The archive has more than %d files", maxArchiveMembers)
	}
	var total int64
	for _, f := range r.File {
		total += int64(f.UncompressedSize64)
	}
	if total > maxArchiveBytes {
		return compat.Validation("The archive expands to more than %d MB", maxArchiveBytes/1048576)
	}
	for _, f := range r.File {
		if int64(f.UncompressedSize64) > max(minRatioCheckBytes, maxCompressionRatio*int64(f.CompressedSize64)) {
			return compat.Validation("%s in the archive is compressed too heavily to extract safely", html.EscapeString(f.Name))
		}
	}
	return nil
}

// read returns a member's bytes, capped by what is actually read.
func (z *archive) read(name string, limit int64) ([]byte, error) {
	f, ok := z.members[name]
	if !ok {
		return nil, fmt.Errorf("member %s not found", name)
	}
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	data, err := io.ReadAll(io.LimitReader(rc, limit+1))
	if int64(len(data)) > limit {
		return nil, compat.Validation("%s in the archive is too large to import", html.EscapeString(name))
	}
	return data, err
}

// readJSON ports read_json_from_zip: nil on any non-validation failure.
func (z *archive) readJSON(name string) (any, error) {
	data, err := z.read(name, maxArchiveJSONBytes)
	if err != nil {
		if compat.IsExc(err, "ValidationError") {
			return nil, err
		}
		return nil, nil
	}
	var v any
	if json.Unmarshal(data, &v) != nil {
		return nil, nil
	}
	return v, nil
}

func (z *archive) readObject(name string) (map[string]any, error) {
	v, err := z.readJSON(name)
	m, _ := v.(map[string]any)
	return m, err
}

func str(m map[string]any, k string) string {
	s, _ := m[k].(string)
	return s
}

func importCourseZip(ctx context.Context, p *platform.Platform, f *files.Files, zipPath string) (string, error) {
	disk := f.PathFor("/" + strings.TrimLeft(zipPath, "/"))
	data, err := os.ReadFile(disk)
	if disk == "" || err != nil {
		return "", compat.Validation("Invalid ZIP file")
	}
	r, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", compat.Validation("Invalid ZIP file")
	}
	if err := validateArchive(r); err != nil {
		return "", err
	}
	z := &archive{r: r, members: map[string]*zip.File{}}
	for _, m := range r.File {
		z.members[m.Name] = m
	}
	courseData, err := z.readObject("course.json")
	if err != nil {
		return "", err
	}
	if courseData == nil {
		return "", compat.Validation("Invalid course ZIP: Missing course.json")
	}
	var name string
	err = p.Model.Tx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		im := &importer{p: p, f: f, z: z, ctx: ctx, tx: tx, sudo: model.Sudo(ctx)}
		if err := im.createAssets(); err != nil {
			return err
		}
		if err := im.createInstructorUsers(); err != nil {
			return err
		}
		if err := im.createEvaluator(); err != nil {
			return err
		}
		course, err := im.createCourse(courseData)
		if err != nil {
			return err
		}
		chapters, err := im.createChapters(course)
		if err != nil {
			return err
		}
		if err := im.createAssessments(); err != nil {
			return err
		}
		if err := im.createLessons(course, chapters); err != nil {
			return err
		}
		if err := im.saveStructure(course, chapters); err != nil {
			return err
		}
		name = course
		return nil
	})
	return name, err
}

type importer struct {
	p    *platform.Platform
	f    *files.Files
	z    *archive
	ctx  context.Context
	sudo context.Context
	tx   pgx.Tx
}

type importedChapter struct{ name, title string }

// clean keeps only fields the doctype stores, recursively for child tables.
func (im *importer) clean(doctype string, data map[string]any) document.Doc {
	dt, err := im.p.Store.Meta(doctype)
	out := document.Doc{"doctype": doctype}
	if err != nil {
		return out
	}
	for k, v := range data {
		fl, ok := dt.Field(k)
		if !ok || v == nil {
			continue
		}
		if schema.IsTableType(fl.Fieldtype) {
			var kids []document.Doc
			rows, _ := v.([]any)
			for _, r := range rows {
				if m, ok := r.(map[string]any); ok {
					kid := im.clean(fl.Options, m)
					delete(kid, "doctype")
					kids = append(kids, kid)
				}
			}
			out[k] = kids
			continue
		}
		if _, isMap := v.(map[string]any); isMap {
			continue
		}
		if _, isList := v.([]any); isList {
			continue
		}
		out[k] = v
	}
	return out
}

// ----- assets -----

func (im *importer) referencedAssetURLs() ([]string, error) {
	var urls []string
	course, err := im.z.readObject("course.json")
	if err != nil {
		return nil, err
	}
	urls = append(urls, str(course, "image"))
	inst, err := im.z.readJSON("instructors.json")
	if err != nil {
		return nil, err
	}
	rows, _ := inst.([]any)
	for _, r := range rows {
		m, _ := r.(map[string]any)
		urls = append(urls, str(m, "user_image"))
	}
	for _, n := range im.z.names() {
		if !strings.HasPrefix(n, "lessons/") || !strings.HasSuffix(n, ".json") {
			continue
		}
		l, err := im.z.readObject(n)
		if err != nil {
			return nil, err
		}
		for _, b := range editorJSBlocks(str(l, "content")) {
			if b["type"] == "upload" {
				d, _ := b["data"].(map[string]any)
				urls = append(urls, str(d, "file_url"))
			}
		}
	}
	return urls, nil
}

// assetCitations ports get_asset_citations: name -> is_private (private wins),
// and the assets/<root>/<name> paths citations expect.
func assetCitations(urls []string) (map[string]int, map[string]bool) {
	privacy, paths := map[string]int{}, map[string]bool{}
	for _, u := range urls {
		if u == "" {
			continue
		}
		n := baseName(u)
		priv := 0
		if strings.HasPrefix(u, "/private/") {
			priv = 1
		}
		if privacy[n] == 0 {
			privacy[n] = priv
		}
		paths[assetMemberPath(u)] = true
	}
	return privacy, paths
}

func memberAssetPrivacy(member string) (int, bool) {
	for _, r := range assetMemberRoots {
		if strings.HasPrefix(member, r.root) {
			return r.private, true
		}
	}
	return 0, false
}

// assetIsPrivate trusts the archive path only when a citation expects the asset
// there; otherwise the citing URL wins, private by default, and a private root
// is never published.
func assetIsPrivate(privacy map[string]int, member string, referenced map[string]bool) int {
	recorded, ok := memberAssetPrivacy(member)
	if ok && referenced[member] {
		return recorded
	}
	if ok && recorded == 1 {
		return 1
	}
	if v, ok := privacy[baseName(member)]; ok {
		return v
	}
	return 1
}

func assetMemberPriority(member string, referenced map[string]bool) int {
	if referenced[member] {
		return 0
	}
	if _, ok := memberAssetPrivacy(member); ok {
		return 1
	}
	return 2
}

type assetMember struct {
	file    *zip.File
	private int
}

// assetMembers returns one member per destination URL, the highest priority
// winning (ties settled by archive order).
func assetMembers(r *zip.Reader, privacy map[string]int, referenced map[string]bool) []assetMember {
	type cand struct {
		prio int
		m    assetMember
	}
	best := map[string]cand{}
	var order []string
	for _, f := range r.File {
		if !strings.HasPrefix(f.Name, "assets/") || strings.HasSuffix(f.Name, "/") || !isSafeZipMember(f.Name) {
			continue
		}
		priv := assetIsPrivate(privacy, f.Name, referenced)
		url := assetFileURL(baseName(f.Name), priv)
		prio := assetMemberPriority(f.Name, referenced)
		cur, ok := best[url]
		if !ok {
			order = append(order, url)
		}
		if !ok || prio < cur.prio {
			best[url] = cand{prio, assetMember{f, priv}}
		}
	}
	out := make([]assetMember, 0, len(order))
	for _, u := range order {
		out = append(out, best[u].m)
	}
	return out
}

// validateAssets bounds what an uploaded archive may write, and to what.
func validateAssets(members []*zip.File) error {
	var total int64
	for _, m := range members {
		if !allowedAssetExtensions[strings.ToLower(path.Ext(m.Name))] {
			return compat.Validation("Course asset %s is not a supported image, video, audio or PDF file.", html.EscapeString(baseName(m.Name)))
		}
		total += int64(m.UncompressedSize64)
	}
	if total > maxImportedAssetBytes {
		return compat.Validation("The course's assets exceed the maximum import size of %d MB", maxImportedAssetBytes/1048576)
	}
	return nil
}

// existingAssetURLs is one locking read of which URLs the site already serves.
func (im *importer) existingAssetURLs(urls []string) (map[string]bool, error) {
	out := map[string]bool{}
	if len(urls) == 0 {
		return out, nil
	}
	got, err := pluck(im.ctx, im.tx, `SELECT file_url FROM file WHERE file_url = ANY($1) FOR UPDATE`, urls)
	for _, u := range got {
		out[u] = true
	}
	return out, err
}

func (im *importer) createAssets() error {
	urls, err := im.referencedAssetURLs()
	if err != nil {
		return err
	}
	privacy, referenced := assetCitations(urls)
	members := assetMembers(im.z.r, privacy, referenced)
	files := make([]*zip.File, len(members))
	targets := make([]string, len(members))
	for i, m := range members {
		files[i] = m.file
		targets[i] = assetFileURL(baseName(m.file.Name), m.private)
	}
	if err := validateAssets(files); err != nil {
		return err
	}
	existing, err := im.existingAssetURLs(targets)
	if err != nil {
		return err
	}
	for i, m := range members {
		if existing[targets[i]] {
			continue
		}
		// One bad asset must not abort the import.
		if err := im.savepoint(func() error {
			data, err := im.z.read(m.file.Name, maxImportedAssetBytes)
			if err != nil {
				return err
			}
			name := assetUnsafe.ReplaceAllString(baseName(m.file.Name), "_")
			_, err = im.f.Save(im.sudo, name, bytes.NewReader(data), m.private == 1, nil)
			return err
		}); err != nil {
			slog.Error("Course import: asset skipped", "member", m.file.Name, "err", err)
		}
	}
	return nil
}

func (im *importer) savepoint(fn func() error) error {
	if _, err := im.tx.Exec(im.ctx, "SAVEPOINT course_import_asset"); err != nil {
		return err
	}
	if err := fn(); err != nil {
		_, _ = im.tx.Exec(im.ctx, "ROLLBACK TO SAVEPOINT course_import_asset")
		return err
	}
	_, err := im.tx.Exec(im.ctx, "RELEASE SAVEPOINT course_import_asset")
	return err
}

// ----- users, evaluator -----

func (im *importer) userExists(email string) bool {
	return exists(im.ctx, im.tx, `SELECT 1 FROM "user" WHERE name = $1`, email)
}

// createUser ports course_import_export.create_user -> utils.create_user. Like
// Python, the User insert runs with the importer's own permissions.
func (im *importer) createUser(u map[string]any) error {
	email := str(u, "email")
	if !emailRe.MatchString(email) {
		return compat.Validation("%s is not a valid Email Address", email)
	}
	if im.userExists(email) {
		return nil
	}
	first := truncate(sanitizeString(str(u, "first_name"), true), 50)
	last := truncate(sanitizeString(str(u, "last_name"), true), 50)
	full := truncate(sanitizeString(str(u, "full_name"), true), 100)
	parts := strings.Fields(full)
	if first == "" {
		first = "Imported"
		if len(parts) > 0 {
			first = parts[0]
		}
	}
	if last == "" && len(parts) > 1 {
		last = strings.Join(parts[1:], " ")
	}
	if full == "" {
		full = strings.TrimSpace(first + " " + last)
	}
	doc := document.Doc{"doctype": "User", "name": email, "email": email, "first_name": first, "last_name": last,
		"full_name": full, "enabled": 1, "user_type": "Website User", "roles": []any{map[string]any{"role": "Course Creator"}}}
	if img := str(u, "user_image"); img != "" {
		doc["user_image"] = img
	}
	_, err := im.p.Model.Insert(im.ctx, doc)
	return err
}

func (im *importer) createInstructorUsers() error {
	v, err := im.z.readJSON("instructors.json")
	if err != nil {
		return err
	}
	rows, _ := v.([]any)
	for _, r := range rows {
		m, _ := r.(map[string]any)
		if err := im.createUser(m); err != nil {
			return err
		}
	}
	return nil
}

func (im *importer) createEvaluator() error {
	data, err := im.z.readObject("evaluator.json")
	if err != nil || len(data) == 0 {
		return err
	}
	ev := str(data, "evaluator")
	if !emailRe.MatchString(ev) {
		slog.Error("Invalid evaluator data", "evaluator", ev)
		return nil
	}
	if !im.userExists(ev) {
		data["email"] = ev
		if err := im.createUser(data); err != nil {
			return err
		}
	}
	if exists(im.ctx, im.tx, `SELECT 1 FROM course_evaluator WHERE name = $1`, str(data, "name")) {
		return nil
	}
	_, err = im.p.Model.Insert(im.sudo, im.clean("Course Evaluator", data))
	return err
}

// ----- course, chapters, lessons, assessments -----

var importedCourseFields = []string{
	"title", "tags", "image", "video_link", "card_gradient", "short_introduction", "description", "published",
	"upcoming", "featured", "disable_self_learning", "enforce_lesson_completion", "published_on", "category",
	"evaluator", "timezone", "paid_course", "paid_certificate", "course_price", "currency", "amount_usd",
	"enable_certification",
}

func (im *importer) createCourse(data map[string]any) (string, error) {
	var instructors []string
	rows, _ := data["instructors"].([]any)
	for _, r := range rows {
		if m, _ := r.(map[string]any); str(m, "instructor") != "" {
			instructors = append(instructors, str(m, "instructor"))
		}
	}
	// The importer owns every imported asset, and media is only served for a
	// course its owner authors, so the importer must be an instructor.
	me := actor.From(im.ctx).User
	if !containsStr(instructors, me) && me != "Guest" && me != "Administrator" && !access.HasModeratorRole(im.ctx, im.tx, me) {
		instructors = append(instructors, me)
	}
	if cat := str(data, "category"); cat != "" && !exists(im.ctx, im.tx, `SELECT 1 FROM lms_category WHERE name = $1`, cat) {
		if _, err := im.p.Model.Insert(im.sudo, document.Doc{"doctype": "LMS Category", "category": cat}); err != nil {
			return "", err
		}
	}
	doc := document.Doc{"doctype": "LMS Course"}
	kids := []document.Doc{}
	for _, i := range instructors {
		kids = append(kids, document.Doc{"instructor": i})
	}
	doc["instructors"] = kids
	for _, f := range importedCourseFields {
		if v, ok := data[f]; ok && v != nil {
			doc[f] = v
		}
	}
	out, err := im.p.Model.Insert(im.sudo, doc)
	if err != nil {
		return "", err
	}
	return out.Name(), nil
}

var metaFields = map[string]bool{"name": true, "owner": true, "creation": true, "created_by": true, "modified": true, "modified_by": true, "docstatus": true}

func excludeMeta(m map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range m {
		if !metaFields[k] {
			out[k] = v
		}
	}
	return out
}

func (im *importer) jsonMembers(prefix string) []string {
	var out []string
	for _, n := range im.z.names() {
		if strings.HasPrefix(n, prefix) && strings.HasSuffix(n, ".json") {
			out = append(out, n)
		}
	}
	return out
}

func (im *importer) createChapters(course string) ([]importedChapter, error) {
	var out []importedChapter
	for _, n := range im.jsonMembers("chapters/") {
		raw, err := im.z.readObject(n)
		if err != nil {
			return nil, err
		}
		data := excludeMeta(raw)
		if len(data) == 0 {
			continue
		}
		for _, k := range []string{"lessons", "is_scorm_package", "scorm_package", "scorm_package_path", "manifest_file", "launch_file"} {
			delete(data, k)
		}
		doc := im.clean("Course Chapter", data)
		doc["course"] = course
		saved, err := im.p.Model.Insert(im.sudo, doc)
		if err != nil {
			return nil, err
		}
		out = append(out, importedChapter{saved.Name(), saved.Str("title")})
	}
	return out, nil
}

func (im *importer) chapterForLesson(lesson map[string]any, chapters []importedChapter) (string, error) {
	for _, n := range im.jsonMembers("chapters/") {
		ch, err := im.z.readObject(n)
		if err != nil {
			return "", err
		}
		if ch != nil && str(ch, "name") == str(lesson, "chapter") {
			for _, c := range chapters {
				if c.title == str(ch, "title") {
					return c.name, nil
				}
			}
		}
	}
	return "", nil
}

func (im *importer) assessmentTitle(name, typ string) (string, error) {
	dt := strings.Join(strings.Fields(strings.ToLower(assessmentMap[typ])), "_")
	data, err := im.z.readObject("assessments/" + dt + "_" + strings.ReplaceAll(name, " ", "_") + ".json")
	return str(data, "title"), err
}

// replaceAssessmentNames points lesson blocks at the assessments as named on this site.
func (im *importer) replaceAssessmentNames(content string) (string, error) {
	var parsed any
	if json.Unmarshal([]byte(content), &parsed) != nil {
		return content, nil
	}
	obj, ok := parsed.(map[string]any)
	if ok {
		blocks, _ := obj["blocks"].([]any)
		for _, b := range blocks {
			block, _ := b.(map[string]any)
			data, _ := block["data"].(map[string]any)
			typ, _ := block["type"].(string)
			doctype, isAssessment := assessmentMap[typ]
			if data == nil || !isAssessment {
				continue
			}
			field := typ
			if typ == "program" {
				field = "exercise"
			}
			name, _ := data[field].(string)
			if name == "" {
				continue
			}
			title, err := im.assessmentTitle(name, typ)
			if err != nil {
				return "", err
			}
			if title == "" {
				continue
			}
			dt, _ := im.p.Store.Meta(doctype)
			if cur := scalar(im.ctx, im.tx, `SELECT name FROM `+store.QI(dt.Table())+` WHERE title = $1 ORDER BY creation DESC LIMIT 1`, title); cur != "" {
				data[field] = cur
			}
		}
	}
	buf := &bytes.Buffer{}
	enc := json.NewEncoder(buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(parsed); err != nil {
		return "", err
	}
	return strings.TrimSuffix(buf.String(), "\n"), nil
}

func (im *importer) createLessons(course string, chapters []importedChapter) error {
	for _, n := range im.jsonMembers("lessons/") {
		raw, err := im.z.readObject(n)
		if err != nil {
			return err
		}
		data := excludeMeta(raw)
		if len(data) == 0 {
			continue
		}
		doc := im.clean("Course Lesson", data)
		doc["course"] = course
		ch, err := im.chapterForLesson(data, chapters)
		if err != nil {
			return err
		}
		doc["chapter"] = ch
		if c := doc.Str("content"); c != "" {
			if doc["content"], err = im.replaceAssessmentNames(c); err != nil {
				return err
			}
		} else {
			delete(doc, "content")
		}
		if _, err := im.p.Model.Insert(im.sudo, doc); err != nil {
			return err
		}
	}
	return nil
}

func (im *importer) createAssessments() error {
	for _, n := range im.jsonMembers("assessments/questions/") {
		data, err := im.z.readObject(n)
		if err != nil {
			return err
		}
		if data == nil {
			continue
		}
		delete(data, "authors")
		if _, err := im.p.Model.Insert(im.sudo, im.clean("LMS Question", data)); err != nil {
			return err
		}
	}
	for _, n := range im.jsonMembers("assessments/test_cases/") {
		data, err := im.z.readObject(n)
		if err != nil {
			return err
		}
		if data == nil {
			continue
		}
		if _, err := im.p.Store.Insert(im.ctx, im.tx, actor.From(im.ctx), im.clean("LMS Test Case", data)); err != nil {
			return err
		}
	}
	for _, n := range im.jsonMembers("assessments/") {
		if strings.HasPrefix(n, "assessments/questions/") || strings.HasPrefix(n, "assessments/test_cases/") {
			continue
		}
		data, err := im.z.readObject(n)
		if err != nil {
			return err
		}
		if data == nil {
			continue
		}
		delete(data, "lesson")
		delete(data, "course")
		if err := im.buildAssessment(data); err != nil {
			return err
		}
	}
	return nil
}

func (im *importer) buildAssessment(data map[string]any) error {
	doctype := str(data, "doctype")
	if doctype != "LMS Quiz" && doctype != "LMS Assignment" && doctype != "LMS Programming Exercise" {
		return nil
	}
	dt, err := im.p.Store.Meta(doctype)
	if err != nil {
		return err
	}
	if exists(im.ctx, im.tx, `SELECT 1 FROM `+store.QI(dt.Table())+` WHERE name = $1`, str(data, "name")) {
		return nil
	}
	questions, _ := data["questions"].([]any)
	testCases, _ := data["test_cases"].([]any)
	delete(data, "questions")
	delete(data, "test_cases")
	delete(data, "authors")
	doc := im.clean(doctype, excludeMeta(data))
	switch doctype {
	case "LMS Quiz":
		var rows []document.Doc
		for _, q := range questions {
			m, _ := q.(map[string]any)
			name := scalar(im.ctx, im.tx, `SELECT name FROM lms_question WHERE question = $1 ORDER BY creation DESC LIMIT 1`, str(m, "question_detail"))
			if name != "" {
				rows = append(rows, document.Doc{"question": name, "marks": m["marks"]})
			}
		}
		doc["questions"] = rows
	case "LMS Programming Exercise":
		var rows []document.Doc
		for _, tc := range testCases {
			m, _ := tc.(map[string]any)
			hidden := m["hidden"]
			if hidden == nil {
				hidden = 0
			}
			rows = append(rows, document.Doc{"input": m["input"], "expected_output": m["expected_output"], "hidden": hidden})
		}
		doc["test_cases"] = rows
	}
	_, err = im.p.Model.Insert(im.sudo, doc)
	return err
}

func (im *importer) lessonTitle(name string) (string, error) {
	for _, n := range im.jsonMembers("lessons/") {
		l, err := im.z.readObject(n)
		if err != nil {
			return "", err
		}
		if l != nil && str(l, "name") == name {
			return str(l, "title"), nil
		}
	}
	return "", nil
}

func (im *importer) saveStructure(course string, chapters []importedChapter) error {
	refs := []document.Doc{}
	for _, c := range chapters {
		refs = append(refs, document.Doc{"chapter": c.name})
	}
	if _, err := im.p.Model.Update(im.sudo, "LMS Course", course, document.Doc{"chapters": refs}); err != nil {
		return err
	}
	for _, n := range im.jsonMembers("chapters/") {
		data, err := im.z.readObject(n)
		if err != nil {
			return err
		}
		var chapter string
		for _, c := range chapters {
			if c.title == str(data, "title") {
				chapter = c.name
				break
			}
		}
		if chapter == "" {
			continue
		}
		existing, err := im.p.Store.Get(im.ctx, im.tx, "Course Chapter", chapter)
		if err != nil {
			return err
		}
		lessons := existing.Children("lessons")
		rows, _ := data["lessons"].([]any)
		for _, r := range rows {
			m, _ := r.(map[string]any)
			title, err := im.lessonTitle(str(m, "lesson"))
			if err != nil {
				return err
			}
			if l := scalar(im.ctx, im.tx, `SELECT name FROM course_lesson WHERE title = $1 AND course = $2 ORDER BY creation LIMIT 1`, title, course); l != "" {
				lessons = append(lessons, document.Doc{"lesson": l})
			}
		}
		if _, err := im.p.Model.Update(im.sudo, "Course Chapter", chapter, document.Doc{"lessons": lessons}); err != nil {
			return err
		}
	}
	return nil
}

func containsStr(xs []string, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}
