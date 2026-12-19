"""Run from a checkout containing the three sibling repositories."""

from pathlib import Path
import json
import subprocess
import sys

go = Path(__file__).resolve().parents[1]
root = go.parent
sys.path.insert(0, str(root / "brume-python"))
from brume import Field

data = (go / "form/testdata/promotions.json").read_text()
rule = ("all", ("qty", "gte", 2), ("qty", "lt", 10), ("tags", "contains", "vip"))
field = Field("discount", "Discount", enable_when=rule)
rows = json.loads(data)
for r in rows:
    if field.writable(r) != r["want"]:
        raise ValueError(r)
subprocess.run(
    [
        "php",
        "-r",
        r"""
require "vendor/autoload.php";
[$ast,$rows]=json_decode(stream_get_contents(STDIN),true,512,JSON_THROW_ON_ERROR);
$condition=Brume\Form\Conditions::fromArray($ast);
foreach ($rows as $row) {
    if ($condition->evaluate($row)!==$row["want"]) throw new Exception(json_encode($row));
}
""",
    ],
    cwd=root / "brume-laravel",
    input=json.dumps([field.schema()["enableWhen"], rows]),
    text=True,
    check=True,
)
subprocess.run(
    ["go", "test", "./form", "-run", "^TestSharedPromotions$", "-count=1"],
    cwd=go,
    check=True,
)
print(f"{len(rows)} promotion decisions matched across three adapters")
writes = (go / "form/testdata/promotion-writes.json").read_bytes()
for fixture in (
    root / "brume-laravel/tests/Feature/Form/promotion-writes.json",
    root / "brume-python/tests/promotion-writes.json",
):
    if fixture.read_bytes() != writes:
        raise SystemExit(f"Promotion fixture drift: {fixture}")
subprocess.run(
    ["go", "test", "-count=1", "-run", "^TestPromotionWrites$", "."],
    cwd=go / "dbtest",
    check=True,
)
subprocess.run(
    [
        sys.executable,
        "-m",
        "pytest",
        "-q",
        "tests/test_behavior.py::test_promotion_writes",
    ],
    cwd=root / "brume-python",
    check=True,
)
subprocess.run(
    ["vendor/bin/pest", "tests/Feature/Form/PromotionWriteTest.php"],
    cwd=root / "brume-laravel",
    check=True,
)
