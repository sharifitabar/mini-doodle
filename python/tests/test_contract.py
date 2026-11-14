"""Q4 parity: every operation in a spec's OpenAPI contract is served with its documented statuses."""

from pathlib import Path

import pytest
import yaml

from minidoodle.main import create_app

SPECS = Path(__file__).resolve().parents[2] / "specs"
CONTRACTS = {
    "spec-001": SPECS / "001-time-slot-management" / "contracts" / "openapi.yaml",
    "spec-002": SPECS / "002-meeting-scheduling" / "contracts" / "openapi.yaml",
    "spec-003": SPECS / "003-availability-query" / "contracts" / "openapi.yaml",
}
METHODS = {"get", "post", "patch", "put", "delete"}


def _operations(contract: Path) -> dict[tuple[str, str], dict]:
    spec = yaml.safe_load(contract.read_text(encoding="utf-8"))
    return {
        (path, method): operation
        for path, item in spec["paths"].items()
        for method, operation in item.items()
        if method in METHODS
    }


@pytest.mark.parametrize("name", CONTRACTS)
def test_every_contract_operation_is_served_with_its_statuses(name):
    served = create_app().openapi()["paths"]
    for (path, method), operation in _operations(CONTRACTS[name]).items():
        assert path in served, f"missing path {path}"
        assert method in served[path], f"missing {method.upper()} {path}"
        documented = {int(code) for code in served[path][method]["responses"]}
        expected = {int(code) for code in operation["responses"]}
        assert not expected - documented, f"{method.upper()} {path} lacks {sorted(expected - documented)}"


@pytest.mark.parametrize("name", CONTRACTS)
def test_operation_ids_match_the_contract(name):
    served = create_app().openapi()["paths"]
    for (path, method), operation in _operations(CONTRACTS[name]).items():
        assert served[path][method]["operationId"] == operation["operationId"]
