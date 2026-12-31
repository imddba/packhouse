//go:build integration

package maven_test

import (
	"bytes"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"example.com/packhouse/internal/testkit/apptest"
)

const (
	releaseDir = "org/example/lib/1.0/"
	releaseJar = releaseDir + "lib-1.0.jar"
	releasePom = releaseDir + "lib-1.0.pom"
	libMeta    = "org/example/lib/maven-metadata.xml"
)

func TestDeployReleaseThenResolveLikeMaven(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	d := f.deployer
	jar := []byte("PK-release-jar-content-1.0")
	pom := pomFor("org.example", "lib", "1.0")
	d.deployFile("maven-releases/"+releaseJar, jar)
	d.deployFile("maven-releases/"+releasePom, pom)
	d.deployFile("maven-releases/"+libMeta, clientMetadata("org.example", "lib", "1.0"))

	meta := d.mustGet("maven-releases/" + libMeta)
	apptest.Contains(t, meta.body, "<release>1.0</release>")
	apptest.Contains(t, meta.body, "<latest>1.0</latest>")
	if meta.header.Get("Content-Type") != "application/xml" || meta.header.Get("Cache-Control") != "no-cache" {
		t.Errorf("metadata headers = %v", meta.header)
	}
	for algo, sum := range map[string]string{"sha1": sha1Hex(meta.body), "md5": md5Hex(meta.body), "sha256": sha256Hex(meta.body), "sha512": sha512Hex(meta.body)} {
		if got := string(d.mustGet("maven-releases/" + libMeta + "." + algo).body); got != sum {
			t.Errorf("metadata %s = %q, want %q", algo, got, sum)
		}
	}
	if r := d.getWith("maven-releases/"+libMeta, "If-None-Match", meta.header.Get("ETag")); r.status != http.StatusNotModified {
		t.Errorf("metadata conditional GET status %d", r.status)
	}
	if r := d.head("maven-releases/" + libMeta); r.status != http.StatusOK || len(r.body) != 0 || r.header.Get("Content-Length") != strconv.Itoa(len(meta.body)) {
		t.Errorf("metadata HEAD = %d %q %v", r.status, r.body, r.header)
	}

	got := f.anon.mustGet("maven-releases/" + releaseJar)
	if !bytes.Equal(got.body, jar) {
		t.Fatalf("jar body = %q", got.body)
	}
	h := got.header
	if h.Get("Content-Type") != "application/java-archive" || !strings.Contains(h.Get("Cache-Control"), "immutable") ||
		h.Get("Accept-Ranges") != "bytes" || h.Get("ETag") != `"`+sha1Hex(jar)+`"` || h.Get("Last-Modified") == "" {
		t.Errorf("jar headers = %v", h)
	}
	for algo, sum := range map[string]string{"sha1": sha1Hex(jar), "md5": md5Hex(jar), "sha256": sha256Hex(jar), "sha512": sha512Hex(jar)} {
		r := f.anon.mustGet("maven-releases/" + releaseJar + "." + algo)
		if string(r.body) != sum || !strings.Contains(r.header.Get("Cache-Control"), "immutable") {
			t.Errorf("jar %s = %q %v", algo, r.body, r.header)
		}
	}
	if r := f.anon.head("maven-releases/" + releaseJar); r.status != http.StatusOK || len(r.body) != 0 || r.header.Get("Content-Length") != strconv.Itoa(len(jar)) {
		t.Errorf("jar HEAD = %d %v", r.status, r.header)
	}
	if r := f.anon.getWith("maven-releases/"+releaseJar, "If-None-Match", h.Get("ETag")); r.status != http.StatusNotModified || len(r.body) != 0 {
		t.Errorf("jar conditional GET = %d", r.status)
	}
	r := f.anon.getWith("maven-releases/"+releaseJar, "Range", "bytes=2-5")
	if r.status != http.StatusPartialContent || string(r.body) != string(jar[2:6]) || r.header.Get("Content-Range") != "bytes 2-5/"+strconv.Itoa(len(jar)) {
		t.Errorf("range = %d %q %v", r.status, r.body, r.header)
	}
	r = f.anon.getWith("maven-releases/"+releaseJar, "Range", "bytes=3-")
	if r.status != http.StatusPartialContent || string(r.body) != string(jar[3:]) || r.header.Get("Content-Length") != strconv.Itoa(len(jar)-3) {
		t.Errorf("open range = %d %q %v", r.status, r.body, r.header)
	}
	r = f.anon.getWith("maven-releases/"+releaseJar, "Range", "bytes=4-100000")
	if r.status != http.StatusPartialContent || r.header.Get("Content-Range") != "bytes 4-"+strconv.Itoa(len(jar)-1)+"/"+strconv.Itoa(len(jar)) {
		t.Errorf("clamped range = %d %v", r.status, r.header)
	}
	if r := f.anon.get("maven-releases/" + releasePom); r.status != http.StatusOK || r.header.Get("Content-Type") != "application/xml" {
		t.Errorf("pom = %d %v", r.status, r.header)
	}

	expectStatus(t, "redeploy release jar", d.put("maven-releases/"+releaseJar, []byte("changed")), http.StatusConflict)
	if r := f.anon.get("maven-releases/" + releaseJar); !bytes.Equal(r.body, jar) {
		t.Errorf("jar changed after rejected redeploy: %q", r.body)
	}

	jar11 := []byte("PK-release-jar-content-1.1")
	d.deployFile("maven-releases/org/example/lib/1.1/lib-1.1.jar", jar11)
	d.deployFile("maven-releases/org/example/lib/1.1/lib-1.1.pom", pomFor("org.example", "lib", "1.1"))
	d.deployFile("maven-releases/"+libMeta, clientMetadata("org.example", "lib", "1.0", "1.1"))
	meta = d.mustGet("maven-releases/" + libMeta)
	apptest.Contains(t, meta.body, "<version>1.0</version>")
	apptest.Contains(t, meta.body, "<release>1.1</release>")

	group := f.anon.mustGet("maven-public/" + libMeta)
	apptest.Contains(t, group.body, "<version>1.0</version>")
	apptest.Contains(t, group.body, "<version>1.1</version>")
	if got := string(f.anon.mustGet("maven-public/" + libMeta + ".sha1").body); got != sha1Hex(group.body) {
		t.Errorf("group metadata sha1 = %q", got)
	}
	if r := f.anon.mustGet("maven-public/" + releaseJar); !bytes.Equal(r.body, jar) {
		t.Errorf("group jar = %q", r.body)
	}
	if got := string(f.anon.mustGet("maven-public/" + releaseJar + ".sha1").body); got != sha1Hex(jar) {
		t.Errorf("group jar sha1 = %q", got)
	}

	for _, p := range []string{
		"maven-releases/org/example/lib/9.9/lib-9.9.jar",
		"maven-releases/org/example/lib/9.9/lib-9.9.jar.sha1",
		"maven-releases/org/example/missing/maven-metadata.xml",
		"maven-releases/org/example/missing/maven-metadata.xml.sha1",
		"maven-public/org/example/lib/9.9/lib-9.9.jar.sha1",
	} {
		expectStatus(t, "GET "+p, f.anon.get(p).status, http.StatusNotFound)
	}
}

