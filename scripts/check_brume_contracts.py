"""Run from the workspace with brume-python/.venv/bin/python. Uses local dependencies only."""
import json
import os
from pathlib import Path
import subprocess
import sys
from tempfile import TemporaryDirectory

HERE = Path(__file__).resolve().parent
ROOT = HERE.parent.parent
PY = ROOT / "brume-python"
GO = ROOT / os.environ.get("BRUME_GO_DIR", HERE.parent.name)
UI = ROOT / os.environ.get("BRUME_UI_DIR", "brume-ui-g6" if (ROOT / "brume-ui-g6").is_dir() else "brume-ui") / "packages/schema"
PHP = ROOT / "brume-laravel"
sys.path.insert(0, str(PY))

from brume.testing import errors
from tests.test_resource import fixture, PAGE
from tests.test_advanced import setup, PAGE as ADVANCED


def main():
    schema = (UI / "schema/v0.json").read_bytes()
    for base in (GO, PY / "brume", PHP / "resources"):
        if (base / "schema/v0.json").read_bytes() != schema:
            raise SystemExit(f"Schema differs from UI in {base}")
    cases = []

    def add(name, data, definition="PageEnvelope", valid=True):
        cases.append(dict(name=name, data=data, valid=valid, **{"def": definition}))

    fixtures = UI / "fixtures"
    for folder in ["valid", "invalid", "valid-shared", "invalid-shared", "protocol/*/valid", "protocol/*/invalid"]:
        files = sorted(fixtures.glob(folder + "/*.json"))
        if not files:
            raise SystemExit(f"No fixtures in {folder}")
        for path in files:
            definition = "SharedProps" if folder.endswith("-shared") else "PageEnvelope"
            if folder.startswith("protocol/"):
                definition = path.parent.parent.name
            add(str(path.relative_to(fixtures)), json.loads(path.read_bytes()), definition,
                not path.parent.name.startswith("invalid"))
    for path in sorted((GO / "testdata/laravel").glob("*.json")):
        data = json.loads(path.read_bytes())
        if "page" in data and "schemaVersion" in data:
            add("Laravel/" + path.name, data)
    with fixture()[0] as client:
        for suffix in ("", "/create", "/1/edit"):
            response = client.get(PAGE + suffix)
            response.raise_for_status()
            add("Python" + PAGE + suffix, response.json())
    with TemporaryDirectory() as directory:
        with setup(Path(directory))[0] as client:
            for suffix in ("", "/create", "/1/edit", "/1/show"):
                response = client.get(ADVANCED + suffix)
                response.raise_for_status()
                add("Python" + ADVANCED + suffix, response.json())
        for op, value, valid in (("gte", 2, True), ("contains", "tea", True), ("lt", "bad", False)):
            tree = {"type": "tree", "name": "regions", "label": "地區", "dialog": True,
                    "mode": "independent", "options": [], "searchable": True,
                    "showWhen": {"op": op, "field": {"scope": "root", "path": "source"}, "value": value}}
            add("DialogTree/" + op, tree, "FieldDef", valid)
        path = Path(directory) / "cases.json"
        demo = Path(directory) / "demo.json"
        subprocess.run(["go", "test", "-count=1", "-run", "^TestAdvancedPages$", "."],
                       cwd=GO / "cmd/brume-demo", check=True,
                       env={**os.environ, "GOPROXY": "off",
                            "BRUME_DEMO_CASES": str(demo)})
        for name, page in json.loads(demo.read_bytes()).items():
            add("Go" + name, page)
        path.write_text(json.dumps(cases))
        subprocess.run(["go", "test", "-count=1", "-run", "^TestWorkspaceContracts$", "."],
                       cwd=GO, check=True, env={**os.environ, "GOPROXY": "off",
                                               "BRUME_CONTRACT_CASES": str(path)})
        add("Go/custom", json.loads(Path(str(path) + ".go.json").read_bytes()))
    for case in cases:
        problems = errors(case["data"], case["def"])
        if bool(problems) == case["valid"]:
            raise SystemExit(f"Python: {case['name']} {problems}")
    subprocess.run(["php", str(HERE / "validate_brume.php")], cwd=PHP,
                   input=json.dumps(cases), text=True, check=True)
    print(f"{len(cases)} shared cases passed in Go, Python and Laravel.")


if __name__ == "__main__":
    main()
