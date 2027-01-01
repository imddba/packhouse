package app

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"example.com/packhouse/internal/api/gen"
	"example.com/packhouse/internal/format"
	"example.com/packhouse/internal/model"
)

func TestEveryFormatHasACompleteModule(t *testing.T) {
	t.Parallel()
	r, err := format.NewRegistry(formatModules(formatDeps{})...)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Check(model.Formats()); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(r.Formats(), model.Formats()) {
		t.Fatalf("registered %v, model lists %v", r.Formats(), model.Formats())
	}
}

func TestEveryFormatWithSettingsIsInTheAPISpec(t *testing.T) {
	t.Parallel()
	members := map[string]bool{}
	typ := reflect.TypeOf(gen.FormatSettings{})
	for i := range typ.NumField() {
		name, _, _ := strings.Cut(typ.Field(i).Tag.Get("json"), ",")
		members[name] = true
	}
	for _, m := range formatModules(formatDeps{}) {
		if _, ok := m.(format.Settings); ok && !members[string(m.Format())] {
			t.Errorf("FormatSettings in api/openapi.yaml has no %q member", m.Format())
		}
	}
}

func TestBootstrapParamsAndCommandsAreUnique(t *testing.T) {
	t.Parallel()
	keys, flags := map[string]bool{}, map[string]bool{}
	for _, p := range BootstrapParams() {
		if !slices.Contains(model.Formats(), p.Format) || p.Name == "" || p.Usage == "" {
			t.Errorf("param %+v is incomplete", p)
		}
		if keys[p.Key()] || flags[p.Flag] {
			t.Errorf("param %+v is declared twice", p)
		}
		keys[p.Key()], flags[p.Flag] = true, true
	}
	names := map[string]bool{}
	for _, c := range FormatCommands() {
		if names[c.Name()] || slices.Contains([]string{"serve", "migrate", "bootstrap", "config-reference"}, c.Name()) {
			t.Errorf("command %s clashes", c.Name())
		}
		names[c.Name()] = true
	}
}

func TestFormatParamsSelectsOneFormat(t *testing.T) {
	t.Parallel()
	got := formatParams(map[string]string{"go.upstream": "u", "go.sumdb_url": "s", "maven.upstream": "m", "gopher": "x"}, "go")
	if len(got) != 2 || got["upstream"] != "u" || got["sumdb_url"] != "s" {
		t.Fatalf("formatParams = %v", got)
	}
}
