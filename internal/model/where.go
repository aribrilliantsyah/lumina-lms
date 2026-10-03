package model

import (
	sq "github.com/Masterminds/squirrel"
)

func andWhere(a, b sq.Sqlizer) sq.Sqlizer {
	if a == nil {
		return b
	}
	if b == nil {
		return a
	}
	return sq.And{a, b}
}
