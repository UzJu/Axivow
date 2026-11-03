// Package protocol extracts text from provider request bodies.
package protocol

import (
	"fmt"
	"strings"
)

type TextField struct {
	Path  string
	Value string
}

type Extractor interface {
	Name() string
	Match(host, path string) bool
	ExtractRequest(body []byte) ([]TextField, error)
}

type Registry struct {
	extractors []Extractor
}

func NewRegistry() *Registry { return &Registry{} }

func (r *Registry) Register(e Extractor) { r.extractors = append(r.extractors, e) }

func (r *Registry) For(host, path string) (Extractor, bool) {
	for _, e := range r.extractors {
		if e.Match(host, path) {
			return e, true
		}
	}
	return nil, false
}

// DefaultRegistry returns extractors for the supported protocols.
func DefaultRegistry() *Registry {
	r := NewRegistry()
	r.Register(OpenAI{})
	r.Register(Anthropic{})
	r.Register(Responses{})
	return r
}

func hasPath(path string, suffixes ...string) bool {
	p := strings.TrimSuffix(path, "/")
	for _, s := range suffixes {
		if strings.HasSuffix(p, s) {
			return true
		}
	}
	return false
}

func lookupField(fields []TextField, path string) (string, bool) {
	for _, f := range fields {
		if f.Path == path {
			return f.Value, true
		}
	}
	return "", false
}

var _ = fmt.Sprintf
