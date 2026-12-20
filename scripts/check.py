"""Run one Make profile, retaining discovery, test outcomes and process status."""
from datetime import date, datetime, timezone
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile

PREFIX = {"integration": "TestIntegration", "e2e": "TestE2E", "live": "TestLive"}
VULN = "v1.11.0"


def run(*args, capture=False):
    print("+", *args, flush=True)
    result = subprocess.run(args, stdout=subprocess.PIPE if capture else None, text=True)
    print("exit", result.returncode, flush=True)
    if result.returncode:
        if capture:
            print(result.stdout)
        result.check_returncode()
    return result.stdout


def inventory():
    helper = Path(__file__).resolve().with_name("testsource.go")
    return json.loads(run("go", "run", str(helper), capture=True))


def discover(flags, declarations):
    # Inspect Go's generated test registrations. A package TestMain can exit
    # before testing.M.Run, hiding every declaration from go test -list.
    template = (r'{{if not .ForTest}}{{.ImportPath}}{{"\t"}}'
                '{{if or .TestGoFiles .XTestGoFiles}}{{.Dir}}'
                r'{{range .TestGoFiles}}{{"\t"}}_test/{{.}}{{end}}'
                r'{{range .XTestGoFiles}}{{"\t"}}_xtest/{{.}}{{end}}'
                '{{else if and (eq .Name "main") .GoFiles}}{{index .GoFiles 0}}{{end}}{{end}}')
    output = run("go", "list", "-test", *flags, "-f", template, "./...", capture=True)
    packages = {}
    files = {}
    for line in output.splitlines():
        if not line:
            continue
        package, value, *suite = line.split("\t")
        packages[package] = value
        for entry in suite:
            alias, file = entry.split("/", 1)
            files[str(Path(value) / file)] = package, alias, file
    if not files:
        return set()
    # Equal names in mutually exclusive files are independent implementations.
    sources = {}
    for path, (package, alias, file) in files.items():
        funcs = declarations.get(os.path.relpath(path))
        if funcs is None:
            raise ValueError(f"test file missing from inventory: {path}")
        for func in funcs:
            sources[package, alias, func] = file
    names, seen = set(), set()
    for package in sorted({entry[0] for entry in files.values()}):
        filename = packages.get(package + ".test")
        if not filename or not Path(filename).is_absolute():
            raise ValueError(f"no test registry for {package}")
        registry = Path(filename).read_text()
        if "testing.InternalTest{" not in registry:
            raise ValueError(f"unrecognized Go test registry for {package}")
        for line in registry.splitlines():
            if line.strip().startswith('{"'):
                registration = re.match(r'^\s*\{"(\w+)",\s*(_x?test)\.', line)
                if not registration:
                    raise ValueError(f"unknown registration in {package}")
                key = (package, registration[1])
                if key[1].startswith("TestLive") and "-tags=live" not in flags:
                    raise ValueError(f"live registration outside live profile: {key}")
                if key in seen:
                    raise ValueError(f"duplicate test registration: {key}")
                seen.add(key)
                source = sources.get((package, registration[2], registration[1]))
                if not source:
                    raise ValueError(f"unknown declaration: {key}")
                names.add((*key, source))
    return names


def performance(profile, strict):
    declarations = inventory()
    fuzz = profile == "fuzz"
    tags = ["-tags=fuzz"] if fuzz else []
    names = discover(tags, declarations)
    prefix = "Fuzz" if fuzz else "Benchmark"
    ordinary = (discover([], declarations) if fuzz else names) | discover(["-race"], declarations)
    tagged = (names if fuzz else discover(["-tags=bench"], declarations)) | discover(["-race", "-tags=" + profile], declarations)
    available = ordinary | tagged
    selected = {key for key in names if key[1].startswith(prefix)}
    print("selected", len(selected), "unselected", len(available - selected))
    for key in sorted(available):
        print("selected" if key in selected else "unselected", *key)
    hidden = {key for key in available - selected if key[1].startswith(prefix)}
    missing = hidden | (tagged - ordinary - selected)
    if missing:
        raise ValueError(f"targets excluded by {profile} build flags or filter: {sorted(missing)}")
    for package, name, _ in sorted(selected):
        flags = ["-fuzz=^" + name + "$", "-fuzztime=30s", "-timeout=90s"] if fuzz else [
            "-bench=^" + name + "$", "-benchmem"]
        output = run("go", "test", "-json", *tags, "-run=^$", *flags, package, capture=True)
        print(output, end="")
        events = [json.loads(line) for line in output.splitlines()]
        if any(event["Action"] in ("fail", "build-fail") for event in events):
            raise ValueError(f"failure reported by {package} {name}")
        skipped = [event["Test"] for event in events if event.get("Test") and event["Action"] == "skip"]
        if strict and skipped:
            raise ValueError(f"release skipped targets: {skipped}")
        results = [event for event in events if event.get("Package") == package
                   and event.get("Test", "").split("/")[0] == name]
        if fuzz:
            measured = any(e["Action"] == "pass" and e["Test"] == name for e in results)
        else:
            # test2json may split a benchmark line before its iteration count.
            report = "".join(e.get("Output", "") for e in results)
            measured = re.search(r"^" + re.escape(name) + r"(?:/\S+)?(?:-\d+)?[ \t]+[1-9]\d*\s+",
                                 report, re.MULTILINE)
        if not measured and name not in skipped:
            raise ValueError(f"missing result: {package} {name}")


