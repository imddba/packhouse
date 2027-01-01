import base64
import datetime
import hashlib
import json
import os
import re
import sys
import urllib.parse
import urllib.request
import zipfile


def load(path):
    with open(path, encoding="utf-8") as f:
        return json.load(f)


def get_json(url, headers):
    req = urllib.request.Request(url, headers=dict(headers, Accept="application/json"))
    with urllib.request.urlopen(req, timeout=60) as resp:
        return json.load(resp)


def cmd_field(path, expr):
    d = load(path)
    value = eval(expr, {"d": d, "json": json})
    if isinstance(value, (dict, list)):
        print(json.dumps(value, sort_keys=True))
    elif isinstance(value, bool):
        print("true" if value else "false")
    elif value is None:
        print("")
    else:
        print(value)


def cmd_jar(out, text):
    with zipfile.ZipFile(out, "w", zipfile.ZIP_DEFLATED) as z:
        z.writestr("META-INF/MANIFEST.MF", "Manifest-Version: 1.0\r\nCreated-By: packhouse-nexus-test\r\n\r\n")
        z.writestr("nexus/migration/content.txt", text + "\n")
        z.writestr("nexus/migration/random.bin", os.urandom(2048))


def cmd_eula(path):
    d = load(path)
    print(json.dumps({"accepted": True, "disclaimer": d["disclaimer"]}))


def cmd_nexus_assets(repo):
    base = os.environ["NX_URL"].rstrip("/")
    token = base64.b64encode((os.environ["NX_USER"] + ":" + os.environ["NX_PASS"]).encode()).decode()
    headers = {"Authorization": "Basic " + token}
    cont = ""
    while True:
        q = {"repository": repo}
        if cont:
            q["continuationToken"] = cont
        page = get_json(base + "/service/rest/v1/assets?" + urllib.parse.urlencode(q), headers)
        for a in page.get("items", []):
            sums = a.get("checksum") or {}
            print("\t".join([a["path"].lstrip("/"), sums.get("sha1", "-") or "-", sums.get("sha256", "-") or "-", str(a.get("fileSize", "-"))]))
        cont = page.get("continuationToken") or ""
        if not cont:
            return


def cmd_items(job, status):
    base = os.environ["PH_URL"].rstrip("/")
    headers = {"Authorization": "Bearer " + os.environ["PH_TOKEN"]}
    cursor = ""
    while True:
        q = {"limit": "200"}
        if status:
            q["status"] = status
        if cursor:
            q["cursor"] = cursor
        page = get_json(base + "/api/v1/migrations/" + job + "/items?" + urllib.parse.urlencode(q), headers)
        for item in page.get("items", []):
            print(json.dumps(item, sort_keys=True))
        cursor = page.get("next_cursor") or ""
        if not cursor:
            return


def cmd_failed(path):
    with open(path, encoding="utf-8") as f:
        for line in f:
            item = json.loads(line)
            if item.get("status") == "failed":
                print("\t".join([item.get("repository", ""), item.get("path", ""), item.get("reason", "")]))


def cmd_imported_checksums(path):
    bad = 0
    with open(path, encoding="utf-8") as f:
        for line in f:
            item = json.loads(line)
            if item.get("status") == "imported" and item.get("checksum") != "match":
                print("\t".join([item.get("repository", ""), item.get("path", ""), str(item.get("checksum"))]))
                bad += 1
    return bad


def cmd_job_repos(path):
    d = load(path)
    for r in d.get("repositories", []):
        c = r.get("counters", {})
        fields = [r["source"], r["target"], r["action"], "true" if r.get("done") else "false"]
        fields += [str(c.get(k, 0)) for k in ("listed", "imported", "skipped", "failed", "derived", "out_of_window", "bytes")]
        fields.append(r.get("message", "") or "-")
        print("\t".join(fields))


def cmd_job_line(path):
    d = load(path)
    t = d.get("totals", {})
    print("status=%s current=%s listed=%s imported=%s skipped=%s failed=%s derived=%s error=%s" % (
        d.get("status"), d.get("current_repository", "-"), t.get("listed"), t.get("imported"), t.get("skipped"),
        t.get("failed"), t.get("derived"), d.get("error", "") or "-"))


