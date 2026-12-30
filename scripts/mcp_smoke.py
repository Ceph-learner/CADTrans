"""Offline stdio acceptance test. Uses only synthetic data inside a temporary directory."""

import argparse
import json
import os
from pathlib import Path
from queue import Empty, Queue
import shutil
import subprocess
import tempfile
import threading

SRC = Path(__file__).resolve().parents[1]
TOOLS = {
    "check_connection", "get_staged", "get_settings", "list_jobs", "get_job",
    "create_job", "get_pending", "submit_translations", "finalize_job",
}
PRIVATE = "PRIVATE-QA-DO-NOT-ECHO"
JOB = "20260102-030405-006"
HANDOFF = "mcp-smoke-handoff"


def require(ok, message):
    if not ok:
        raise RuntimeError(message)


def read(path):
    return json.loads(path.read_text(encoding="utf-8"))


def write(path, data):
    path.parent.mkdir(parents=True, exist_ok=True)
    tmp = path.with_suffix(".new")
    tmp.write_text(json.dumps(data, ensure_ascii=False), encoding="utf-8")
    tmp.replace(path)


class Assistant:
    def __init__(self, exe, env, name):
        self.name = name
        self.seq = 0
        self.out = Queue()
        self.proc = subprocess.Popen(
            [str(exe), "mcp"], cwd=exe.parent, env=env,
            stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL,
            creationflags=getattr(subprocess, "CREATE_NO_WINDOW", 0),
        )
        self.record = exe.parent / "CADTrans_data" / "mcp_clients" / f"{self.proc.pid}.json"
        threading.Thread(target=self._lines, daemon=True).start()

    def _lines(self):
        for line in self.proc.stdout:
            self.out.put(line)
        self.out.put(None)

    def request(self, method, params, notify=False):
        self.seq += 1
        body = {"jsonrpc": "2.0", "method": method, "params": params}
        if not notify:
            body["id"] = self.seq
        self.proc.stdin.write((json.dumps(body, ensure_ascii=False) + "\n").encode("utf-8"))
        self.proc.stdin.flush()
        if notify:
            return
        try:
            raw = self.out.get(timeout=10)
        except Empty as exc:
            raise RuntimeError(f"{self.name} timed out on {method}") from exc
        require(raw is not None, f"{self.name} stopped unexpectedly")
        response = json.loads(raw)
        require(response.get("id") == self.seq, "unexpected response or non-RPC stdout")
        require("error" not in response, f"RPC error: {response.get('error')}")
        return response["result"]

    def initialize(self):
        response = self.request("initialize", {
            "protocolVersion": "2024-11-05", "capabilities": {},
            "clientInfo": {"name": self.name, "version": "1.0"},
        })
        self.request("notifications/initialized", {}, notify=True)
        tools = self.request("tools/list", {})["tools"]
        require({item["name"] for item in tools} == TOOLS, "unexpected MCP tools")
        return response["serverInfo"]["version"]

    def call(self, tool, args=None, fail=False):
        result = self.request("tools/call", {"name": tool, "arguments": args or {}})
        text = result["content"][0]["text"]
        require(PRIVATE not in text, f"{tool} disclosed private fixture data")
        require(bool(result.get("isError")) == fail, f"unexpected {tool} result: {text}")
        if not fail:
            return json.loads(text)

    def close(self):
        if self.proc.poll() is None:
            self.proc.stdin.close()
            try:
                self.proc.wait(timeout=8)
            except subprocess.TimeoutExpired:
                self.proc.kill()
                self.proc.wait(timeout=5)
                raise RuntimeError(f"{self.name} did not exit on EOF")
        require(self.proc.returncode == 0, f"{self.name} exit code {self.proc.returncode}")
        require(not self.record.exists(), f"{self.name} left a live marker")

    def __enter__(self):
        return self

    def __exit__(self, *_):
        self.close()


