"""Offline checks for the tracked publication tree. Never print matched data."""
from pathlib import Path, PurePosixPath
import re
import subprocess
import sys
from urllib.parse import unquote, urlsplit

ROOT = Path(__file__).resolve().parents[1]
RESTRICTED = {
    ".dwg", ".dwt", ".bak", ".dxf", ".sv$", ".dwf", ".dwg1",
    ".xls", ".xlsm", ".xlsx", ".csv", ".tsv", ".log", ".sqlite",
    ".zip", ".exe", ".dll", ".key", ".pem", ".pfx", ".p12", ".dmp",
}
RUNTIME = {"cadtrans_data", "uploads", "userdata", "翻译输出", "work", "qa"}
LOCAL = re.compile(r"(?i)(?:[a-z]:[\\/]+users[\\/]+|(?<![:\w.])/(?:home|Users)/)[^\\/\s]+[\\/]")
INLINE_SECRET = re.compile(
    r"(?i)(?:[?&](?:token|api_key|access_token)=[a-z0-9_-]{24,}"
    r"|(?:ghp_|github_pat_)[a-z0-9_]{30,}|-----BEGIN (?:RSA |OPENSSH |EC )?PRIVATE KEY-----)"
)
LINKS = re.compile(r'\]\(([^)\n]+)\)|\b(?:href|src|srcset)="([^"]+)"')
IMAGES = {".ico", ".woff", ".png", ".syso", ".jpg"}
errors = []


def problem(name, message):
    errors.append(f"{name}: {message}")


def check_link(name, url, files):
    parts = urlsplit(url)
    if parts.scheme or parts.netloc:
        if parts.scheme != "https" or parts.username or parts.password:
            problem(name, "non-HTTPS URL or embedded user information")
        return
    rel = unquote(parts.path)
    here = ROOT / name
    dest = (here.parent / rel).resolve() if rel else here
    if not dest.is_relative_to(ROOT):
        problem(name, "link outside repository")
        return
    key = dest.relative_to(ROOT).as_posix()
    if key not in files and not (dest.is_dir() and any(p.startswith(key + "/") for p in files)):
        problem(name, "missing link target " + key)
    if parts.fragment and dest.suffix == ".md" and key in files:
        headings = re.findall(r"(?m)^#{1,6} (.+)$", dest.read_text(encoding="utf-8-sig"))
        anchors = {re.sub(r"[^\w -]", "", h.lower()).replace(" ", "-") for h in headings}
        if unquote(parts.fragment) not in anchors:
            problem(name, "missing heading in " + key)


def main():
    raw = subprocess.check_output(["git", "ls-files", "-z"], cwd=ROOT)
    files = {f.decode("utf-8") for f in raw.split(b"\0") if f}
    if "main.go" not in files or "README.md" not in files:
        sys.exit("Run inside a Git checkout with the public source staged.")
    count = 0
    for name in sorted(files):
        path = ROOT / name
        suffix = path.suffix.lower()
        if path.is_symlink() or not path.is_file():
            problem(name, "missing source or symbolic link")
            continue
        parts = [part.casefold() for part in PurePosixPath(name).parts]
        if (suffix in RESTRICTED and name != "installer/sample/terms.tsv") or any(p in RUNTIME for p in parts):
            problem(name, "unexpected project data or build artifact")
        if parts[-1] in {"settings.json", "instance.json", "staged.json", "credentials.json", ".env"}:
            problem(name, "runtime configuration")
        if suffix in IMAGES:
            continue
        try:
            text = path.read_text(encoding="utf-8-sig")
        except UnicodeError:
            problem(name, "unreviewed binary or non-UTF-8 file")
            continue
        if "\x00" in text or LOCAL.search(text) or INLINE_SECRET.search(text):
            problem(name, "review local paths, credentials and file type")
        if suffix == ".md":
            for match in LINKS.finditer(text):
                check_link(name, match[1] or match[2], files)
                count += 1
    app = (ROOT / "main.go").read_text(encoding="utf-8")
    version = re.search(r'const appVersion = "(\d+\.\d+\.\d+)"', app).group(1)
    for name in ("README.md", "更新日志.md", "web/third-party-notices.txt", "docs/GUIDE.md"):
        if version not in (ROOT / name).read_text(encoding="utf-8-sig"):
            problem(name, "version mismatch")
    if errors:
        sys.exit("\n".join(errors))
    print(f"Checked {len(files)} tracked files and {count} links for CADTrans {version}")


if __name__ == "__main__":
    main()
