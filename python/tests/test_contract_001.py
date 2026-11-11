"""Q4 parity for specification 001: each contract operation is served with its statuses."""

from pathlib import Path

import yaml

from minidoodle.main import create_app

CONTRACT = (
    Path(__file__).resolve().parents[2] / "specs" / "001-time-slot-management" / "contracts" / "openapi.yaml"
)


def _contract_operations() -> dict[tuple[str, str], set[int]]:
    spec = yaml.safe_load(CONTRACT.read_text(encoding="utf-8"))
    operations: dict[tuple[str, str], set[int]] = {}
    for path, item in spec["paths"].items():
        for method, operation in item.items():
            if method in {"get", "post", "patch", "put", "delete"}:
                operations[(path, method)] = {int(code) for code in operation["responses"]}
    return operations


def test_every_contract_operation_is_served_with_its_statuses():
    served = create_app().openapi()["paths"]
    for (path, method), statuses in _contract_operations().items():
        assert path in served, f"missing path {path}"
        assert method in served[path], f"missing {method.upper()} {path}"
        documented = {int(code) for code in served[path][method]["responses"]}
        missing = statuses - documented
        assert not missing, f"{method.upper()} {path} does not document {sorted(missing)}"


def test_operation_ids_match_the_contract():
    served = create_app().openapi()["paths"]
    spec = yaml.safe_load(CONTRACT.read_text(encoding="utf-8"))
    for path, item in spec["paths"].items():
        for method, operation in item.items():
            if method in {"get", "post", "patch", "put", "delete"}:
                assert served[path][method]["operationId"] == operation["operationId"]
