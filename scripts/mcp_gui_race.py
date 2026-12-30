"""Cross-process GUI and MCP acceptance tests on loopback, with synthetic jobs only."""

from concurrent.futures import ThreadPoolExecutor
from contextlib import closing
import http.client
import json
from pathlib import Path
from queue import Queue
import subprocess
import threading
from urllib.parse import parse_qs, urlsplit

from mcp_smoke import Assistant, PRIVATE, isolated_main, read, require, write


class Desktop:
    """Start the real HTTP service without opening a browser or touching user data."""

    def __init__(self, exe, env):
        self.proc = subprocess.Popen(
            [str(exe), "serve", "127.0.0.1:0"], cwd=exe.parent, env=env,
            stdin=subprocess.DEVNULL, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL,
            creationflags=getattr(subprocess, "CREATE_NO_WINDOW", 0),
        )
        lines = Queue()

        def reader():
            for line in self.proc.stdout:
                if b"/?token=" in line:
                    lines.put(line)
            lines.put(None)

        threading.Thread(target=reader, daemon=True).start()
        try:
            line = lines.get(timeout=20)
            require(line, "HTTP service did not start")
            parsed = urlsplit(line[line.index(b"http://"):].decode("ascii").strip())
            require(parsed.hostname == "127.0.0.1", "server must be on loopback")
            self.port = parsed.port
            self.headers = {
                "X-CadTrans-Token": parse_qs(parsed.query)["token"][0],
                "Content-Type": "application/json",
            }
        except Exception:
            self.stop()
            raise

    def connect(self):
        return http.client.HTTPConnection("127.0.0.1", self.port, timeout=15)

    def api(self, path, body=None):
        with closing(self.connect()) as conn:
            payload = None if body is None else json.dumps(body).encode("utf-8")
            conn.request("GET" if body is None else "POST", "/api/" + path, payload, self.headers)
            response = conn.getresponse()
            return response.status, json.loads(response.read())

    def check_clients(self, expected):
        status, info = self.api("info")
        require(status == 200, "cannot read desktop information")
        require(PRIVATE not in json.dumps(info), "desktop exposed the stored API key")
        visible = {item["pid"]: (item["name"], item["nonce"]) for item in info["mcpClients"]
                   if item["verifiedAt"] > 0}
        require(visible == expected and len(info["mcpClients"]) == len(expected),
                "desktop reported stale or incorrect assistant connections")

    def exit_idle(self):
        status, result = self.api("exit", {})
        require(status == 200 and result["ok"], "idle desktop did not accept exit")
        require(self.proc.wait(timeout=12) == 0, "desktop exited abnormally")

    def stop(self):
        if self.proc.poll() is None:
            self.proc.kill()
            self.proc.wait(timeout=8)

    def __enter__(self):
        return self

    def __exit__(self, *_):
        self.stop()


def seed(data, job_id, status="waiting_ai"):
    path = data / "jobs" / job_id / "job.json"
    write(path, {
        "id": job_id, "handoffId": "handoff-" + job_id, "revision": 1,
        "direction": "zh2en", "engine": "external", "status": status,
        "name": "QA", "files": [], "entries": [{"id": 0, "src": "断路器"}],
    })
    return path


def race_edit(gui, assistant, data, i):
    job_id = f"race-{i:03}"
    path = seed(data, job_id)
    human = {"id": job_id, "revision": 1, "edits": {"0": "CIRCUIT BREAKER"}}
    args = {"jobId": job_id, "items": [{"id": 0, "s": "断路器", "t": "BREAKER"}]}
    start = threading.Barrier(2, timeout=10)

    def save_gui():
        start.wait()
        status, _ = gui.api("job/update", human)
        require(status in (200, 400, 409), "unexpected desktop update status")
        return status == 200

    def save_mcp():
        start.wait()
        reply = assistant.request("tools/call", {"name": "submit_translations", "arguments": args})
        return not reply.get("isError")

    with ThreadPoolExecutor(max_workers=2) as pool:
        ui, ai = pool.submit(save_gui), pool.submit(save_mcp)
        user_ok, assistant_ok = ui.result(), ai.result()
    require(user_ok != assistant_ok, "a conflicting write was accepted or both writers failed")
    got = read(path)
    item = got["entries"][0]
    expected = ("CIRCUIT BREAKER", "人工") if user_ok else ("BREAKER", "外部AI")
    require(got["revision"] == 2 and (item["dst"], item["origin"]) == expected,
            "persisted translation did not match the accepted writer")
    require(gui.api("job/update", human)[0] == 409, "stale desktop loaded an old revision")
    human["revision"] = got["revision"]
    require(gui.api("job/update", human)[0] == 200, "refreshed user could not correct translation")
    assistant.call("submit_translations", args, fail=True)
    require(read(path)["entries"][0]["origin"] == "人工", "assistant replaced a manual correction")