func TestDeployThroughGroupWriteMember(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	jar := []byte("written-through-group")
	f.deployer.deployFile("maven-public/org/example/viagroup/1.0/viagroup-1.0.jar", jar)
	if r := f.anon.mustGet("maven-releases/org/example/viagroup/1.0/viagroup-1.0.jar"); !bytes.Equal(r.body, jar) {
		t.Errorf("write member content = %q", r.body)
	}
	expectStatus(t, "PUT to proxy", f.deployer.put("maven-central/org/example/x/1.0/x-1.0.jar", jar), http.StatusMethodNotAllowed)
	expectStatus(t, "DELETE via group", f.deployer.del("maven-public/org/example/viagroup/1.0/viagroup-1.0.jar"), http.StatusMethodNotAllowed)
}

func TestDirectoryListings(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.deployer.deployFile("maven-releases/"+releaseJar, []byte("jar"))
	f.deployer.deployFile("maven-releases/org/example/lib/1.1/lib-1.1.jar", []byte("jar11"))
	f.upstream.PutWithSHA1("org/example/lib/0.9/lib-0.9.jar", []byte("upstream-jar"))
	f.anon.mustGet("maven-public/org/example/lib/0.9/lib-0.9.jar")

	root := f.anon.mustGet("maven-releases/")
	if root.header.Get("Content-Type") != "text/html; charset=utf-8" {
		t.Errorf("listing content type = %q", root.header.Get("Content-Type"))
	}
	apptest.Contains(t, root.body, `href="org/"`)
	lib := f.anon.mustGet("maven-releases/org/example/lib/")
	apptest.Contains(t, lib.body, `href="1.0/"`)
	apptest.Contains(t, lib.body, `href="../"`)
	files := f.anon.mustGet("maven-releases/org/example/lib/1.0/")
	apptest.Contains(t, files.body, `href="lib-1.0.jar"`)

	proxy := f.anon.mustGet("maven-central/org/example/lib/")
	apptest.Contains(t, proxy.body, `href="0.9/"`)
	proxyRoot := f.anon.mustGet("maven-central/")
	apptest.Contains(t, proxyRoot.body, `href="org/"`)
	group := f.anon.mustGet("maven-public/org/example/lib/")
	for _, v := range []string{"0.9/", "1.0/", "1.1/"} {
		apptest.Contains(t, group.body, `href="`+v+`"`)
	}
	if r := f.anon.head("maven-public/org/example/lib/"); r.status != http.StatusOK || len(r.body) != 0 {
		t.Errorf("HEAD listing = %d %q", r.status, r.body)
	}
	expectStatus(t, "missing directory", f.anon.get("maven-releases/org/nothing/").status, http.StatusNotFound)
	if r := f.anon.get("maven-releases/?cursor=bogus"); r.status >= 500 {
		t.Errorf("bogus cursor status %d", r.status)
	}
}

