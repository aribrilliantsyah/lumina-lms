package community_test

import "lms/internal/store"

func storeQuery(doctype, field string, value any) store.ListQuery {
	return store.ListQuery{Doctype: doctype, Filters: store.Eq(map[string]any{field: value})}
}
