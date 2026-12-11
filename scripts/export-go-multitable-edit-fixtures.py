"""Execute reviewed pure operation paths against detached synthetic state only."""
import ast
import asyncio
from copy import deepcopy
import json
from pathlib import Path
from types import SimpleNamespace

from fpl_thought.business.errors import ThoughtError
from fpl_thought.business.multitable.schemas import BatchIn, Snapshot
from fpl_thought.business.multitable.validation import convert_records, validate_snapshot, validate_table


async def main():
    root = Path(__file__).resolve().parents[1]
    source = root / "maintenance/reference-python/python/fpl_thought/business/multitable/use_cases.py"
    cls = next(n for n in ast.parse(source.read_text()).body if isinstance(n, ast.ClassDef) and n.name == "Multitable")
    apply = next(n for n in cls.body if isinstance(n, ast.AsyncFunctionDef) and n.name == "apply")
    storage = root / "maintenance/reference-python/python/fpl_thought/business/multitable/storage.py"
    functions = [n for n in ast.parse(storage.read_text()).body if isinstance(n, ast.FunctionDef) and n.name in {"entities", "changes", "asset_ids"}]
    scope = dict(deepcopy=deepcopy, ThoughtError=ThoughtError, validate_table=validate_table, convert_records=convert_records)
    exec(compile(ast.Module(body=functions, type_ignores=[]), str(storage), "exec"), scope)
    exec(compile(ast.Module(body=[apply], type_ignores=[]), str(source), "exec"), scope)
    base = {"tables": [{"id": "table", "name": "Synthetic", "position": 0, "fields": [{"id": "name", "name": "Name", "type": "text", "position": 0}, {"id": "price", "name": "Price", "type": "number", "position": 1}], "views": [{"id": "grid", "name": "Grid", "position": 0}]}], "records": {"table": [{"id": "one", "position": 0, "values": {"name": "Before", "price": 2}}]}}
    cases = []

    async def add(name, ops, mutate=lambda s: None, **options):
        raw = deepcopy(base); mutate(raw)
        before = Snapshot.model_validate(raw)
        batch = BatchIn.model_validate(dict(expected_revision=0, operations=ops))
        case = dict(name=name, input=raw, batch=batch.model_dump(mode="json"), **options)
        class Fake:
            async def note(self, _): return SimpleNamespace(id="note", revision=0)
            async def commit(self, n, expected, prior, after, **kwargs):
                validate_snapshot(after)
                case.update(expected=after.model_dump(mode="json"), changes=scope["changes"](prior, after))
                return SimpleNamespace(records={})
        async def snapshot(*args): return deepcopy(before)
        scope["snapshot"] = snapshot
        fake = Fake(); fake.session = None
        try:
            result = await scope["apply"](fake, "note", batch, **{k: set(v) for k, v in options.items()})
            case.update(valid=True, changed={k: [r.model_dump(mode="json") for r in rows] for k, rows in result.records.items()})
        except (ThoughtError, ValueError) as error:
            case.update(valid=False, code=getattr(error, "code", "validation_error"))
        assert before == Snapshot.model_validate(raw)
        cases.append(case)
    put = lambda rows: dict(op="records.put", table_id="table", records=rows)
    row = lambda id, text, position=0: dict(id=id, position=position, values=dict(name=text))
    await add("update and append preserve operation order", [put([row("one", "Edited"), row("two", "Added", 1)])])
    await add("last duplicate wins but response preserves submitted rows", [put([row("one", "First"), row("one", "Last")])])
    await add("normalization does not change submitted response", [put([dict(id="one", position=0, values={"name": "", "price": 2.0})])])
    await add("delete missing and existing rows", [dict(op="records.delete", table_id="table", ids=["missing", "one"])])
    await add("unknown table", [dict(op="records.delete", table_id="missing", ids=["one"])])
    await add("cannot delete final table", [dict(op="table.delete", table_id="table")])
    table = deepcopy(base["tables"][0]); table["fields"][1]["type"] = "text"
    await add("field conversion", [dict(op="table.put", table=table)])
    await add("conversion before later record update", [dict(op="table.put", table=table), put([row("one", "After conversion")])])
    table = deepcopy(base["tables"][0]); table["fields"].append(dict(id="attachment", name="File", type="attachment", position=2))
    file_put = put([dict(id="one", position=0, values={"name": "File", "attachment": ["asset"]})])
    await add("attachment allowlist", [dict(op="table.put", table=table), file_put], allowed_assets=["asset"])
    await add("attachment denied", [dict(op="table.put", table=table), file_put], allowed_assets=[])
    table = deepcopy(base["tables"][0]); table["fields"].append(dict(id="reference", name="Ref", type="note", position=2))
    note_put = put([dict(id="one", position=0, values={"name": "Ref", "reference": ["target"]})])
    await add("note allowlist", [dict(op="table.put", table=table), note_put], allowed_notes=["target"])
    await add("new note reference denied", [dict(op="table.put", table=table), note_put], allowed_notes=[])
    def existing(s):
        s["tables"][0] = table
        s["records"]["table"][0]["values"]["reference"] = ["target"]
    await add("unchanged unavailable note retained", [put([dict(id="one", position=0, values={"name": "Renamed", "reference": ["target"]})])], existing, allowed_notes=[])
    target = root / "internal/multitable/testdata/python-edit.json"
    target.write_text(json.dumps(cases, ensure_ascii=False, indent=2) + "\n")
    print(json.dumps(dict(cases=len(cases), valid=sum(c["valid"] for c in cases))))


if __name__ == "__main__": asyncio.run(main())
