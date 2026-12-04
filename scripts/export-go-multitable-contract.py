"""Explicit own-provider multitable declaration export; no database imports."""
import json
from pathlib import Path
from typing import get_args
from pydantic import BaseModel,TypeAdapter
from fpl_thought.business.multitable import schemas


def main():
    models={}
    def collect(annotation):
        if isinstance(annotation,type) and issubclass(annotation,BaseModel):
            if annotation.__name__ in models:return
            models[annotation.__name__]=annotation
            for field in annotation.model_fields.values():collect(field.annotation)
        else:
            for child in get_args(annotation):collect(child)
    for model in (schemas.Snapshot,schemas.BatchIn,schemas.QueryIn,schemas.ConversionIn,schemas.CsvIn,schemas.CsvSource,schemas.Structure,schemas.RecordPage,schemas.RestoreIn):collect(model)
    definitions={}
    for name,model in sorted(models.items()):
        schema=model.model_json_schema(ref_template="#/$defs/{model}")
        definitions.update(schema.pop("$defs",{}));definitions[name]=schema
    for name,model in models.items():
        if model.model_config.get("extra","ignore")=="ignore":definitions[name]["x-fpl-extra"]="ignore"
        for key,field in model.model_fields.items():
            if field.is_required():continue
            adapter=TypeAdapter(field.annotation)
            first=adapter.dump_python(field.get_default(call_default_factory=True),mode="json")
            second=adapter.dump_python(field.get_default(call_default_factory=True),mode="json")
            if json.dumps(first,sort_keys=True)!=json.dumps(second,sort_keys=True):raise ValueError(f"dynamic default requires native code: {name}.{key}")
            definitions[name]["properties"][field.alias or key]["default"]=first
    target=Path(__file__).resolve().parents[1]/"internal/multitable/schema.json";target.parent.mkdir(parents=True,exist_ok=True)
    target.write_text(json.dumps({"$schema":"https://json-schema.org/draft/2020-12/schema","x-fpl-source":"python-baseline-2026-12-03; provider declarations only","$defs":definitions},ensure_ascii=False,indent=2)+"\n")
    print(json.dumps({"definitions":len(definitions)}))


if __name__=="__main__":main()
