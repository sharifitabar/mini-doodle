"""Q13: the layering rules hold. `import-linter` reads the contracts in pyproject.toml."""

import subprocess
import sys
from pathlib import Path


def test_import_contracts_hold():
    lint_imports = Path(sys.executable).parent / "lint-imports"
    result = subprocess.run([str(lint_imports)], capture_output=True, text=True)
    assert result.returncode == 0, result.stdout + result.stderr
