#!/usr/bin/env python3
"""DPO record-category register gate (T-012, hard constraint 12).

The register lists every migrated table and column. The baseline may only
shrink: a table that leaves the live schema may leave the baseline, and a new
table may not be added to the baseline without a DPO status other than
PENDING-DPO. Live schema matching runs in the integration suite.
"""
from __future__ import annotations

import argparse
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT))
from tools import strict_yaml  # noqa: E402

REGISTER = "governance/record-categories.yaml"
BASELINE = "governance/record-categories.baseline.yaml"
STORES = ("operational", "audit", "analytic", "linkage", "media")


def _tables(doc: dict) -> dict[str, set[str]]:
    out: dict[str, set[str]] = {}
    stores = doc.get("stores") or {}
    for store, body in stores.items():
        tables = (body or {}).get("tables") or {}
        out[store] = set(tables)
    return out


def check(root: Path) -> list[str]:
    errors: list[str] = []
    try:
        register = strict_yaml.load(root / REGISTER) or {}
        baseline = strict_yaml.load(root / BASELINE) or {}
    except (OSError, strict_yaml.YAMLError) as e:
        return [str(e)]
    stores = register.get("stores") or {}
    for store in STORES:
        if store not in stores:
            errors.append(f"{REGISTER}: missing store {store}")
            continue
        tables = (stores[store] or {}).get("tables") or {}
        if not tables:
            errors.append(f"{REGISTER}: store {store} lists no tables")
        for name, entry in tables.items():
            if not isinstance(entry, dict):
                errors.append(f"{REGISTER}: {store}.{name} is not a mapping")
                continue
            for field in ("category", "dpo_status", "columns"):
                if not entry.get(field):
                    errors.append(f"{REGISTER}: {store}.{name} missing {field}")
            status = entry.get("dpo_status")
            if status not in {"pending", "approved"}:
                errors.append(f"{REGISTER}: {store}.{name} dpo_status must be pending or approved")
            if entry.get("category") == "PENDING-DPO" and name not in ((baseline.get("stores") or {}).get(store) or {}).get("tables", {}):
                errors.append(f"{REGISTER}: {store}.{name} is PENDING-DPO but is not in the baseline")
    live = _tables(register)
    base = _tables(baseline)
    for store, names in live.items():
        extra = names - base.get(store, set())
        for name in sorted(extra):
            entry = ((stores.get(store) or {}).get("tables") or {}).get(name) or {}
            if entry.get("dpo_status") != "approved":
                errors.append(f"{REGISTER}: new table {store}.{name} needs dpo_status approved")
    return errors


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--root", default=str(ROOT))
    root = Path(ap.parse_args().root)
    errors = check(root)
    for e in errors:
        print("RECORD-CATEGORIES:", e)
    print(f"record_categories_check: {len(errors)} problem(s)")
    return 1 if errors else 0


if __name__ == "__main__":
    sys.exit(main())