func TestChecksumUploadVerification(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	d := f.deployer
	jar := []byte("checksum-verified-jar")
	d.mustPut("maven-releases/"+releaseJar, jar)
	expectStatus(t, "wrong sha1", d.put("maven-releases/"+releaseJar+".sha1", []byte("0000000000000000000000000000000000000000")), http.StatusBadRequest)
	expectStatus(t, "GET after mismatch", f.anon.get("maven-releases/"+releaseJar).status, http.StatusNotFound)

	d.mustPut("maven-releases/"+releaseJar, jar)
	d.mustPut("maven-releases/"+releaseJar+".sha1", []byte(strings.ToUpper(sha1Hex(jar))+"  lib-1.0.jar\n"))
	d.mustPut("maven-releases/"+releaseJar+".sha256", []byte(sha256Hex(jar)))
	d.mustPut("maven-releases/"+releaseJar+".sha512", []byte(sha512Hex(jar)))
	expectStatus(t, "wrong md5", d.put("maven-releases/"+releaseJar+".md5", []byte("ffffffffffffffffffffffffffffffff")), http.StatusBadRequest)
	expectStatus(t, "GET after md5 mismatch", f.anon.get("maven-releases/"+releaseJar).status, http.StatusNotFound)
	d.mustPut("maven-releases/org/example/lib/2.0/lib-2.0.jar.sha1", []byte(sha1Hex(jar)))
}

func TestWriteRequiresAuthentication(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	jar := []byte("auth-jar")
	r := f.anon.do(http.MethodPut, "maven-releases/"+releaseJar, jar, nil)
	if r.status != http.StatusUnauthorized || r.header.Get("WWW-Authenticate") != `Basic realm="packhouse"` {
		t.Fatalf("anonymous PUT = %d %v", r.status, r.header)
	}
	r = f.as("pkg_not-a-real-token").do(http.MethodPut, "maven-releases/"+releaseJar, jar, nil)
	if r.status != http.StatusUnauthorized || r.header.Get("WWW-Authenticate") == "" {
		t.Fatalf("bad token PUT = %d %v", r.status, r.header)
	}
	readOnly := f.as(f.admin.CreateToken("reader", []string{"read"}, nil))
	expectStatus(t, "read-only token PUT", readOnly.put("maven-releases/"+releaseJar, jar), http.StatusForbidden)
	expectStatus(t, "read-only token DELETE", readOnly.del("maven-releases/"+releaseJar), http.StatusForbidden)

	bearer := f.env.TokenClient(t, f.deployer.secret)
	expectStatus(t, "bearer PUT", bearer.Put("/repository/maven-releases/"+releaseJar, jar), http.StatusCreated)
	expectStatus(t, "session PUT", f.admin.Put("/repository/maven-releases/"+releasePom, pomFor("org.example", "lib", "1.0")), http.StatusCreated)
	if status, body := f.env.Client(t).Get("/repository/maven-releases/" + releaseJar); status != http.StatusOK || !bytes.Equal(body, jar) {
		t.Errorf("anonymous read of public repo = %d %q", status, body)
	}
}

