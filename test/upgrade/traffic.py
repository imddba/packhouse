import hashlib
import json
import os
import sys
import threading
import time
import urllib.error
import urllib.request

backends = sys.argv[1].split(",")
token = sys.argv[2]
probe = sys.argv[3]
probe_sha256 = sys.argv[4]
control = sys.argv[5]
report_file = sys.argv[6]
stop_file = os.path.join(control, "stop")

lock = threading.Lock()
ready = set()
stats = {"downloads": 0, "publishes": 0, "failures": [], "served_by": {b: 0 for b in backends}, "unready_periods": 0}
turn = [0]


def request(url, method="GET", body=None, timeout=30):
    req = urllib.request.Request(url, data=body, method=method)
    req.add_header("Authorization", "Bearer " + token)
    with urllib.request.urlopen(req, timeout=timeout) as resp:
        return resp.status, resp.read()


def health():
    while not os.path.exists(stop_file):
        for b in backends:
            try:
                status, _ = request(b + "/readyz", timeout=2)
                ok = status == 200
            except (urllib.error.URLError, OSError):
                ok = False
            with lock:
                if ok:
                    ready.add(b)
                elif b in ready:
                    ready.discard(b)
                    stats["unready_periods"] += 1
        time.sleep(0.25)


def in_rotation(i):
    return not os.path.exists(os.path.join(control, "out-%d" % i))


def pick():
    while True:
        with lock:
            live = [b for i, b in enumerate(backends) if b in ready and in_rotation(i)]
            if live:
                turn[0] += 1
                b = live[turn[0] % len(live)]
                stats["served_by"][b] += 1
                return b
        time.sleep(0.05)


def fail(what):
    with lock:
        stats["failures"].append(what)


def downloader():
    while not os.path.exists(stop_file):
        b = pick()
        try:
            status, body = request(b + probe)
            if status != 200 or hashlib.sha256(body).hexdigest() != probe_sha256:
                fail("download %s from %s: status %d, %d bytes" % (probe, b, status, len(body)))
        except (urllib.error.URLError, OSError) as e:
            fail("download %s from %s: %s" % (probe, b, e))
        with lock:
            stats["downloads"] += 1


def publisher(worker):
    n = 0
    while not os.path.exists(stop_file):
        n += 1
        path = "/repository/maven-releases/com/company/rolling/w%d/1.%d/w%d-1.%d.jar" % (worker, n, worker, n)
        body = os.urandom(4096)
        b = pick()
        try:
            status, _ = request(b + path, method="PUT", body=body)
            if status not in (200, 201):
                fail("publish %s to %s: status %d" % (path, b, status))
                continue
        except (urllib.error.URLError, OSError) as e:
            fail("publish %s to %s: %s" % (path, b, e))
            continue
        other = pick()
        try:
            status, got = request(other + path)
            if status != 200 or got != body:
                fail("read back %s from %s: status %d" % (path, other, status))
        except (urllib.error.URLError, OSError) as e:
            fail("read back %s from %s: %s" % (path, other, e))
        with lock:
            stats["publishes"] += 1


threads = [threading.Thread(target=health, daemon=True)]
threads += [threading.Thread(target=downloader, daemon=True) for _ in range(2)]
threads += [threading.Thread(target=publisher, args=(i,), daemon=True) for i in range(2)]
for t in threads:
    t.start()
while not os.path.exists(stop_file):
    time.sleep(0.2)
for t in threads[1:]:
    t.join(timeout=60)
with open(report_file, "w") as f:
    json.dump(stats, f, indent=2)
