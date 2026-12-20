"""Prepare disposable copies. Existing offline development dependencies required."""

import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
from tempfile import mkdtemp

here = Path(__file__).resolve().parent
root = here.parents[2]
work = Path(mkdtemp(prefix="brume-parity24-")).resolve()
print(work, flush=True)
env = dict(
    os.environ,
    GOPROXY="off",
    GOCACHE=str(Path(os.getenv("TMPDIR", "/tmp")) / "brume-visual-cache"),
    COMPOSER_DISABLE_NETWORK="1",
)
for lang, inputs in {
    "go": "cmd go.mod go.sum",
    "laravel": "composer.json composer.lock config database e2e dist lang resources routes src stubs testbench.yaml vendor workbench",
    "python": "examples brume frontend-template/dist",
}.items():
    source = root / ("brume-" + lang)
    dest = work / lang
    dest.mkdir()
    if lang == "go":
        inputs = [
            p.name
            for p in source.iterdir()
            if not p.name.startswith(".")
            and p.name
            not in {"frontend", "e2e", "dbtest", "node_modules", "integrations"}
        ]
    else:
        inputs = inputs.split()
    for name in inputs:
        target = dest / name
        target.parent.mkdir(parents=True, exist_ok=True)
        subprocess.run(
            ["cp", "-cR" if sys.platform == "darwin" else "-R", source / name, target],
            check=True,
        )
    subprocess.run(
        [sys.executable, here / ("prepare_" + lang + ".py"), dest], check=True
    )
    if lang == "go":
        subprocess.run(
            ["go", "build", "-o", "brume-demo", "."],
            cwd=dest / "cmd/brume-demo",
            env=env,
            check=True,
        )
    if lang == "laravel":
        db = dest / "vendor/orchestra/testbench-core/laravel/database"
        if (
            not db.resolve().is_relative_to(dest)
            or (db / "database.sqlite").is_symlink()
        ):
            raise RuntimeError("Expected isolated workbench database")
        subprocess.run(
            ["php", "vendor/bin/testbench", "workbench:build", "--no-interaction"],
            cwd=dest,
            env=dict(
                env,
                PARITY_DENY=str(work / "deny-laravel"),
                DB_CONNECTION="sqlite",
                DB_DATABASE=str(db / "database.sqlite"),
                DB_URL="",
            ),
            check=True,
        )
runner = work / "runner"
runner.mkdir()
(runner / "node_modules").symlink_to(
    root / "brume-go/e2e/node_modules", target_is_directory=True
)
(runner / "package.json").write_text(
    json.dumps(
        {
            "private": True,
            "type": "module",
            "scripts": {"test": "playwright test --config=parity.config.mjs"},
        }
    )
)
(runner / "root.json").write_text(json.dumps(str(root)))
for name in ["seed.json", "parity.config.mjs", "parity.spec.mjs"]:
    if (here / name).exists():
        shutil.copyfile(here / name, runner / name)
print("Run npm test in", runner)
if sys.argv[1:] == ["--run"]:
    subprocess.run(
        ["npm", "test"],
        cwd=runner,
        env=dict(env, npm_config_offline="true"),
        check=True,
    )
    shutil.rmtree(work)
