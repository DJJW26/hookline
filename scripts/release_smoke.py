"""Exercise shipped CLI commands against isolated synthetic data (stdlib only)."""

import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import threading
from http.server import BaseHTTPRequestHandler, HTTPServer


def smoke(binary):
    binary = str(Path(binary).resolve(strict=True))
    with tempfile.TemporaryDirectory(prefix="hookline release smoke ") as temporary:
        root = Path(temporary)
        data_dir = root / "missing history"
        env = {key: value for key, value in os.environ.items()
               if not key.upper().startswith("HOOKLINE_")}
        env["HOOKLINE_DATA_DIR"] = str(data_dir)

        def run(*args, success=True):
            result = subprocess.run(
                [binary, *args], cwd=root, env=env, capture_output=True,
                text=True, encoding="utf-8", timeout=20, check=False,
            )
            if (result.returncode == 0) != success:
                raise RuntimeError(
                    f"Unexpected exit {result.returncode} for {args}: "
                    f"{result.stdout}{result.stderr}"
                )
            return result

        inspected = json.loads(run("inspect", "--limit", "1").stdout)
        if inspected != {"version": 1, "captures": [], "scan_limited": False}:
            raise RuntimeError(f"Unexpected empty inspection: {inspected}")
        if data_dir.exists():
            raise RuntimeError("Read-only inspection created the data directory")

        body = '{ "event": "release.smoke", "message": "hello \u2603" }\n'
        fixture = {
            "version": 1, "method": "POST", "path": "/release%20smoke",
            "query": "value=a%2Bb&value=two",
            "headers": {"Content-Type": ["application/json"],
                        "X-Idempotency-Key": ["synthetic-release-smoke"]},
            "body": body,
        }
        fixture_path = root / "synthetic fixture.json"
        fixture_path.write_text(json.dumps(fixture), encoding="utf-8")
        received = []

        class Receiver(BaseHTTPRequestHandler):
            def do_POST(self):
                self.connection.settimeout(5)
                received.append((
                    self.command, self.path, self.headers.get("Content-Type"),
                    self.headers.get("X-Idempotency-Key"),
                    self.rfile.read(int(self.headers.get("Content-Length", "0"))),
                ))
                self.send_response(204)
                self.send_header("Content-Length", "0")
                self.end_headers()

            def log_message(self, *_args):
                pass

        with HTTPServer(("127.0.0.1", 0), Receiver) as server:
            worker = threading.Thread(target=server.serve_forever, daemon=True)
            worker.start()
            try:
                target = f"http://127.0.0.1:{server.server_port}"
                args = ("fixture", "replay", "--file", str(fixture_path),
                        "--target", target, "--timeout", "5s")
                run(*args, "--expect-status", "204")
                mismatch = run(*args, "--expect-status", "200", success=False)
                if "fixture returned HTTP 204, expected 200" not in mismatch.stderr:
                    raise RuntimeError("Status mismatch did not report the received status")
            finally:
                server.shutdown()
                worker.join(timeout=10)
                if worker.is_alive():
                    raise RuntimeError("Loopback receiver did not stop")

        expected = ("POST", "/release%20smoke?value=a%2Bb&value=two",
                    "application/json", "synthetic-release-smoke", body.encode("utf-8"))
        if received != [expected, expected]:
            raise RuntimeError(f"Replay changed request bytes or metadata: {received!r}")
        if data_dir.exists():
            raise RuntimeError("Fixture replay created the data directory")
    print("Native CLI smoke passed: read-only inspect, exact fixture replay, status mismatch")


if __name__ == "__main__":
    if len(sys.argv) != 2:
        raise SystemExit("usage: release_smoke.py PATH_TO_HOOKLINE")
    smoke(sys.argv[1])
