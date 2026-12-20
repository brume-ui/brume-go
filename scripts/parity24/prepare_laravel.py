"""Add the #24 form to a disposable copy of the Laravel workbench."""

from pathlib import Path
from shutil import copyfile
import sys


def prepare(root: Path) -> None:
    templates = Path(__file__).resolve().parent
    original = (templates.parents[2] / "brume-laravel").resolve()
    workbench = (root / "workbench").resolve()
    if not workbench.is_relative_to(root) or workbench.is_relative_to(original):
        raise ValueError("Use a separate, disposable workbench copy")
    routes = workbench / "routes/brume.php"
    text = routes.read_text()
    route = (
        r"Route::brumeResource('parity', \Workbench\App\Http\Controllers\ParityController::class)"
        "->names('brume.parity')->menu(false);"
    )
    marker = "Route::brumeResource('compositions',"
    if marker not in text:
        raise ValueError("Expected Laravel workbench routes")
    files = {
        "ParityProduct.php.txt": "app/Models/ParityProduct.php",
        "ParityController.php.txt": "app/Http/Controllers/ParityController.php",
        "parity_migration.php.txt": "database/migrations/2026_12_20_000000_create_parity_products_table.php",
        "seed.json": "database/parity-seed.json",
    }
    for dest in [routes, *(workbench / rel for rel in files.values())]:
        if not dest.resolve().is_relative_to(workbench) or (
            dest.exists() and dest.stat().st_nlink != 1
        ):
            raise ValueError(f"Not an isolated file: {dest}")
    for src, rel in files.items():
        copyfile(templates / src, workbench / rel)
    if route not in text:
        routes.write_text(text.replace(marker, route + "\n" + marker, 1))


if __name__ == "__main__":
    prepare(Path(sys.argv[1]).resolve())
