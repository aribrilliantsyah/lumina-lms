package lesson

import (
	"archive/zip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"lms/internal/compat"
)

func newScormStore(t *testing.T) *scormStore {
	return &scormStore{site: t.TempDir()}
}

func makeZip(t *testing.T, path string, entries map[string]string, links ...string) {
	f, err := os.Create(path)
	require.NoError(t, err)
	zw := zip.NewWriter(f)
	for name, body := range entries {
		w, err := zw.Create(name)
		require.NoError(t, err)
		_, _ = w.Write([]byte(body))
	}
	for _, l := range links {
		h := &zip.FileHeader{Name: l}
		h.SetMode(os.ModeSymlink | 0o777)
		w, err := zw.CreateHeader(h)
		require.NoError(t, err)
		_, _ = w.Write([]byte("/etc/passwd"))
	}
	require.NoError(t, zw.Close())
	require.NoError(t, f.Close())
}

func isValidation(err error) bool { return compat.IsExc(err, "ValidationError") }

// Port of lms/lms/test_scorm_security.py: TestScormExtractPath.
func TestScormExtractPath(t *testing.T) {
	s := newScormStore(t)
	p, err := s.extractPath("my-course", "chapter-1")
	require.NoError(t, err)
	require.Equal(t, filepath.Join(realpath(filepath.Join(s.site, "private", "scorm", "my-course")), "chapter-1"), p)
	for _, c := range [][2]string{
		{"my-course", "../victim-course/victim-chapter"}, {"my-course", "sub/../../victim-course/x"},
		{"my-course", "/srv/other/x"}, {"", "victim-course/chapter-1"}, {".", "victim-course/chapter-1"},
		{"my-course", "."}, {"my-course", ""}, {"my-course", "sub/.."},
	} {
		_, err := s.extractPath(c[0], c[1])
		require.True(t, isValidation(err), "%v", c)
	}
}

// Port of TestScormExtractContainment.
func TestScormExtractContainment(t *testing.T) {
	s := newScormStore(t)
	tmp := t.TempDir()
	zipPath := filepath.Join(tmp, "pkg.zip")
	scormRoot := filepath.Join(s.site, "private", "scorm")

	makeZip(t, zipPath, map[string]string{"index.html": "<html>ok</html>"})
	p, err := s.extract("course-a", "chapter-1", zipPath)
	require.NoError(t, err)
	require.True(t, within(p, realpath(filepath.Join(scormRoot, "course-a"))))
	require.FileExists(t, filepath.Join(p, "index.html"))

	_, err = s.extract("course-a", "../course-b/victim-chapter", zipPath)
	require.True(t, isValidation(err))
	require.NoDirExists(t, filepath.Join(scormRoot, "course-b", "victim-chapter"))
	_, err = s.extract("course-a", "/srv/elsewhere/chapter", zipPath)
	require.True(t, isValidation(err))

	sibling := filepath.Join(scormRoot, "course-a", "existing-chapter")
	require.NoError(t, os.MkdirAll(sibling, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(sibling, "keep.html"), []byte("keep"), 0o644))
	_, err = s.extract("course-a", ".", zipPath)
	require.True(t, isValidation(err))
	require.FileExists(t, filepath.Join(sibling, "keep.html"))

	stray := filepath.Join(tmp, "zipslip_evil.html")
	rel, _ := filepath.Rel(filepath.Join(scormRoot, "course-a", "ch"), stray)
	makeZip(t, zipPath, map[string]string{"index.html": "ok", rel: "<script>pwn</script>"})
	_, err = s.extract("course-a", "ch", zipPath)
	require.True(t, isValidation(err))
	require.NoFileExists(t, stray)

	makeZip(t, zipPath, map[string]string{"index.html": "ok"}, "link")
	_, err = s.extract("course-a", "chapter-2", zipPath)
	require.True(t, isValidation(err))
	require.NoFileExists(t, filepath.Join(scormRoot, "course-a", "chapter-2", "link"))
}

// Port of TestScormServingContainment.
func TestScormServingContainment(t *testing.T) {
	s := newScormStore(t)
	root := filepath.Join(s.site, "private", "scorm")
	require.NoError(t, os.MkdirAll(root, 0o755))
	require.True(t, s.isSafePath(filepath.Join(root, "c", "t", "index.html")))
	require.False(t, s.isSafePath(filepath.Join(root, "c", "t", "..", "..", "..", "..", "etc", "passwd")))
	link := filepath.Join(root, "evil-link")
	require.NoError(t, os.Symlink("/etc", link))
	require.False(t, s.isSafePath(filepath.Join(link, "passwd")))
}

// Port of TestScormManifestParsing.
func TestScormManifestParsing(t *testing.T) {
	ns := `xmlns:adlcp="http://www.adlnet.org/xsd/adlcp_rootv1p2"`
	write := func(xml string) string {
		dir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(dir, "imsmanifest.xml"), []byte(xml), 0o644))
		return dir
	}
	_, err := launchFile(write(`<?xml version="1.0"?>
<!DOCTYPE manifest [ <!ENTITY xxe SYSTEM "file:///etc/hostname"> ]>
<manifest ` + ns + `><resource adlcp:scormtype="sco" href="&xxe;"/></manifest>`))
	require.Error(t, err)

	entities := `<!ENTITY a "AAAAAAAAAA">` + "\n"
	prev := "a"
	for i := 1; i < 8; i++ {
		cur := string(rune('a' + i))
		entities += `<!ENTITY ` + cur + ` "` + strings.Repeat("&"+prev+";", 10) + `">` + "\n"
		prev = cur
	}
	start := time.Now()
	_, err = launchFile(write(`<?xml version="1.0"?>` + "\n<!DOCTYPE manifest [\n" + entities + "]>\n<manifest " + ns +
		`><resource adlcp:scormtype="sco" href="&` + prev + `;"/></manifest>`))
	require.Error(t, err)
	require.Less(t, time.Since(start), 5*time.Second)

	s := newScormStore(t)
	launch, err := launchFile(write(`<?xml version="1.0"?><manifest ` + ns + `><resource adlcp:scormtype="sco" href="../../../../../../../etc/passwd"/></manifest>`))
	require.NoError(t, err)
	require.NotEmpty(t, launch)
	require.False(t, s.isSafePath(launch))

	launch, err = launchFile(write(`<?xml version="1.0"?><manifest ` + ns + `><resource adlcp:scormType="sco" href="index.html"/></manifest>`))
	require.NoError(t, err)
	require.Equal(t, "index.html", filepath.Base(launch))
}

// Port of test_scorm_path_containment.py: TestScormExtractionStaysOneSegmentDeep.
func TestScormExtractionStaysOneSegmentDeep(t *testing.T) {
	s := newScormStore(t)
	p, err := s.extractPath("course-x", "Module/Intro")
	require.NoError(t, err)
	stored := s.scormURL(p).(string)
	require.NotEmpty(t, s.packageDir("private", "course-x", stored))
}