def tests(profile, strict):
    declarations = inventory()
    tags = ["-tags=" + profile] if profile in PREFIX else []
    flags = [] if profile == "cover" else ["-race"]
    names = discover([*flags, *tags], declarations)
    if flags:
        excluded = discover(tags, declarations) - names
        if excluded:
            raise ValueError(f"tests hidden by -race: {sorted(excluded)}")
    prefix = PREFIX.get(profile, "")
    selected = {key for key in names if key[1].startswith(prefix) and not key[1].startswith("Benchmark")}
    for key in sorted(names - selected):
        print("unselected", *key)
    if tags:
        missing = names - discover(flags, declarations) - selected
        if missing:
            raise ValueError(f"tagged tests outside {prefix}: {sorted(missing)}")
    with tempfile.TemporaryDirectory() as tmp:
        coverage = str(Path(tmp) / "coverage.out")
        flags = ["-coverprofile=" + coverage] if profile == "cover" else ["-race"]
        if tags:
            flags += ["-timeout=30m", "-run=^" + prefix]
        args = ["go", "test", "-json", "-count=1", *tags, *flags, "./..."]
        print("+", *args, flush=True)
        finished, skipped, failures = set(), set(), set()
        with subprocess.Popen(args, stdout=subprocess.PIPE, text=True) as proc:
            for line in proc.stdout:
                print(line, end="")
                event = json.loads(line)
                if event["Action"] in ("fail", "build-fail"):
                    failures.add((event.get("Package", ""), event.get("Test", "")))
                if "Test" in event and event["Action"] in ("pass", "skip", "fail"):
                    key = event["Package"], event["Test"]
                    finished.add(key)
                    if event["Action"] == "skip":
                        skipped.add(key)
        print("exit", proc.returncode, "selected", len(selected), "unselected", len(names-selected),
              "finished including subtests", len(finished), "skipped", len(skipped))
        if proc.returncode:
            raise subprocess.CalledProcessError(proc.returncode, args)
        if failures:
            raise ValueError(f"test failures: {sorted(failures)}")
        missing = {key[:2] for key in selected} - finished
        if missing:
            raise ValueError(f"missing results: {sorted(missing)}")
        if strict and skipped:
            raise ValueError(f"release skipped tests: {sorted(skipped)}")
        if profile == "cover":
            run("go", "tool", "cover", "-func=" + coverage)


# Temporary release-owner decision, scoped to the audited Chat client.
# See adapter/ollama/README.md for the individual conditions and controls.
CLIENT_RISKS = {
    "GO-2025-4251": "No daemon management handlers",
    "GO-2025-3824": "Client signing only, no registry token handler",
    "GO-2025-3695": "No server manifest loader",
    "GO-2025-3689": "No model processor",
    "GO-2025-3582": "No GGUF loader (nil dereference)",
    "GO-2025-3559": "No GGUF loader (division by zero)",
    "GO-2025-3558": "No GGUF reader",
    "GO-2025-3557": "No GGUF allocator",
}
CLIENT_EXPIRY = date(2027, 1, 19)
CLIENT_DIR = Path(__file__).resolve().parents[1] / "adapter/ollama"
PUBLIC_DB = "https://vuln.go.dev"
# Complete -show traces,version transcript including database timestamp.
CLIENT_REPORT = "1eded3adbdbdf5c94a347f46cdb494ceea8f5ae0bf0b890b5759d3706f3817fc"
CLIENT_PROFILE = "3e2741894b35810af2fee6150884d089c61172d84b8b086fd6894c2172f0ef63"


def utc_day():
    return datetime.now(timezone.utc).date()


def within_window(day):
    return date(2026, 12, 20) <= day < CLIENT_EXPIRY


