"""Run a fixed-rate redirect test against a fresh local Compose project."""

import http.client
import json
from pathlib import Path
import secrets
import subprocess
import time


ROOT = Path(__file__).resolve().parents[2]
OUTPUT = ROOT / "bin" / "load-test"
RATE = 5100
LINKS = 256
PROJECT = "linkforge-load-" + secrets.token_hex(6)
COMPOSE = ["docker", "compose", "-p", PROJECT, "-f", "compose.yaml",
           "-f", "deploy/load/compose.yaml", "--profile", "monitoring"]


def compose(*args):
    return subprocess.check_output([*COMPOSE, *args], cwd=ROOT, text=True).strip()


def get(address, path, timeout=5):
    conn = http.client.HTTPConnection(address, timeout=timeout)
    try:
        conn.request("GET", path)
        response = conn.getresponse()
        if response.status != 200:
            raise RuntimeError(f"{path}: HTTP {response.status}")
        return response.read()
    finally:
        conn.close()


def seed(api):
    conn = http.client.HTTPConnection(api, timeout=10)
    headers = {"Content-Type": "application/json"}

    def post(path, data, expected):
        conn.request("POST", "/api/v1" + path, json.dumps(data), headers)
        response = conn.getresponse()
        if response.status != expected:
            raise RuntimeError(f"{path}: HTTP {response.status}")
        return json.loads(response.read())

    try:
        user = {"email": "load@example.org", "password": secrets.token_hex(16)}
        post("/auth/register", user, 201)
        token = post("/auth/login", user, 200)["access_token"]
        headers["Authorization"] = "Bearer " + token
        for i in range(LINKS):
            code = f"load{i}"
            post("/links", {"alias": code, "target": "https://example.invalid/" + code}, 201)
    finally:
        conn.close()


def counters(admin):
    values = {}
    for line in get(admin, "/metrics").decode().splitlines():
        if line and not line.startswith("#"):
            name, value = line.split()[:2]
            values[name] = int(float(value))
    return {
        "redirects": values.get('http_requests_total{route="/{code}",status="302"}', 0),
        "server_le_5ms": values.get(
            'http_request_duration_seconds_bucket{route="/{code}",status="302",le="0.005"}', 0),
        "hits": values["cache_hits_total"], "misses": values["cache_misses_total"],
        "lost": values["clicks_dropped_total"], "queue": values["click_queue_depth"],
    }


def stored():
    return int(compose("exec", "-T", "mongo", "mongosh", "--quiet", "--eval",
                       'db.getSiblingDB("linkforge").clicks.countDocuments({}, {hint:"_id_"})'))


def window(admin, name, seconds):
    before = counters(admin)
    start_count = stored()
    command = [*COMPOSE, "run", "--rm", "--no-deps", "-T", "k6", "run", "--quiet",
               "-e", f"RATE={RATE}", "-e", f"SECONDS={seconds}", "-e", f"LINKS={LINKS}",
               "/redirects.js"]
    print(f"{name}: {RATE} requests/s for {seconds}s", flush=True)
    with subprocess.Popen(command, cwd=ROOT, stdout=subprocess.PIPE, text=True) as proc:
        if name == "profile":
            time.sleep(3)
            profile = get(admin, "/debug/pprof/profile?seconds=10", timeout=15)
            (OUTPUT / "cpu.prof").write_bytes(profile)
        out, _ = proc.communicate()
        if proc.returncode:
            raise subprocess.CalledProcessError(proc.returncode, command)
    result = json.loads(out)

    # Workers can still hold a partial batch when the queue is empty.
    deadline = time.monotonic() + 15
    while True:
        time.sleep(1.2)
        saved = stored() - start_count
        after = counters(admin)
        if saved >= result["valid"] or time.monotonic() >= deadline:
            break
    delta = {k: after[k] - before[k] for k in ("redirects", "server_le_5ms", "hits", "misses", "lost")}
    valid = result["valid"]
    result.update(delta, name=name, saved=saved, queue_end=after["queue"],
                  rps=valid / result["elapsed_s"])
    result["consistent"] = (result["requests"] == valid == delta["redirects"] == saved
                            == delta["hits"] + delta["misses"]
                            and delta["lost"] == after["queue"] == result["dropped_iterations"] == 0)
    result["passed"] = result["consistent"] and result["rps"] >= 5000 and result["p99_ms"] <= 5
    print(json.dumps(result), flush=True)
    return result


def main():
    OUTPUT.mkdir(parents=True, exist_ok=True)
    report = {"rate": RATE, "links": LINKS, "windows": []}
    print(f"Temporary project: {PROJECT}", flush=True)
    try:
        compose("up", "-d", "--build", "--wait", "--wait-timeout", "90", "app", "prometheus")
        api = compose("port", "app", "8080")
        admin = compose("port", "app", "6060")
        prom = compose("port", "prometheus", "9090")
        for _ in range(50):
            try:
                get(api, "/readyz")
                break
            except (OSError, RuntimeError):
                time.sleep(0.2)
        else:
            raise RuntimeError("Linkforge not ready")
        seed(api)
        phases = [("warmup", 10), ("run1", 60), ("run2", 60), ("run3", 60), ("profile", 16)]
        for name, seconds in phases:
            result = window(admin, name, seconds)
            query = get(prom, '/api/v1/query?query=up%7Bjob%3D%22linkforge%22%7D')
            result["prometheus_up"] = json.loads(query)["data"]["result"][0]["value"][1] == "1"
            report["windows"].append(result)
            (OUTPUT / "results.json").write_text(json.dumps(report, indent=2) + "\n")
        print(f"Report and CPU profile: {OUTPUT}", flush=True)
        return all(r["passed"] and r["prometheus_up"] for r in report["windows"]
                   if r["name"].startswith("run"))
    finally:
        compose("down", "-v", "--rmi", "local")


if __name__ == "__main__":
    raise SystemExit(0 if main() else 1)
