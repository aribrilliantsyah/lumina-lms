package all_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"lms/internal/apptest"
	"lms/internal/compat"
	"lms/internal/domain/all"
)

// The full app boots, every registered method is in the inventory, and guest
// methods match the inventory's guest column.
func TestAllAreasRegister(t *testing.T) {
	env := apptest.New(t, all.Areas()...)
	inv := map[string]compat.InventoryRow{}
	for _, r := range compat.Inventory() {
		inv[r.Method] = r
	}
	for _, n := range env.P.Methods.Names() {
		_, ok := inv[n]
		require.True(t, ok, "method %s missing from inventory.tsv", n)
	}
	for _, n := range env.P.Methods.Guest() {
		require.Equal(t, "guest", inv[n].Access, "guest method %s not guest in inventory", n)
	}
}

// Coverage report: lists inventoried methods that are not implemented yet.
func TestInventoryCoverage(t *testing.T) {
	env := apptest.New(t, all.Areas()...)
	have := map[string]bool{}
	for _, n := range env.P.Methods.Names() {
		have[n] = true
	}
	missing := 0
	for _, r := range compat.Inventory() {
		if !have[r.Method] {
			missing++
			t.Logf("not implemented: %s %s", r.Phase, r.Method)
		}
	}
	t.Logf("implemented %d / %d", len(compat.Inventory())-missing, len(compat.Inventory()))
}