def client_profile():
    """Bind the decision to selected packages and actual non-standard build inputs."""
    env = run("go", "env", "GOVERSION", "GOOS", "GOARCH", "GOARM64", "CGO_ENABLED",
              "GOEXPERIMENT", capture=True)
    fields = ("GoFiles", "CgoFiles", "CFiles", "CXXFiles", "MFiles", "HFiles", "FFiles",
              "SFiles", "SwigFiles", "SwigCXXFiles", "SysoFiles", "EmbedFiles")
    data = run("go", "list", "-mod=readonly", "-deps",
               "-json=ImportPath,Dir,Standard,Module," + ",".join(fields), "./...", capture=True)
    decoder = json.JSONDecoder()
    inputs = []
    pos = 0
    while pos < len(data):
        pkg, pos = decoder.raw_decode(data, pos)
        while pos < len(data) and data[pos].isspace():
            pos += 1
        name = pkg["ImportPath"]
        if pkg.get("Standard"):
            inputs.append((name,))
            continue
        module = pkg["Module"]
        path = module["Path"]
        version = module.get("Version")
        checksum = module.get("Sum")
        # Only the core changes from the local source to a prepared archive.
        # Both must supply exactly the same selected files.
        if path == "github.com/skosovsky/prompty":
            if "Replace" in module:
                if version != "v0.17.3" or module["Replace"]["Path"] != "../..":
                    raise ValueError("unreviewed core replacement")
            elif version != "v0.18.0":
                raise ValueError("unreviewed core version")
            version = checksum = None
        elif "Replace" in module:
            raise ValueError("unreviewed module replacement")
        files = []
        for field in fields:
            for filename in pkg.get(field, []):
                content = (Path(pkg["Dir"]) / filename).read_bytes()
                files.append((field, filename, hashlib.sha256(content).hexdigest()))
        inputs.append((name, path, version, checksum, sorted(files)))
    return hashlib.sha256(json.dumps([env, sorted(inputs)]).encode()).hexdigest()


def client_decision(result, db, directory, day):
    if (result.returncode != 3 or result.stderr or db != PUBLIC_DB or directory != CLIENT_DIR
            or not within_window(day)):
        return False
    ids = re.findall(r"^Vulnerability #\d+: (\S+)$", result.stdout, re.MULTILINE)
    if (len(ids) != 8 or set(ids) != set(CLIENT_RISKS)
            or hashlib.sha256(result.stdout.encode()).hexdigest() != CLIENT_REPORT
            or client_profile() != CLIENT_PROFILE):
        return False
    for key in ids:
        print(f"ACCEPTED temporary client risk {key} until {CLIENT_EXPIRY} UTC: {CLIENT_RISKS[key]}")
    return True


def vuln():
    db = os.getenv("VULN_DB", PUBLIC_DB)
    if db != PUBLIC_DB and (not db.startswith("file:///") or os.getenv("RELEASE_GATE")):
        raise ValueError("expected public Go database")
    info = run("govulncheck", "-db", db, "-version", capture=True)
    print(info, flush=True)
    if not re.search(r"(?m)^Scanner: govulncheck@" + re.escape(VULN) + "$", info):
        raise ValueError("expected govulncheck@" + VULN)
    if "DB updated:" not in info:
        raise ValueError("database status unavailable")
    if Path.cwd() != CLIENT_DIR or db != PUBLIC_DB:
        run("govulncheck", "-db", db, "./...")
        return False
    args = ["govulncheck", "-db", db, "-show", "traces,version", "./..."]
    print("+", *args, flush=True)
    result = subprocess.run(args, capture_output=True, text=True)
    print(result.stdout, end="")
    print(result.stderr, file=sys.stderr, end="")
    print("exit", result.returncode, flush=True)
    if result.stderr or not result.stdout.startswith(info.strip() + "\n"):
        raise ValueError("inconsistent Ollama scanner output")
    if (result.returncode == 0 and "No vulnerabilities found." in result.stdout
            and "Vulnerability #" not in result.stdout):
        return False
    if not client_decision(result, db, Path.cwd(), utc_day()):
        raise ValueError("Ollama scan failed or risk decision requires review")
    return True


def main(profile, modules):
    # GOFLAGS can also come from go env -w. The runner owns all build tags.
    os.environ["GOENV"] = "off"
    os.environ.pop("GOFLAGS", None)
    root = Path.cwd()
    accepted = False
    failed = False
    if not modules:
        raise ValueError("empty module inventory")
    for module in modules:
        os.chdir(root / module)
        print(f"[{profile}] {module}", flush=True)
        try:
            if profile == "vuln":
                accepted = vuln() or accepted
            elif profile == "lint":
                run("golangci-lint", "config", "verify")
                run("golangci-lint", "fmt", "--diff")
                run("golangci-lint", "run", "--allow-serial-runners", "./...")
            elif profile in {"bench", "fuzz"}:
                performance(profile, bool(os.getenv("RELEASE_GATE")))
            else:
                tests(profile, bool(os.getenv("RELEASE_GATE")))
        except (OSError, ValueError, subprocess.CalledProcessError) as exc:
            print(f"[{profile}] {module} FAILED: {exc}", file=sys.stderr)
            failed = True
    if accepted and not within_window(utc_day()):
        print("Ollama client decision expired during checks", file=sys.stderr)
        return 1
    return int(failed)


if __name__ == "__main__":
    sys.exit(main(sys.argv[1], sys.argv[2:]))
