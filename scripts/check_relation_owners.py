"""Run the three local write suites and verify the exact supported owner/child pairs."""
from pathlib import Path
from itertools import product
import json
import os
import re
import subprocess
import xml.etree.ElementTree as ET

ROOT = Path(__file__).resolve().parents[2]
OUT = ROOT / "output" / "relations08"
OUT.mkdir(parents=True, exist_ok=True)
env = dict(os.environ, GOPROXY="off", GOTOOLCHAIN="auto", BRUME_TEST_DB="sqlite",
           COMPOSER_DISABLE_NETWORK="1", PIP_NO_INDEX="1", UV_OFFLINE="1")
env.setdefault("GOCACHE", str(Path(env.get("TMPDIR", "/tmp")) / "brume-visual-cache"))
for k in ["BRUME_TEST_PG_DSN", "BRUME_TEST_MYSQL_DSN", "BRUME_TEST_REQUIRE_DBS",
          "BRUME_LIVE_DB", "BRUME_DB_COMPOSE"]:
    env.pop(k, None)


def check(name, pairs, expected):
    actual = set(pairs)
    if expected != actual or len(pairs) != len(actual):
        raise SystemExit(f"{name} missing {expected-actual}, unexpected {actual-expected}, duplicates {len(pairs)-len(actual)}")
    print(f"{name}: {len(actual)} cases passed", flush=True)


def junit(name, command):
    path = OUT / (name + ".xml")
    path.unlink(missing_ok=True)
    subprocess.run(command + [str(path)], cwd=ROOT / ("brume-" + name), env=env, check=True)
    cases = ET.parse(path).findall(".//testcase")
    for case in cases:
        if any(case.find(tag) is not None for tag in ("failure", "error", "skipped")):
            raise SystemExit(case.get("name"))
    return [case.get("name") for case in cases]


py = junit("python", [".venv/bin/python", "-m", "pytest", "-q", "tests/test_relation_owners.py", "--junitxml"])
check("python", [tuple(re.search(r"\[(\w+)-(\w+)\]", t).groups()) for t in py
                 if t.startswith("test_snapshot_restore_and_rollback[")],
      set(product("root json sqlite single many".split(), "json single many".split())) | {("root", "sqlite")})

php = junit("laravel", ["vendor/bin/pest", "tests/Feature/Form/RelationOwnerMatrixTest.php",
                        "--compact", "tests/Feature/Form/RelationCascadeTest.php", "--colors=never", "--log-junit"])
kinds = "children links direct target parts payload picks".split()
check("laravel", [tuple(re.search(r"(\w+) → (\w+)", t).groups()) for t in php if "each supported edge" in t],
      set(product(["root"] + kinds[:4], kinds)) | set(product(kinds[4:], kinds[5:])))

log = OUT / "go.jsonl"
with log.open("w") as file:
    subprocess.run(["go", "test", "-json", "-count=1", "-run", "^(TestRelationOwnerMatrix|TestRejectNestedBelongsTo)$", "."],
                   cwd=ROOT / "brume-go/dbtest", env=env, stdout=file, check=True)
pairs = []
refused = []
for line in log.read_text().splitlines():
    event = json.loads(line)
    if event["Action"] == "skip":
        raise SystemExit(event.get("Test"))
    parts = event.get("Test", "").split("/")
    if event["Action"] == "pass" and len(parts) == 3 and parts[0] == "TestRelationOwnerMatrix":
        pairs.append(tuple(parts[1:]))
    if event["Action"] == "pass" and len(parts) == 2 and parts[0] == "TestRejectNestedBelongsTo":
        refused.append(parts[1])
check("go refused nested BelongsTo", refused,
      {"JSONRows", "JSONPicker", "HasMany", "Pivot", "Direct", "BelongsTo"})
embedded = ["JSONRows", "JSONPicker"]
model = "HasMany Pivot RestorePivot Direct".split()
check("go", pairs, set(product(["Root", "HasMany", "Pivot", "Direct", "BelongsTo"], embedded + model))
      | set(product(embedded, embedded))
      | {("Root", "BelongsTo")})

check("laravel refused", [tuple(re.findall(r"'(\w+)'", t)) for t in php if "rejects model edges" in t],
      set(product(kinds[4:], kinds[:5])))
check("python refused", [(re.search(r"\[(\w+)\]", t).group(1), "sqlite") for t in py
                         if t.startswith("test_no_nested_sqlite_table[")],
      set(product(["json", "sqlite", "single", "many"], ["sqlite"])))
negative = subprocess.check_output(
    ["go", "test", "-json", "-count=1", "-run", "^TestReject(UnstableOwnerIDs|ModelChildWithoutStableOwner)$", "./form"],
    cwd=ROOT / "brume-go", env=env, text=True)
(OUT / "go-rejected.jsonl").write_text(negative)
passed = [e.get("Test", "").split("/") for e in map(json.loads, negative.splitlines()) if e["Action"] == "pass"]
check("go refused", [tuple(t[1:]) for t in passed if t[0] == "TestRejectModelChildWithoutStableOwner" and len(t) == 3],
      set(product(embedded + ["HasMany", "Pivot", "Direct", "ReadOnlyBelongsTo"], ["HasMany", "Pivot", "Direct"])))
check("go invalid IDs", [t[1] for t in passed if t[0] == "TestRejectUnstableOwnerIDs" and len(t) == 2],
      {"missing", "empty", "duplicate", "changed"})
