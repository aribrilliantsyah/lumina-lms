package course_test

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"

	"lms/internal/compat"
	"lms/internal/document"
	"lms/internal/domain/access"
	"lms/internal/domain/course"
	"lms/internal/store"
)

var onePixelPNG, _ = base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+M8AAAMBAQDJ/pLvAAAAAElFTkSuQmCC")

type member struct {
	name string
	data []byte
}

func mustJSON(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

// writeZip stores an archive under the private files dir and returns its URL.
func (f *fx) writeZip(name string, method uint16, members ...member) string {
	buf := &bytes.Buffer{}
	zw := zip.NewWriter(buf)
	for _, m := range members {
		w, err := zw.CreateHeader(&zip.FileHeader{Name: m.name, Method: method})
		require.NoError(f.t, err)
		_, err = w.Write(m.data)
		require.NoError(f.t, err)
	}
	require.NoError(f.t, zw.Close())
	path := filepath.Join(f.env.P.Cfg.FilesDir, "private", "files", name)
	require.NoError(f.t, os.WriteFile(path, buf.Bytes(), 0o644))
	return "/private/files/" + name
}

func (f *fx) importAs(user, zipURL string) (string, error) {
	return course.ImportCourseZip(f.as(user), f.env.P, f.env.App.Files, zipURL)
}

func fileRow(f *fx, url string) document.Doc {
	rows, err := f.env.P.Store.List(context.Background(), f.env.P.Pool, storeQuery("File", "file_url", url))
	require.NoError(f.t, err)
	if len(rows) == 0 {
		return nil
	}
	return rows[0]
}

func countFiles(f *fx, like string) int64 {
	return countRows(f, `SELECT count(*) FROM file WHERE file_url LIKE $1`, like)
}

func lessonContent(blocks ...map[string]any) string {
	return string(mustJSON(map[string]any{"blocks": blocks}))
}

func upload(url string) map[string]any {
	return map[string]any{"type": "upload", "data": map[string]any{"file_url": url}}
}

// Port of lms/tests/security/test_imported_course_media_privacy.py.
func TestImportedCourseMediaPrivacy(t *testing.T) {
	f := newFx(t)
	importer := f.user("mp-importer@x.com", "Course Creator")
	listed := f.user("mp-author@x.com", "Course Creator")

	build := func(tag string, extra ...member) string {
		ms := []member{
			{"course.json", mustJSON(map[string]any{"title": "Imported Media Course " + tag, "short_introduction": "x", "description": "x",
				"instructors": []any{map[string]any{"instructor": listed}}})},
			{"chapters/chapter-" + tag + ".json", mustJSON(map[string]any{"name": "ch-" + tag, "title": "Imported Chapter " + tag,
				"lessons": []any{map[string]any{"lesson": "les-" + tag}}})},
			{"lessons/lesson-" + tag + ".json", mustJSON(map[string]any{"name": "les-" + tag, "title": "Imported Lesson " + tag, "chapter": "ch-" + tag,
				"content": lessonContent(upload("/private/files/secret-"+tag+".png"), upload("/files/banner-"+tag+".png"))})},
			{"assets/secret-" + tag + ".png", onePixelPNG},
			{"assets/banner-" + tag + ".png", onePixelPNG},
		}
		return f.writeZip("media-"+tag+".zip", zip.Deflate, append(ms, extra...)...)
	}

	t.Run("privacy follows the citing URL; importer authors the course; structure saved", func(t *testing.T) {
		c, err := f.importAs(importer, build("a"))
		require.NoError(t, err)
		priv := fileRow(f, "/private/files/secret-a.png")
		require.NotNil(t, priv)
		require.Equal(t, int64(1), priv.Int("is_private"))
		pub := fileRow(f, "/files/banner-a.png")
		require.NotNil(t, pub)
		require.Equal(t, int64(0), pub.Int("is_private"))
		require.True(t, access.CoursesAuthoredBy(context.Background(), f.env.P.Pool, importer, []string{c})[c])
		instructors, _ := f.env.P.Store.Pluck(context.Background(), f.env.P.Pool, "Course Instructor", "instructor", storeFilters("parent", c))
		require.Contains(t, instructors, listed)
		require.Equal(t, int64(1), countRows(f, `SELECT count(*) FROM chapter_reference WHERE parent = $1`, c))
		require.Equal(t, int64(1), countRows(f, `SELECT count(*) FROM lesson_reference lr JOIN chapter_reference cr ON cr.chapter = lr.parent WHERE cr.parent = $1`, c))
	})

	t.Run("an active document asset is refused end to end", func(t *testing.T) {
		url := f.writeZip("xss.zip", zip.Deflate,
			member{"course.json", mustJSON(map[string]any{"title": "XSS Course", "short_introduction": "x", "description": "x"})},
			member{"assets/payload.html", []byte("<script>alert(1)</script>")})
		_, err := f.importAs(importer, url)
		require.True(t, compat.IsExc(err, "ValidationError"), "%v", err)
		require.Zero(t, countFiles(f, "%payload%"))
		require.Zero(t, countRows(f, `SELECT count(*) FROM lms_course WHERE title = 'XSS Course'`))
	})

	t.Run("a public file of that name does not block the private asset", func(t *testing.T) {
		_, err := f.env.App.Files.Save(f.env.Ctx, "secret-b.png", bytes.NewReader(append(onePixelPNG, []byte("squatter")...)), false, nil)
		require.NoError(t, err)
		_, err = f.importAs(importer, build("b"))
		require.NoError(t, err)
		require.NotNil(t, fileRow(f, "/private/files/secret-b.png"))
	})

	t.Run("two archive paths sharing a name create one asset", func(t *testing.T) {
		url := f.writeZip("dup.zip", zip.Deflate,
			member{"course.json", mustJSON(map[string]any{"title": "Dup Course", "short_introduction": "x", "description": "x"})},
			member{"assets/a/dup.png", onePixelPNG}, member{"assets/b/dup.png", append(onePixelPNG, 's')})
		_, err := f.importAs(importer, url)
		require.NoError(t, err)
		require.Equal(t, int64(1), countFiles(f, "%dup%"))
	})

	dualLesson := func(tag string, urls ...string) []member {
		blocks := []map[string]any{}
		for _, u := range urls {
			blocks = append(blocks, upload(u))
		}
		return []member{
			{"course.json", mustJSON(map[string]any{"title": tag + " Course", "short_introduction": "x", "description": "x"})},
			{"chapters/c.json", mustJSON(map[string]any{"name": tag + "-ch", "title": tag + " Chapter"})},
			{"lessons/l.json", mustJSON(map[string]any{"title": tag + " Lesson", "chapter": tag + "-ch", "content": lessonContent(blocks...)})},
		}
	}

	t.Run("a name used by both public and private URLs keeps both", func(t *testing.T) {
		pubBytes, privBytes := append(onePixelPNG, []byte("public")...), append(onePixelPNG, []byte("private")...)
		ms := append(dualLesson("dual", "/files/dual.png", "/private/files/dual.png"),
			member{"assets/files/dual.png", pubBytes}, member{"assets/private/files/dual.png", privBytes})
		_, err := f.importAs(importer, f.writeZip("dual.zip", zip.Deflate, ms...))
		require.NoError(t, err)
		pub, priv := fileRow(f, "/files/dual.png"), fileRow(f, "/private/files/dual.png")
		require.NotNil(t, pub)
		require.NotNil(t, priv)
		require.Equal(t, int64(len(pubBytes)), pub.Int("file_size"))
		require.Equal(t, int64(len(privBytes)), priv.Int("file_size"))
		require.Equal(t, int64(1), priv.Int("is_private"))
	})

	t.Run("a root contradicting the only citation does not publish it", func(t *testing.T) {
		data := append(onePixelPNG, []byte("mismatch")...)
		ms := append(dualLesson("mismatch", "/private/files/mismatch.png"), member{"assets/files/mismatch.png", data})
		_, err := f.importAs(importer, f.writeZip("mismatch.zip", zip.Deflate, ms...))
		require.NoError(t, err)
		require.Nil(t, fileRow(f, "/files/mismatch.png"))
		row := fileRow(f, "/private/files/mismatch.png")
		require.NotNil(t, row)
		require.Equal(t, int64(len(data)), row.Int("file_size"))
	})

	t.Run("two members resolving to the same URL: the confirmed root wins", func(t *testing.T) {
		first, second := append(onePixelPNG, []byte("first")...), append(onePixelPNG, []byte("second")...)
		ms := append(dualLesson("collide", "/files/collide.png"), member{"assets/collide.png", first}, member{"assets/files/collide.png", second})
		_, err := f.importAs(importer, f.writeZip("collide.zip", zip.Deflate, ms...))
		require.NoError(t, err)
		require.Equal(t, int64(1), countFiles(f, "%collide%"))
		require.Equal(t, int64(len(second)), fileRow(f, "/files/collide.png").Int("file_size"))
	})

	t.Run("a private-rooted member never wins a public citation", func(t *testing.T) {
		for _, flatFirst := range []bool{true, false} {
			tag := "root3a"
			if !flatFirst {
				tag = "root3b"
			}
			name := tag + ".png"
			flat, priv := append(onePixelPNG, []byte("flat-"+tag)...), append(onePixelPNG, []byte("private-rooted-"+tag)...)
			assets := []member{{"assets/" + name, flat}, {"assets/private/files/" + name, priv}}
			if !flatFirst {
				assets[0], assets[1] = assets[1], assets[0]
			}
			ms := append(dualLesson(tag, "/files/"+name), assets...)
			_, err := f.importAs(importer, f.writeZip(tag+".zip", zip.Deflate, ms...))
			require.NoError(t, err)
			pub := fileRow(f, "/files/"+name)
			require.NotNil(t, pub)
			require.Equal(t, int64(len(flat)), pub.Int("file_size"))
			pr := fileRow(f, "/private/files/"+name)
			require.NotNil(t, pr)
			require.Equal(t, int64(1), pr.Int("is_private"))
			require.Equal(t, int64(len(priv)), pr.Int("file_size"))
		}
	})

	t.Run("a traversing member does not shadow the valid one", func(t *testing.T) {
		valid := append(onePixelPNG, []byte("valid")...)
		url := f.writeZip("shadow.zip", zip.Deflate,
			member{"course.json", mustJSON(map[string]any{"title": "Shadow Course", "short_introduction": "x", "description": "x"})},
			member{"assets/../shadow.png", []byte("traversing")}, member{"assets/shadow.png", valid})
		_, err := f.importAs(importer, url)
		require.NoError(t, err)
		require.Equal(t, int64(1), countFiles(f, "%shadow.png"))
		require.Equal(t, int64(len(valid)), fileRow(f, "/private/files/shadow.png").Int("file_size"))
	})

	t.Run("only moderators and course creators may import", func(t *testing.T) {
		stud := f.user("mp-stud@x.com", "LMS Student")
		f.env.Login(t, stud).Fail(t, "lms.lms.api.import_course_from_zip", map[string]any{"zip_file_path": build("c")}, "PermissionError")
	})
}

func TestZipHelpers(t *testing.T) {
	for _, n := range []string{"", "..", "/etc/passwd", "../../etc/passwd", "assets/../../../etc/passwd", "assets/./../../etc/passwd", "assets/", "assets//logo.png", `assets\logo.png`} {
		require.False(t, course.IsSafeZipMember(n), n)
	}
	for _, n := range []string{"course.json", "assets/logo.png", "assets/nested/logo.png"} {
		require.True(t, course.IsSafeZipMember(n), n)
	}
	require.Equal(t, "/private/files/logo.png", course.AssetFileURL("logo.png", 1))
	require.Equal(t, "/files/logo.png", course.AssetFileURL("logo.png", 0))
	require.Equal(t, "/files/a_b_c.png", course.AssetFileURL("a#b?c.png", 0))
	require.Equal(t, "assets/files/logo.png", course.AssetMemberPath("/files/logo.png"))
	require.Equal(t, "assets/private/files/logo.png", course.AssetMemberPath("/private/files/logo.png"))

	cases := []struct {
		privacy map[string]int
		member  string
		refs    []string
		want    int
	}{
		{map[string]int{}, "assets/files/x.png", nil, 1},
		{map[string]int{"x.png": 0}, "assets/files/x.png", nil, 0},
		{map[string]int{"x.png": 0}, "assets/files/x.png", []string{"assets/files/x.png"}, 0},
		{map[string]int{"x.png": 1}, "assets/files/x.png", nil, 1},
		{map[string]int{"x.png": 1}, "assets/files/x.png", []string{"assets/files/x.png", "assets/private/files/x.png"}, 0},
		{map[string]int{}, "assets/private/files/x.png", nil, 1},
		{map[string]int{"x.png": 1}, "assets/private/files/x.png", []string{"assets/private/files/x.png"}, 1},
		{map[string]int{"x.png": 0}, "assets/private/files/x.png", nil, 1},
		{map[string]int{"x.png": 1}, "assets/private/files/x.png", []string{"assets/files/x.png", "assets/private/files/x.png"}, 1},
		{map[string]int{}, "assets/x.png", nil, 1},
		{map[string]int{"x.png": 0}, "assets/x.png", nil, 0},
		{map[string]int{"x.png": 1}, "assets/x.png", nil, 1},
	}
	for _, c := range cases {
		refs := map[string]bool{}
		for _, r := range c.refs {
			refs[r] = true
		}
		require.Equal(t, c.want, course.AssetIsPrivate(c.privacy, c.member, refs), "%+v", c)
	}
	for _, ext := range []string{"html", "xhtml", "js", "svg"} {
		require.Error(t, course.ValidateAssetNames([]string{"assets/payload." + ext}))
	}
	require.Error(t, course.ValidateAssetNames([]string{"assets/payload"}))
	require.NoError(t, course.ValidateAssetNames([]string{"assets/x.png", "assets/x.jpg", "assets/x.mp4", "assets/x.mp3", "assets/x.pdf"}))
}

func incompressible(size int) []byte {
	out := make([]byte, 0, size+32)
	for i := uint64(0); len(out) < size; i++ {
		var b [8]byte
		binary.BigEndian.PutUint64(b[:], i)
		h := sha256.Sum256(b[:])
		out = append(out, h[:]...)
	}
	return out[:size]
}

// Port of lms/tests/security/test_archive_expansion_limits.py (course import half;
// the SCORM half belongs to the lesson area).
func TestArchiveExpansionLimits(t *testing.T) {
	f := newFx(t)
	courseJSON := func(tag string, extra map[string]any) member {
		d := map[string]any{"title": "Expansion Course " + tag, "short_introduction": "x", "description": "x",
			"instructors": []any{map[string]any{"instructor": "Administrator"}}}
		for k, v := range extra {
			d[k] = v
		}
		return member{"course.json", mustJSON(d)}
	}
	refused := func(tag, url string) {
		_, err := f.importAs("Administrator", url)
		require.True(t, compat.IsExc(err, "ValidationError"), "%v", err)
		require.Zero(t, countRows(f, `SELECT count(*) FROM lms_course WHERE title = $1`, "Expansion Course "+tag))
	}

	t.Run("too many members", func(t *testing.T) {
		ms := []member{courseJSON("many", nil)}
		for i := range course.MaxArchiveMembers() {
			ms = append(ms, member{"padding/" + itoa(i), nil})
		}
		refused("many", f.writeZip("many.zip", zip.Deflate, ms...))
	})
	t.Run("a member compressed past the ratio", func(t *testing.T) {
		refused("ratio", f.writeZip("ratio.zip", zip.Deflate, courseJSON("ratio", nil), member{"padding.bin", make([]byte, 5*1024*1024)}))
	})
	t.Run("expanding past the total", func(t *testing.T) {
		restore := course.SetMaxArchiveBytes(64_000)
		defer restore()
		refused("total", f.writeZip("total.zip", zip.Store, courseJSON("total", nil), member{"a.bin", incompressible(40_000)}, member{"b.bin", incompressible(40_000)}))
	})
	t.Run("an oversized JSON member is refused, not skipped", func(t *testing.T) {
		restore := course.SetMaxArchiveJSONBytes(1_000)
		defer restore()
		_, err := f.importAs("Administrator", f.writeZip("json.zip", zip.Deflate, courseJSON("json", map[string]any{"description": string(incompressible(2_000))})))
		require.True(t, compat.IsExc(err, "ValidationError"), "%v", err)
		require.NotContains(t, err.Error(), "Missing course.json")
	})
	t.Run("small well-compressed members still import", func(t *testing.T) {
		c, err := f.importAs("Administrator", f.writeZip("small.zip", zip.Deflate, courseJSON("small", nil), member{"padding.bin", make([]byte, 1024*1024)}))
		require.NoError(t, err)
		require.True(t, f.env.Exists("LMS Course", c))
	})
}

func itoa(i int) string { return strconv.Itoa(i) }

func storeFilters(field string, v any) []store.Filter {
	return []store.Filter{{Field: field, Op: "=", Value: v}}
}

func storeQuery(doctype, field string, v any) store.ListQuery {
	return store.ListQuery{Doctype: doctype, Fields: []string{"*"}, Filters: storeFilters(field, v)}
}
