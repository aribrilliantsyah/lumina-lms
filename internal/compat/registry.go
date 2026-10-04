package compat

import (
	"bufio"
	"embed"
	"log/slog"
	"net/http"
	"sort"
	"strings"
	"sync"

	"github.com/labstack/echo/v5"

	"lms/internal/actor"
)

//go:embed inventory.tsv
var inventoryFS embed.FS

// Handler implements a whitelisted method.
type Handler func(c *echo.Context, a Args) (any, error)

// Method is a registered whitelisted method.
type Method struct {
	Name       string
	Handler    Handler
	AllowGuest bool
	// Methods restricts HTTP methods (default GET and POST).
	Methods []string
	// Raw handlers write the response themselves and return nil.
	Raw bool
}

// Registry holds whitelisted methods.
type Registry struct {
	mu sync.RWMutex
	m  map[string]Method
}

// NewRegistry returns an empty registry.
func NewRegistry() *Registry { return &Registry{m: map[string]Method{}} }

// Register adds a method; duplicates panic.
func (r *Registry) Register(m Method) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, dup := r.m[m.Name]; dup {
		panic("duplicate method " + m.Name)
	}
	r.m[m.Name] = m
}

// Add is shorthand for an auth-only method.
func (r *Registry) Add(name string, h Handler) { r.Register(Method{Name: name, Handler: h}) }

// AddGuest is shorthand for a guest-allowed method.
func (r *Registry) AddGuest(name string, h Handler) {
	r.Register(Method{Name: name, Handler: h, AllowGuest: true})
}

// Get returns a method.
func (r *Registry) Get(name string) (Method, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	m, ok := r.m[name]
	return m, ok
}

// Names returns all registered method names, sorted.
func (r *Registry) Names() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]string, 0, len(r.m))
	for k := range r.m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Guest returns guest-allowed method names, sorted.
func (r *Registry) Guest() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	var out []string
	for k, m := range r.m {
		if m.AllowGuest {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

// InventoryRow is a row of inventory.tsv.
type InventoryRow struct{ Phase, Access, Caller, Method string }

// Inventory returns the method inventory.
func Inventory() []InventoryRow {
	f, err := inventoryFS.Open("inventory.tsv")
	if err != nil {
		return nil
	}
	defer f.Close()
	var out []InventoryRow
	sc := bufio.NewScanner(f)
	first := true
	for sc.Scan() {
		if first {
			first = false
			continue
		}
		p := strings.Split(sc.Text(), "\t")
		if len(p) == 4 {
			out = append(out, InventoryRow{p[0], p[1], p[2], p[3]})
		}
	}
	return out
}

func inventoryPhase(name string) string {
	for _, r := range Inventory() {
		if r.Method == name {
			return r.Phase
		}
	}
	return ""
}

// Handler returns the Echo handler for /api/method/:name.
func (r *Registry) Handler(dev bool) echo.HandlerFunc {
	return func(c *echo.Context) error {
		name := c.Param("name")
		m, ok := r.Get(name)
		if !ok {
			if ph := inventoryPhase(name); ph != "" {
				return WriteError(c, NotImplemented("%s is planned for %s", name, ph), dev)
			}
			return WriteError(c, NotFound("Method %s not found", name), dev)
		}
		methods := m.Methods
		if len(methods) == 0 {
			methods = []string{http.MethodGet, http.MethodPost}
		}
		okMethod := false
		for _, hm := range methods {
			if hm == c.Request().Method {
				okMethod = true
			}
		}
		if !okMethod {
			return WriteError(c, &Error{ExcType: "PermissionError", Status: 405, Messages: []string{"Method not allowed"}}, dev)
		}
		if actor.From(c.Request().Context()).IsGuest() && !m.AllowGuest {
			return WriteError(c, Authentication("Not permitted"), dev)
		}
		args, err := ParseArgs(c)
		if err != nil {
			return WriteError(c, err, dev)
		}
		res, err := m.Handler(c, args)
		if err != nil {
			if _, ok := err.(*Error); !ok {
				slog.ErrorContext(c.Request().Context(), "method failed", "api_method", name, "err", err)
			}
			return WriteError(c, err, dev)
		}
		if m.Raw {
			return nil
		}
		return WriteMessage(c, res)
	}
}
