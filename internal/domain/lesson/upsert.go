package lesson

import (
	"context"

	"lms/internal/compat"
	"lms/internal/document"
	"lms/internal/domain/access"
	"lms/internal/platform"
	"lms/internal/store"
)

// upsertChapter ports api.upsert_chapter.
func upsertChapter(p *platform.Platform, s *scormStore) compat.Handler {
	return inTx(p, func(ctx context.Context, q store.DB, user string, a compat.Args) (any, error) {
		title, err := requiredStr(a, "title", "title must be a string")
		if err != nil {
			return nil, err
		}
		course, err := requiredStr(a, "course", "course must be a string")
		if err != nil {
			return nil, err
		}
		name, err := strArg(a, "name", "name must be a string")
		if err != nil {
			return nil, err
		}
		if !access.CanModifyCourse(ctx, q, course, user) {
			return nil, compat.Permission("You do not have permission to modify this chapter.")
		}
		isScorm := a.Bool("is_scorm_package")
		values := document.Doc{"title": title, "course": course, "is_scorm_package": b2i(isScorm)}

		chapter := name
		if name != "" {
			if !exists(ctx, q, `SELECT 1 FROM course_chapter WHERE name = $1`, name) {
				return nil, compat.NotFound("Course Chapter %s not found", name)
			}
		} else if isScorm {
			d := values.Clone()
			d["doctype"] = "Course Chapter"
			created, err := p.Model.Insert(ctx, d)
			if err != nil {
				return nil, err
			}
			chapter = created.Name()
		}

		if isScorm {
			pkg := map[string]any{}
			if a.Has("scorm_package") {
				if err := a.JSON("scorm_package", &pkg); err != nil {
					return nil, compat.Validation("scorm_package must be an object")
				}
			}
			pkgName, isStr := pkg["name"].(string)
			if pkg["name"] == nil || pkg["name"] == "" {
				return nil, compat.Validation("Please attach a SCORM package before saving this chapter.")
			}
			if !isStr {
				return nil, compat.Validation("scorm_package name must be a string")
			}
			stored, err := storedScormValues(ctx, q, name, pkgName)
			if err != nil {
				return nil, err
			}
			if stored != nil {
				for k, v := range stored {
					values[k] = v
				}
				values["scorm_package"] = nil
			} else {
				extracted, err := s.extractFromFile(ctx, q, course, chapter, pkgName)
				if err != nil {
					return nil, err
				}
				manifest := manifestFile(extracted)
				launch, err := launchFile(extracted)
				if err != nil {
					return nil, err
				}
				values["scorm_package"] = pkgName
				values["scorm_package_path"] = s.scormURL(extracted)
				values["manifest_file"] = s.scormURL(manifest)
				values["launch_file"] = s.scormURL(launch)
			}
		}

		if chapter != "" {
			if _, err := p.Model.Update(ctx, "Course Chapter", chapter, values); err != nil {
				return nil, err
			}
		} else {
			d := values.Clone()
			d["doctype"] = "Course Chapter"
			created, err := p.Model.Insert(ctx, d)
			if err != nil {
				return nil, err
			}
			chapter = created.Name()
		}

		if name == "" {
			if _, err := p.Model.Insert(ctx, document.Doc{"doctype": "Chapter Reference", "parent": course,
				"parenttype": "LMS Course", "parentfield": "chapters", "chapter": chapter}); err != nil {
				return nil, err
			}
		}
		if isScorm && count(ctx, q, `SELECT count(*) FROM lesson_reference WHERE parent = $1`, chapter) == 0 {
			if _, err := addLesson(ctx, p, q, user, title, chapter, course, 1); err != nil {
				return nil, err
			}
		}
		out, err := p.Store.Get(ctx, q, "Course Chapter", chapter)
		if err != nil {
			return nil, err
		}
		out["doctype"] = "Course Chapter"
		return out, nil
	})
}

func requiredStr(a compat.Args, key, msg string) (string, error) {
	s, ok := a[key].(string)
	if !ok {
		return "", compat.Validation("%s", msg)
	}
	return s, nil
}

// storedScormValues ports api._stored_scorm_values.
func storedScormValues(ctx context.Context, q store.DB, name, posted string) (document.Doc, error) {
	if name == "" || exists(ctx, q, `SELECT 1 FROM file WHERE name = $1`, posted) {
		return nil, nil
	}
	row, err := queryMap(ctx, q, `SELECT scorm_package, scorm_package_path, manifest_file, launch_file FROM course_chapter WHERE name = $1`, name)
	if err != nil || row == nil || row.Str("scorm_package_path") == "" || row.Str("scorm_package") != posted {
		return nil, err
	}
	return row, nil
}

func (s *scormStore) extractFromFile(ctx context.Context, q store.DB, course, chapter, fileName string) (string, error) {
	url := scalar(ctx, q, `SELECT file_url FROM file WHERE name = $1`, fileName)
	if url == "" {
		return "", compat.NotFound("File %s not found", fileName)
	}
	path := s.files.PathFor(url)
	if path == "" {
		return "", compat.Validation("Invalid SCORM package")
	}
	return s.extract(course, chapter, path)
}
