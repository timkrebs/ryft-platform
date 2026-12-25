package controls

import (
	"net/http"
	"slices"
)

// Mux is a ServeMux that remembers every pattern registered on it, so that a service's test can walk its routes
// and fail on one its Table does not classify.
type Mux struct {
	*http.ServeMux
	patterns []string
}

// NewMux is an empty Mux.
func NewMux() *Mux { return &Mux{ServeMux: http.NewServeMux()} }

// Handle registers handler for pattern, as http.ServeMux.Handle does.
func (m *Mux) Handle(pattern string, handler http.Handler) {
	m.ServeMux.Handle(pattern, handler)
	m.patterns = append(m.patterns, pattern)
}

// HandleFunc registers handler for pattern, as http.ServeMux.HandleFunc does.
func (m *Mux) HandleFunc(pattern string, handler func(http.ResponseWriter, *http.Request)) {
	m.ServeMux.HandleFunc(pattern, handler)
	m.patterns = append(m.patterns, pattern)
}

// Patterns is every pattern registered, in order.
func (m *Mux) Patterns() []string { return slices.Clone(m.patterns) }

// Lookup is a request's pattern among patterns (several muxes' routes, which must not collide): what the routes'
// own mux will match, before it runs. "" when none matches.
func Lookup(patterns ...string) func(*http.Request) string {
	idx := http.NewServeMux()
	for _, p := range patterns {
		idx.Handle(p, http.NotFoundHandler())
	}
	return func(r *http.Request) string {
		_, p := idx.Handler(r)
		return p
	}
}