def race_selection(first, second):
    """Two processes start from the same handoff and try to select different files."""
    def update(gui, tag, old, barrier):
        barrier.wait(timeout=10)
        return gui.api("staged", {"handoffId": tag, "expectedHandoffId": old})[0]

    with ThreadPoolExecutor(max_workers=2) as pool:
        for i in range(15):
            old = f"prior-{i}"
            require(first.api("staged", {"handoffId": old})[0] == 200, "failed to seed handoff")
            barrier = threading.Barrier(2)
            a = pool.submit(update, first, "first", old, barrier)
            b = pool.submit(update, second, "second", old, barrier)
            codes = (a.result(), b.result())
            require(sorted(codes) == [200, 400], "conflicting selections both saved or both lost")
            winner = "first" if codes[0] == 200 else "second"
            require(second.api("staged")[1]["handoffId"] == winner, "lost the winning selection")


def exit_during_save(gui, data):
    path = seed(data, "pending-save")
    body = json.dumps({"id": "pending-save", "revision": 1, "edits": {"0": "BREAKER"}}).encode()
    # Go sends 100 Continue when the handler actually starts reading the body.
    # This gives a deterministic point inside a pending save without polling.
    with closing(gui.connect()) as conn:
        conn.putrequest("POST", "/api/job/update")
        for name, value in gui.headers.items():
            conn.putheader(name, value)
        conn.putheader("Expect", "100-continue")
        conn.putheader("Content-Length", str(len(body)))
        conn.endheaders()
        interim = b""
        while b"\r\n\r\n" not in interim:
            chunk = conn.sock.recv(1024)
            require(chunk and len(interim) < 4096, "missing HTTP 100 Continue")
            interim += chunk
        require(interim.startswith(b"HTTP/1.1 100 "), "service did not begin reading the save")
        require(gui.api("exit", {})[0] == 400, "pending save was interrupted by exit")
        conn.send(body)
        reply = conn.getresponse()
        require(reply.status == 200 and json.loads(reply.read())["revision"] == 2, "save was lost")
    require(read(path)["entries"][0]["dst"] == "BREAKER", "save was never published")


def exercise(exe, env):
    data = exe.parent / "CADTrans_data"
    write(data / "settings.json", {"engine": "external", "apiKey": PRIVATE, "desktopNotify": False})
    with Desktop(exe, env) as older, Desktop(exe, env) as gui:
        race_selection(older, gui)
        older.exit_idle()
        for folder in (data, Path(env["LOCALAPPDATA"]) / "CADTrans"):
            require(read(folder / "instance.json")["pid"] == gui.proc.pid,
                    "closing the earlier window cleared another window's registration")
        gui.check_clients({})
        with Assistant(exe, env, "QA-A") as a:
            version = a.initialize()
            a.call("check_connection", {"nonce": "probe-a"})
            expected = {a.proc.pid: (a.name, "probe-a")}
            b = Assistant(exe, env, "QA-B")
            try:
                require(b.initialize() == version, "assistant versions disagree")
                b.call("check_connection", {"nonce": "probe-b"})
                gui.check_clients({**expected, b.proc.pid: (b.name, "probe-b")})
                for i in range(12):
                    race_edit(gui, a if i % 2 else b, data, i)
                require(not list(data.glob("memory*.tsv")), "unconfirmed drafts entered memory")
            finally:
                # Simulate a crashed assistant. Only the synthetic child started
                # above is stopped. Clean shutdown is covered by mcp_smoke.py.
                if b.proc.poll() is None:
                    b.proc.kill()
                b.proc.wait(timeout=8)
            require(b.record.exists(), "expected a stale connection marker from the interrupted process")
            gui.check_clients(expected)
            exit_during_save(gui, data)
            active = seed(data, "busy-job", "running")
            require(gui.api("exit", {})[0] == 400, "running job did not block exit")
            active.unlink()
            gui.exit_idle()
            require(a.call("check_connection", {"nonce": "post-exit"})["ok"],
                    "idle assistant stopped with the desktop")
    print(f"PASS CADTrans {version}: 2 service processes, 2 assistants and 12 conflicting saves")
    print("PASS 15 competing selections, manual priority, stale revisions, client crash and exit during save")
    print("Loopback only. No model, account, AutoCAD or actual drawing was used.")


if __name__ == "__main__":
    isolated_main(exercise, __doc__)