def exercise(exe, env):
    data = exe.parent / "CADTrans_data"
    jobfile = data / "jobs" / JOB / "job.json"
    write(data / "settings.json", {
        "apiKey": PRIVATE, "baseUrl": f"https://example.invalid/{PRIVATE}",
        "engine": "external", "desktopNotify": False, "cloudAutoMem": True,
        "outputDir": str(data / PRIVATE), "glossaries": [],
    })
    write(data / "jobs" / "unrelated" / "job.json", {
        "id": "unrelated", "name": PRIVATE, "engine": "api", "status": "done",
    })
    write(jobfile, {
        "id": JOB, "handoffId": HANDOFF, "revision": 1,
        "direction": "zh2en", "engine": "external", "status": "waiting_ai",
        "name": PRIVATE, "files": [], "entries": [
            {"id": 0, "src": "断路器"}, {"id": 2, "src": "端子 XT1"},
            {"id": 5, "src": r"回路 (2)\P合闸"},
        ],
    })
    drawing = data / f"{PRIVATE}.dwg"
    drawing.write_bytes(b"SYNTHETIC; NEVER OPEN AS A DRAWING")
    write(data / "staged.json", {
        "handoffId": HANDOFF, "files": [str(drawing)], "direction": "zh2en",
    })
    before = jobfile.read_bytes()
    with Assistant(exe, env, "Synthetic-B") as b:
        version = b.initialize()
        with Assistant(exe, env, "Synthetic-A") as a:
            require(a.initialize() == version, "version mismatch")
            for actor, nonce in ((a, "nonce_a"), (b, "nonce_b")):
                reply = actor.call("check_connection", {"nonce": nonce})
                require(reply == {
                    "ok": True, "app": "CADTrans", "client": actor.name,
                    "nonce": nonce, "version": version,
                }, "unexpected connection check")
                actor.call("check_connection", {"nonce": "../bad-input"}, fail=True)
                actor.call("get_settings")
                require(actor.call("list_jobs") == [], "history leaked")
                actor.call("get_job", {"jobId": "unrelated"}, fail=True)
                actor.call("get_staged", {"handoffId": "stale-code"}, fail=True)
                stage = actor.call("get_staged", {"handoffId": HANDOFF})
                require(stage["fileCount"] == 1, "staging not found")
                marker = read(actor.record)
                require(marker["nonce"] == nonce and marker["verifiedAt"] > 0, "nonce mismatch")
            require(read(a.record)["nonce"] == "nonce_a", "assistant B overwrote A")
            require(jobfile.read_bytes() == before, "read-only tools changed the job")
            # No drawing exists from this point on. Even a broken claim cannot open AutoCAD.
            drawing.unlink()
            a.call("create_job", {"handoffId": "stale-code"}, fail=True)
            claimed = a.call("create_job", {"handoffId": HANDOFF})
            require(claimed["jobId"] == JOB, "handoff created a duplicate job")
            require(b.call("list_jobs") == [], "session job list leaked")
            args = {"jobId": JOB}
            page = a.call("get_pending", dict(args, limit=2))
            require(page["pending"] == 3 and page["batchSize"] == 2, "bad pending page")
            require(jobfile.read_bytes() == before, "get_pending changed status or revision")
            a.call("finalize_job", args, fail=True)
            first = {"id": 0, "s": "断路器", "t": "BREAKER", "confidence": 0.98}
            wrong = {"id": 2, "s": "错行", "t": "INVALID"}
            for fault in (wrong, first, dict(wrong, id=2.3)):
                a.call("submit_translations", dict(args, items=[first, fault]), fail=True)
            require(jobfile.read_bytes() == before, "invalid batch was partly written")
            saved = a.call("submit_translations", dict(args, items=[first]))
            require(saved["pending"] == 2 and saved["written"] == 1, "wrong progress")
            # Simulate the user correcting an entry between two stdio calls.
            gui = read(jobfile)
            gui["revision"] += 1
            gui["entries"][0].update(dst="CIRCUIT BREAKER", dstCore="CIRCUIT BREAKER", origin="人工")
            write(jobfile, gui)
            a.call("submit_translations", dict(args, items=[first]), fail=True)
            second = {"id": 2, "s": "端子 XT1", "t": "TERMINAL XT1", "confidence": 0.95}
            last = {"id": 5, "s": "回路 (2)⟦0⟧合闸", "t": "CIRCUIT (2)⟦0⟧CLOSE"}
            for fault in (dict(last, t="CIRCUIT (3)⟦0⟧CLOSE"), dict(last, t="CIRCUIT (2) CLOSE")):
                b.call("submit_translations", dict(args, items=[second, fault]), fail=True)
            ready = b.call("submit_translations", dict(args, items=[second, last]))
            require(ready["pending"] == 0 and ready["status"] == "waiting_finalize", "not reviewable")
            repeated = a.call("submit_translations", dict(args, items=[second, last]))
            require(repeated["written"] == 0 and repeated["revision"] == ready["revision"], "retry rewrote job")
            review = a.call("get_pending", dict(args, all=True))
            require(review["items"][0]["t"] == "CIRCUIT BREAKER", "stale process erased manual correction")
            latest = read(jobfile)
            require(latest["entries"][2]["dst"] == r"CIRCUIT (2)\PCLOSE", "format or label lost")
            require(not list(data.glob("memory*.tsv")), "memory changed before confirmation")
            latest["revision"] += 1
            latest["entries"][2].update(dst="", dstCore="", origin="人工")
            write(jobfile, latest)
            a.call("finalize_job", args, fail=True)
            require(read(jobfile) == latest, "premature write changed invalid draft")
        require(b.record.exists() and read(b.record)["nonce"] == "nonce_b", "A removed B's state")
        require(b.call("check_connection", {"nonce": "still_live"})["ok"], "B lost its connection")
    print(f"PASS CADTrans {version}: 9 MCP tools, 2 stdio processes, isolated synthetic data")
    print("PASS handoff, privacy, atomic submission, stale edit, retry, pre-write validation and EOF")
    print("No model, account, AutoCAD or actual drawing was used.")


def isolated_main(run, description):
    parser = argparse.ArgumentParser(description=description)
    parser.add_argument("--exe", type=Path, help="Copy an existing build into the isolated test directory.")
    parser.add_argument("--work-root", type=Path, default=SRC.parent / "qa" / "mcp")
    args = parser.parse_args()
    base = args.work_root.resolve()
    base.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(prefix="MCP 验收 ", dir=base) as directory:
        root = Path(directory)
        exe = root / ("CADTrans.exe" if os.name == "nt" else "cadtrans")
        if args.exe:
            shutil.copy2(args.exe.resolve(strict=True), exe)
        else:
            build_env = dict(os.environ, GOPROXY="off", GOTMPDIR=str(root))
            subprocess.run(
                ["go", "build", "-buildvcs=false", "-o", str(exe), "."],
                cwd=SRC, env=build_env, check=True, timeout=300,
            )
        env = os.environ.copy()
        for var in ("HOME", "USERPROFILE", "LOCALAPPDATA", "APPDATA", "TEMP", "TMP", "PUBLIC"):
            local = root / var
            local.mkdir()
            env[var] = str(local)
        run(exe, env)


if __name__ == "__main__":
    isolated_main(exercise, __doc__)
