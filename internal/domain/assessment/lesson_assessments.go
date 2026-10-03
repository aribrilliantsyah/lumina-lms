package assessment

import (
	"context"
	"encoding/json"
)

// Course Lesson.assessments (lesson_assessments.py) is synced by the lesson
// area; this file only reads EditorJS content for the progress endpoints.

// editorBlocks is utils.get_editorjs_blocks: fail soft on anything not EditorJS.
func editorBlocks(content string) []map[string]any {
	var data map[string]any
	if json.Unmarshal([]byte(content), &data) != nil {
		return nil
	}
	blocks, ok := data["blocks"].([]any)
	if !ok {
		return nil
	}
	var out []map[string]any
	for _, b := range blocks {
		m, ok := b.(map[string]any)
		if !ok {
			continue
		}
		if d, has := m["data"]; has {
			if _, ok := d.(map[string]any); !ok {
				continue
			}
		}
		out = append(out, m)
	}
	return out
}

func blockData(b map[string]any) map[string]any {
	d, _ := b["data"].(map[string]any)
	if d == nil {
		return map[string]any{}
	}
	return d
}

// assessmentFromLesson is api.get_assessment_from_lesson.
func (m *module) assessmentFromLesson(ctx context.Context, course, typ string) []any {
	q := m.p.Model.DB(ctx)
	rows, err := q.Query(ctx, `SELECT content FROM course_lesson WHERE course = $1 ORDER BY creation`, course)
	if err != nil {
		return nil
	}
	var contents []string
	for rows.Next() {
		var c *string
		if rows.Scan(&c) == nil && c != nil && *c != "" {
			contents = append(contents, *c)
		}
	}
	rows.Close()
	key := typ
	if typ == "program" {
		key = "exercise"
	}
	out := []any{}
	for _, c := range contents {
		for _, b := range editorBlocks(c) {
			if t, _ := b["type"].(string); t == typ {
				out = append(out, blockData(b)[key])
			}
		}
	}
	return out
}

