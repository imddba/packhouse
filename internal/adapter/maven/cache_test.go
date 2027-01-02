package maven

import "testing"

func TestCachedCoordinates(t *testing.T) {
	t.Parallel()
	a := &Adapter{}
	co, ok := a.CachedCoordinates("org/x/lib/1.0/lib-1.0.jar")
	if !ok || co.Package != "org.x:lib" || co.Namespace != "org.x" || co.Version != "1.0" || string(co.Metadata) != `{"artifact_id":"lib","group_id":"org.x"}` {
		t.Fatalf("jar: %+v %v", co, ok)
	}
	for _, p := range []string{"org/x/lib/maven-metadata.xml", "org/x/lib/1.0/lib-1.0.jar.sha1", "lib", ""} {
		if co, ok := a.CachedCoordinates(p); ok {
			t.Errorf("%q: %+v", p, co)
		}
	}
}
