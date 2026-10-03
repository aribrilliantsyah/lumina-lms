package domain

import (
	"lms/internal/domain/shell"
)

// Areas are registered here, in dependency order. Every domain package adds
// one line to init() below. Keep this the only shared edit point.
func init() {
	add(shell.Register)
}
