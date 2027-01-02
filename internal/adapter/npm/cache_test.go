package npm

import "testing"

func TestCachedCoordinates(t *testing.T) {
	t.Parallel()
	a := &Adapter{}
	co, ok := a.CachedCoordinates("@acme/widget/-/widget-1.2.3.tgz")
	if !ok || co.Package != "@acme/widget" || co.Namespace != "@acme" || co.Version != "1.2.3" {
		t.Fatalf("scoped: %+v %v", co, ok)
	}
	co, ok = a.CachedCoordinates("left-pad/-/left-pad-1.0.0-beta.1.tgz")
	if !ok || co.Package != "left-pad" || co.Namespace != "" || co.Version != "1.0.0-beta.1" {
		t.Fatalf("unscoped: %+v %v", co, ok)
	}
	for _, p := range []string{"left-pad", "left-pad/-/other-1.0.0.tgz", "left-pad/-/left-pad-.tgz", "left-pad/-/left-pad-1.0.0.zip", ""} {
		if co, ok := a.CachedCoordinates(p); ok {
			t.Errorf("%q: %+v", p, co)
		}
	}
}
