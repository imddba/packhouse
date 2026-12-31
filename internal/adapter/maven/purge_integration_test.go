//go:build integration

package maven_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"testing"

	"example.com/packhouse/internal/testkit/apptest"
)

func TestPurgedVersionDisappearsAndCannotBeRedeployed(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	d := f.deployer
	d.deployFile("maven-releases/"+releaseJar, []byte("bad-jar"))
	d.deployFile("maven-releases/"+releasePom, pomFor("org.example", "lib", "1.0"))
	d.deployFile("maven-releases/org/example/lib/1.1/lib-1.1.jar", []byte("good-jar"))
	apptest.Contains(t, d.mustGet("maven-releases/"+libMeta).body, "<version>1.0</version>")

	body := map[string]any{"repository": "maven-releases", "target": "version", "package": "org.example:lib", "version": "1.0", "reason": "malicious build"}
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	status, data, _ := f.admin.Do(http.MethodPost, "/api/internal/purge", raw, http.Header{"Content-Type": {"application/json"}, "X-Pkg-Client": {"portal"}})
	expectStatus(t, "purge "+string(data), status, http.StatusOK)

	meta := d.mustGet("maven-releases/" + libMeta)
	if bytes.Contains(meta.body, []byte("<version>1.0</version>")) {
		t.Fatalf("purged version still in metadata: %s", meta.body)
	}
	apptest.Contains(t, meta.body, "<version>1.1</version>")
	expectStatus(t, "GET purged jar", f.anon.get("maven-releases/"+releaseJar).status, http.StatusNotFound)
	expectStatus(t, "GET purged jar through group", f.anon.get("maven-public/"+releaseJar).status, http.StatusNotFound)
	expectStatus(t, "redeploy purged version", d.put("maven-releases/"+releaseJar, []byte("fixed-jar")), http.StatusConflict)
	expectStatus(t, "redeploy purged pom", d.put("maven-releases/"+releasePom, pomFor("org.example", "lib", "1.0")), http.StatusConflict)
	d.mustPut("maven-releases/org/example/lib/1.2/lib-1.2.jar", []byte("fixed-jar"))
}