func TestSnapshotDeployAndResolve(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	d := f.deployer
	dir := "maven-snapshots/org/example/lib/1.0-SNAPSHOT/"
	jar1 := []byte("snapshot-build-1")
	d.deployFile(dir+"lib-1.0-20260601.120000-1.jar", jar1)
	d.deployFile(dir+"lib-1.0-20260601.120000-1.pom", pomFor("org.example", "lib", "1.0-SNAPSHOT"))
	d.deployFile(dir+"maven-metadata.xml", []byte("<metadata><version>1.0-SNAPSHOT</version></metadata>"))
	d.deployFile("maven-snapshots/"+libMeta, clientMetadata("org.example", "lib", "1.0-SNAPSHOT"))

	f.clock.Advance(time.Minute)
	jar2 := []byte("snapshot-build-2")
	d.deployFile(dir+"lib-1.0-20260601.120100-2.jar", jar2)
	d.deployFile(dir+"lib-1.0-20260601.120100-2.pom", pomFor("org.example", "lib", "1.0-SNAPSHOT"))
	d.deployFile(dir+"lib-1.0-20260601.120100-2-sources.jar", []byte("sources"))

	vmeta := d.mustGet(dir + "maven-metadata.xml")
	for _, want := range []string{
		"<version>1.0-SNAPSHOT</version>", "<timestamp>20260601.120100</timestamp>", "<buildNumber>2</buildNumber>",
		"<value>1.0-20260601.120100-2</value>", "<classifier>sources</classifier>", "<lastUpdated>20260601120100</lastUpdated>",
	} {
		apptest.Contains(t, vmeta.body, want)
	}
	if got := string(d.mustGet(dir + "maven-metadata.xml.sha1").body); got != sha1Hex(vmeta.body) {
		t.Errorf("snapshot metadata sha1 = %q", got)
	}
	ameta := d.mustGet("maven-snapshots/" + libMeta)
	apptest.Contains(t, ameta.body, "<latest>1.0-SNAPSHOT</latest>")
	if strings.Contains(string(ameta.body), "<release>") {
		t.Errorf("snapshot-only metadata has a release:\n%s", ameta.body)
	}

	r := f.anon.mustGet(dir + "lib-1.0-20260601.120100-2.jar")
	if !bytes.Equal(r.body, jar2) || r.header.Get("Cache-Control") != "no-cache" {
		t.Errorf("snapshot jar = %q %v", r.body, r.header)
	}
	if r := f.anon.mustGet(dir + "lib-1.0-20260601.120100-2.jar.sha1"); r.header.Get("Cache-Control") != "no-cache" {
		t.Errorf("snapshot checksum cache = %q", r.header.Get("Cache-Control"))
	}

	group := f.anon.mustGet("maven-public/org/example/lib/1.0-SNAPSHOT/maven-metadata.xml")
	apptest.Contains(t, group.body, "<buildNumber>2</buildNumber>")
	if r := f.anon.mustGet("maven-public/org/example/lib/1.0-SNAPSHOT/lib-1.0-20260601.120000-1.jar"); !bytes.Equal(r.body, jar1) {
		t.Errorf("group snapshot jar = %q", r.body)
	}

	d.mustPut(dir+"lib-1.0-SNAPSHOT.jar", []byte("local-1"))
	d.mustPut(dir+"lib-1.0-SNAPSHOT.jar", []byte("local-2"))
	if r := f.anon.mustGet(dir + "lib-1.0-SNAPSHOT.jar"); string(r.body) != "local-2" {
		t.Errorf("non-unique snapshot = %q", r.body)
	}

	expectStatus(t, "release into snapshots", d.put("maven-snapshots/"+releaseJar, []byte("x")), http.StatusBadRequest)
	expectStatus(t, "snapshot into releases", d.put("maven-releases/org/example/lib/1.0-SNAPSHOT/lib-1.0-20260601.120000-1.jar", []byte("x")), http.StatusBadRequest)
	expectStatus(t, "metadata of unknown snapshot version", d.get("maven-snapshots/org/example/lib/2.0-SNAPSHOT/maven-metadata.xml").status, http.StatusNotFound)
}

func TestDeleteArtifacts(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.deployer.deployFile("maven-releases/"+releaseJar, []byte("to-delete"))
	r := f.anon.do(http.MethodDelete, "maven-releases/"+releaseJar, nil, nil)
	if r.status != http.StatusUnauthorized || r.header.Get("WWW-Authenticate") == "" {
		t.Fatalf("anonymous DELETE = %d", r.status)
	}
	writer := f.as(f.admin.CreateToken("writer", []string{"read", "write"}, nil))
	expectStatus(t, "DELETE without delete scope", writer.del("maven-releases/"+releaseJar), http.StatusForbidden)
	expectStatus(t, "DELETE", f.deployer.del("maven-releases/"+releaseJar), http.StatusNoContent)
	expectStatus(t, "GET after DELETE", f.anon.get("maven-releases/"+releaseJar).status, http.StatusNotFound)
	expectStatus(t, "checksum after DELETE", f.anon.get("maven-releases/"+releaseJar+".sha1").status, http.StatusNotFound)
	expectStatus(t, "DELETE again", f.deployer.del("maven-releases/"+releaseJar), http.StatusNotFound)
	expectStatus(t, "DELETE on proxy", f.deployer.del("maven-central/"+releaseJar), http.StatusMethodNotAllowed)
	f.deployer.mustPut("maven-releases/"+releaseJar, []byte("redeployed-after-delete"))
}
