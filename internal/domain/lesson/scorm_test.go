package lesson_test

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

)

const goodManifest = `<?xml version="1.0"?><manifest xmlns:adlcp="http://www.adlnet.org/xsd/adlcp_rootv1p2"><resource adlcp:scormtype="sco" href="index.html"/></manifest>`

func zipBytes(t *testing.T, entries map[string]string) []byte {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for n, b := range entries {
		w, err := zw.Create(n)
		require.NoError(t, err)
		_, _ = w.Write([]byte(b))
	}
	require.NoError(t, zw.Close())
	return buf.Bytes()
}

func (f *fx) site() string { return f.App.Platform.Cfg.FilesDir }

// uploadPackage saves a private zip as a File and returns its docname.
func (f *fx) uploadPackage(user, name string, entries map[string]string) string {
	r := f.Login(f.t, user).Upload(f.t, name, zipBytes(f.t, entries), map[string]string{"is_private": "1"})
	require.Equal(f.t, 200, r.Status, string(r.Body))
	var d map[string]any
	r.Decode(f.t, &d)
	return d["name"].(string)
}

// Port of test_scorm_path_containment.py: TestScormPackageDeletion.
func TestScormPackageDeletion(t *testing.T) {
	f := newEnv(t)
	creator := f.user("spc-c@example.com", "Course Creator")
	course := f.course("SCORM Path Delete", creator, 1)
	publicFiles := filepath.Join(f.site(), "public", "files")
	require.NoError(t, os.MkdirAll(publicFiles, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(publicFiles, "logo.png"), []byte("canary"), 0o644))
	pkg := func(root, c, title string) string {
		p := filepath.Join(f.site(), root, "scorm", c, title)
		require.NoError(t, os.MkdirAll(p, 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(p, "index.html"), []byte("<html></html>"), 0o644))
		return p
	}
	chapter := func(title, stored string) string {
		ch := f.chapter(course, title)
		f.exec(`UPDATE course_chapter SET is_scorm_package = 1, scorm_package_path = $2 WHERE name = $1`, ch, stored)
		return ch
	}
	cl := f.Login(t, creator)
	del := func(ch string) { cl.Call(t, "lms.lms.api.delete_chapter", map[string]any{"chapter": ch}, nil) }
	canary := func() { require.FileExists(t, filepath.Join(publicFiles, "logo.png")) }

	own := pkg("private", course, "Own")
	del(chapter("Own", "/scorm/"+course+"/Own"))
	require.NoDirExists(t, own)

	legacy := pkg("public", course, "Legacy")
	del(chapter("Legacy", "/scorm/"+course+"/Legacy"))
	require.NoDirExists(t, legacy)

	theirs := []string{pkg("private", "someone-elses-course", "theirs"), pkg("public", "someone-elses-course", "theirs")}
	del(chapter("Pointed", "/scorm/someone-elses-course/theirs"))
	for _, p := range theirs {
		require.FileExists(t, filepath.Join(p, "index.html"))
	}

	shared := []string{pkg("private", course, "Shared"), pkg("public", course, "Shared")}
	chapter("Keeper", "/scorm/"+course+"/./Shared")
	del(chapter("Leaver", "/scorm/"+course+"/Shared"))
	for _, p := range shared {
		require.FileExists(t, filepath.Join(p, "index.html"))
	}

	pkg("private", course, "Real")
	del(chapter("Traversal", "/scorm/"+course+"/../../files"))
	canary()
	del(chapter("Empty", ""))
	canary()
	for _, root := range []string{"private", "public"} {
		require.NoError(t, os.Symlink(publicFiles, filepath.Join(f.site(), root, "scorm", course, "Linked")))
	}
	del(chapter("Linked", "/scorm/"+course+"/Linked"))
	canary()
}

// Ports of TestScormExtractionDirIsUniquePerChapter and
// TestRejectedScormReplacementPreservesWorkingFiles, plus the SCORM byte gate.
func TestScormUpsertAndServe(t *testing.T) {
	f := newEnv(t)
	instr := f.user("spc-k@example.com", "Course Creator")
	learner := f.user("spc-l@example.com", "LMS Student")
	outsider := f.user("spc-o@example.com", "LMS Student")
	course := f.course("SCORM Keyed Extract", instr, 1)
	good := f.uploadPackage(instr, "pkg.zip", map[string]string{"index.html": "<html>ok</html>", "imsmanifest.xml": goodManifest})
	cl := f.Login(t, instr)
	upsert := func(title, name, pkg string) (map[string]any, int) {
		args := map[string]any{"title": title, "course": course, "is_scorm_package": true, "scorm_package": map[string]any{"name": pkg}}
		if name != "" {
			args["name"] = name
		}
		r := cl.Post("lms.lms.api.upsert_chapter", args)
		var out map[string]any
		if r.Status == 200 {
			r.Decode(t, &out)
		}
		return out, r.Status
	}
	first, st := upsert("Module/Intro", "", good)
	require.Equal(t, 200, st)
	second, st := upsert("Module-Intro", "", good)
	require.Equal(t, 200, st)
	require.NotEqual(t, first["scorm_package_path"], second["scorm_package_path"])
	require.EqualValues(t, 1, f.count(`SELECT count(*) FROM lesson_reference WHERE parent = $1`, first["name"]))
	firstDir := filepath.Join(f.site(), "private", filepath.FromSlash(first["scorm_package_path"].(string)))
	require.FileExists(t, filepath.Join(firstDir, "index.html"))
	require.Equal(t, first["scorm_package_path"].(string)+"/index.html", first["launch_file"])

	// The byte gate: enrolled learner yes, outsider no, author yes.
	f.enroll(learner, course)
	launch := first["launch_file"].(string)
	resp, body := f.Login(t, learner).GetURL(launch)
	require.Equal(t, 200, resp.StatusCode)
	require.Contains(t, string(body), "ok")
	resp, _ = f.Login(t, outsider).GetURL(launch)
	require.Equal(t, 403, resp.StatusCode)
	resp, _ = f.Guest().GetURL(launch)
	require.Equal(t, 403, resp.StatusCode)
	resp, _ = cl.GetURL(launch)
	require.Equal(t, 200, resp.StatusCode)
	resp, _ = cl.GetURL("/scorm/" + course + "/%2e%2e/%2e%2e/files/x")
	require.NotEqual(t, 200, resp.StatusCode)

	cl.Call(t, "lms.lms.api.delete_chapter", map[string]any{"chapter": second["name"]}, nil)
	require.FileExists(t, filepath.Join(firstDir, "index.html"))

	// A zip-slip replacement is rejected and the working package survives.
	rel, _ := filepath.Rel(firstDir, filepath.Join(f.site(), "evil-escape.html"))
	evil := f.uploadPackage(instr, "evil.zip", map[string]string{rel: "<script>pwn</script>"})
	_, st = upsert("Module/Intro", first["name"].(string), evil)
	require.Equal(t, 417, st)
	require.FileExists(t, filepath.Join(firstDir, "index.html"))
	require.NoFileExists(t, filepath.Join(f.site(), "evil-escape.html"))

	// Deleting a slash-titled chapter removes its own package.
	cl.Call(t, "lms.lms.api.delete_chapter", map[string]any{"chapter": first["name"]}, nil)
	require.NoDirExists(t, firstDir)

	// Missing package refused.
	cl.Fail(t, "lms.lms.api.upsert_chapter", map[string]any{"title": "x", "course": course, "is_scorm_package": true}, "ValidationError")
}