def cmd_connect(path):
    d = load(path)
    for r in d.get("items", []):
        print("\t".join([
            r["name"], r.get("format", ""), r.get("type", ""), "true" if r.get("supported") else "false",
            r.get("packhouse_format", "") or "-", "true" if r.get("packhouse_exists") else "false",
            (r.get("remote_url", "") or "-").rstrip("/") or "-", ",".join(r.get("members") or []) or "-",
        ]))


def cmd_metadata_versions(path):
    with open(path, encoding="utf-8") as f:
        text = f.read()
    for v in sorted(set(re.findall(r"<version>\s*([^<\s]+)\s*</version>", text))):
        print(v)


def cmd_packument(path):
    d = load(path)
    for v, m in sorted(d.get("versions", {}).items()):
        print("version\t%s\t%s" % (v, (m.get("dist") or {}).get("shasum", "-")))
    for tag, v in sorted((d.get("dist-tags") or {}).items()):
        print("tag\t%s\t%s" % (tag, v))


def parse_time(value):
    try:
        return datetime.datetime.fromisoformat(value.replace("Z", "+00:00")).astimezone(datetime.timezone.utc).replace(microsecond=0)
    except (ValueError, AttributeError):
        return None


def cmd_publish_times(nexus_path, packhouse_path):
    want = load(nexus_path).get("time") or {}
    got = load(packhouse_path).get("time") or {}
    for v in sorted(load(nexus_path).get("versions", {})):
        a, b = parse_time(want.get(v)), parse_time(got.get(v))
        if a is None or a != b:
            print("%s\tnexus=%s\tpackhouse=%s" % (v, want.get(v), got.get(v)))


def cmd_repository(path):
    d = load(path)
    settings = d.get("settings") or {}
    maven = settings.get("maven") or {}
    proxy = d.get("proxy") or {}
    nexus = d.get("nexus") or {}
    print("\t".join([
        d.get("type", ""), d.get("format", ""), d.get("migration_state", ""), d.get("write_policy", "") or "-",
        maven.get("version_policy", "") or "-", (proxy.get("upstream_url", "") or "-").rstrip("/") or "-", ",".join(d.get("members") or []) or "-",
        nexus.get("url", "") or "-", nexus.get("repository", "") or "-", "true" if nexus.get("has_password") else "false",
    ]))


def cmd_sha(path):
    h1, h256 = hashlib.sha1(), hashlib.sha256()
    with open(path, "rb") as f:
        for chunk in iter(lambda: f.read(1 << 16), b""):
            h1.update(chunk)
            h256.update(chunk)
    print(h1.hexdigest(), h256.hexdigest())


COMMANDS = {
    "field": (cmd_field, 2),
    "jar": (cmd_jar, 2),
    "eula": (cmd_eula, 1),
    "nexus-assets": (cmd_nexus_assets, 1),
    "items": (cmd_items, 2),
    "failed": (cmd_failed, 1),
    "imported-checksums": (cmd_imported_checksums, 1),
    "job-repos": (cmd_job_repos, 1),
    "job-line": (cmd_job_line, 1),
    "connect": (cmd_connect, 1),
    "metadata-versions": (cmd_metadata_versions, 1),
    "packument": (cmd_packument, 1),
    "publish-times": (cmd_publish_times, 2),
    "repository": (cmd_repository, 1),
    "sha": (cmd_sha, 1),
}


def main(argv):
    if len(argv) < 2 or argv[1] not in COMMANDS:
        sys.exit("usage: check.py " + "|".join(sorted(COMMANDS)) + " ...")
    fn, arity = COMMANDS[argv[1]]
    args = argv[2:]
    if len(args) != arity:
        sys.exit("check.py %s takes %d arguments, got %d" % (argv[1], arity, len(args)))
    result = fn(*args)
    if isinstance(result, int) and result:
        sys.exit(1)


if __name__ == "__main__":
    main(sys.argv)
