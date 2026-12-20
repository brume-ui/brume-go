"""Install the parity fixture into a disposable copy of brume-go."""

from pathlib import Path
import shutil
import sys

here = Path(__file__).resolve().parent
demo = (Path(sys.argv[1]) / "cmd/brume-demo").resolve()
main = demo / "main.go"
if main.samefile(here.parents[2] / "brume-go/cmd/brume-demo/main.go"):
    raise SystemExit("Refusing to change the working checkout. Supply a copy.")

code = main.read_text()
anchor = "\tgo cleanUploads(ctx, admin)"
install = """\tif *e2e {
		if err := registerParity(admin, db); err != nil {
			return err
		}
	}
"""
if code.count(anchor) != 1:
    raise SystemExit("Demo startup changed, check fixture registration.")
for source, target in (
    ("fixture.go.txt", "parity_fixture.go"),
    ("seed.json", "parity_seed.json"),
):
    dest = demo / target
    if dest.is_symlink():
        raise SystemExit(f"Unexpected symlink: {dest}")
    shutil.copyfile(here / source, dest)
if install not in code:
    main.write_text(code.replace(anchor, install + anchor))
