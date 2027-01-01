package format

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/model"
)

type Registry struct {
	modules  []Module
	byFormat map[model.Format]Module
	byNexus  map[string]Module
}

func NewRegistry(modules ...Module) (*Registry, error) {
	r := &Registry{byFormat: map[model.Format]Module{}, byNexus: map[string]Module{}}
	if err := r.Register(modules...); err != nil {
		return nil, err
	}
	return r, nil
}

func (r *Registry) Register(modules ...Module) error {
	for _, m := range modules {
		f := m.Format()
		if f == "" {
			return errors.New("format module without a format name")
		}
		if _, dup := r.byFormat[f]; dup {
			return fmt.Errorf("format %s is registered twice", f)
		}
		if n, ok := m.(NexusFormats); ok {
			for _, name := range n.NexusFormats() {
				if other, dup := r.byNexus[name]; dup {
					return fmt.Errorf("nexus format %s is claimed by %s and %s", name, other.Format(), f)
				}
				r.byNexus[name] = m
			}
		}
		r.byFormat[f] = m
		r.modules = append(r.modules, m)
	}
	return nil
}

func (r *Registry) Formats() []model.Format {
	out := make([]model.Format, 0, len(r.modules))
	for _, m := range r.modules {
		out = append(out, m.Format())
	}
	return out
}

func (r *Registry) Modules() []Module {
	return slices.Clone(r.modules)
}

func (r *Registry) Module(f model.Format) (Module, bool) {
	if r == nil {
		return nil, false
	}
	m, ok := r.byFormat[f]
	return m, ok
}

func Capability[T any](r *Registry, f model.Format) (T, bool) {
	var zero T
	m, ok := r.Module(f)
	if !ok {
		return zero, false
	}
	c, ok := m.(T)
	return c, ok
}

type Requirement struct {
	Name string
	Has  func(Module) bool
}

func has[T any](m Module) bool {
	_, ok := m.(T)
	return ok
}

var Required = []Requirement{
	{"Protocol", has[Protocol]},
	{"Importer", has[Importer]},
	{"Versions", has[Versions]},
	{"Settings", has[Settings]},
	{"PortalUpload", has[PortalUpload]},
	{"Defaults", has[Defaults]},
	{"Details", has[Details]},
}

func (r *Registry) Check(formats []model.Format) error {
	var errs []error
	for _, f := range formats {
		m, ok := r.Module(f)
		if !ok {
			errs = append(errs, fmt.Errorf("format %s has no registered module", f))
			continue
		}
		for _, req := range Required {
			if !req.Has(m) {
				errs = append(errs, fmt.Errorf("format %s module %s does not implement %s", f, reflect.TypeOf(m), req.Name))
			}
		}
	}
	for _, m := range r.modules {
		if !slices.Contains(formats, m.Format()) {
			errs = append(errs, fmt.Errorf("format %s is registered but not listed in model.Formats", m.Format()))
		}
	}
	return errors.Join(errs...)
}

func (r *Registry) NormalizeNamespacePrefix(f model.Format, prefix string) (string, error) {
	ns, ok := Capability[Namespaces](r, f)
	if !ok {
		return "", apperr.New(apperr.Invalid, "namespaces are not supported for the "+string(f)+" format")
	}
	return ns.NormalizeNamespacePrefix(prefix)
}

func (r *Registry) NamespacePathPrefix(f model.Format, prefix string) string {
	ns, ok := Capability[Namespaces](r, f)
	if !ok || prefix == "" {
		return ""
	}
	return ns.NamespacePathPrefix(prefix)
}

func (r *Registry) SameNameShieldDefault(f model.Format) bool {
	g, ok := Capability[GroupRules](r, f)
	return ok && g.SameNameShieldDefault()
}

func (r *Registry) LegacySettings(f model.Format, config json.RawMessage) json.RawMessage {
	s, ok := Capability[Settings](r, f)
	if !ok {
		return nil
	}
	return s.LegacySettings(config)
}

func (r *Registry) NexusModule(nexusFormat string) (Module, bool) {
	if r == nil {
		return nil, false
	}
	m, ok := r.byNexus[nexusFormat]
	return m, ok
}
