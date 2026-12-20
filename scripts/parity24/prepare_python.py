"""Install the parity fixture into an isolated copy of the Python demo."""

import sys
from pathlib import Path


def prepare(root: Path) -> None:
    source = Path(__file__).resolve().parents[3] / "brume-python"
    demo = root / "examples/demo/app.py"
    if demo.samefile(
        source / "examples/demo/app.py"
    ) or not demo.resolve().is_relative_to(root.resolve()):
        raise SystemExit("The Python demo must be a private copy.")
    anchor = 'router.resource("/members", members)'
    code = demo.read_text(encoding="utf-8")
    if code.count(anchor) != 1:
        raise SystemExit("Could not identify the demo resource registration.")
    if 'router.resource("/parity",' in code:
        raise SystemExit("Fixture already installed. Start from a fresh demo copy.")
    fixture = Path(__file__).with_name("fixture.py.txt").read_text(encoding="utf-8")
    updated = code.replace(anchor, anchor + "\n\n" + fixture)
    compile(updated, str(demo), "exec")
    seed = Path(__file__).with_name("seed.json")
    with demo.with_name("parity24.json").open("xb") as output:
        output.write(seed.read_bytes())
    demo.write_text(updated, encoding="utf-8")


if __name__ == "__main__":
    prepare(Path(sys.argv[1]))
