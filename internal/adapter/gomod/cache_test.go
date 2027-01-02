package gomod

import "testing"

func TestCachedCoordinates(t *testing.T) {
	t.Parallel()
	a := &Adapter{}
	for _, p := range []string{"example.com/lib/@v/v1.2.3.mod", "example.com/lib/@v/v1.2.3.zip"} {
		co, ok := a.CachedCoordinates(p)
		if !ok || co.Package != "example.com/lib" || co.Version != "v1.2.3" || string(co.Metadata) != `{"module":"example.com/lib"}` {
			t.Fatalf("%q: %+v %v", p, co, ok)
		}
	}
	for _, p := range []string{"example.com/lib/@v/list", "example.com/lib/@v/v1.2.3.info", "example.com/lib/@latest", ""} {
		if co, ok := a.CachedCoordinates(p); ok {
			t.Errorf("%q: %+v", p, co)
		}
	}
}
