"""Explicit maintenance export of own pure declarations; never a runtime bridge."""
import json
from pathlib import Path
from typing import get_args

from pydantic import BaseModel, TypeAdapter
from pydantic_core import PydanticUndefined
from fpl_thought.business.schemas import document, canvas
from fpl_thought.business.schemas.workshop import ThoughtNoteIn, ThoughtNoteCreate, ThoughtNotePut, ThoughtNoteTransitionIn, ThoughtAssistantIn
from fpl_thought.business.schemas.knowledge import KnowledgeBaseIn, KnowledgeBasePut, KnowledgeNoteCreate, ThoughtMoveIn
from fpl_thought.business.schemas.operations import ThoughtOperationsIn
from fpl_thought.business.schemas.history import ThoughtHistorySnapshot


def main():
    models = {}
    def collect(annotation):
        if isinstance(annotation,type) and issubclass(annotation,BaseModel):
            if annotation.__name__ in models:
                if models[annotation.__name__] is not annotation:
                    raise ValueError("ambiguous declaration name")
                return
            models[annotation.__name__] = annotation
            for field in annotation.model_fields.values():
                collect(field.annotation)
        else:
            for child in get_args(annotation):
                collect(child)
    for model in (ThoughtNoteIn,ThoughtNoteCreate,ThoughtNotePut,ThoughtNoteTransitionIn,ThoughtAssistantIn,KnowledgeBaseIn,KnowledgeBasePut,KnowledgeNoteCreate,ThoughtMoveIn,ThoughtOperationsIn,ThoughtHistorySnapshot):
        collect(model)
    definitions = {}
    for name,model in sorted(models.items()):
        schema = model.model_json_schema(ref_template="#/$defs/{model}")
        definitions.update(schema.pop("$defs",{}))
        definitions[name] = schema
    defaults = 0
    for name,model in models.items():
        schema = definitions[name]
        if model.model_config.get("extra","ignore") == "ignore":
            schema["x-fpl-extra"] = "ignore"
        for key,field in model.model_fields.items():
            if field.is_required():
                continue
            adapter = TypeAdapter(field.annotation)
            first = adapter.dump_python(field.get_default(call_default_factory=True),mode="json")
            second = adapter.dump_python(field.get_default(call_default_factory=True),mode="json")
            if json.dumps(first,sort_keys=True) != json.dumps(second,sort_keys=True):
                raise ValueError(f"dynamic default requires a native implementation: {name}.{key}")
            if field.default is not PydanticUndefined or field.default_factory is not None:
                schema["properties"][field.alias or key]["default"] = first
                defaults += 1
    target = Path(__file__).resolve().parents[1]/"internal/document"
    target.mkdir(parents=True,exist_ok=True)
    (target/"schema.json").write_text(json.dumps({"$schema":"https://json-schema.org/draft/2020-12/schema","x-fpl-source":"python-baseline-2026-12-03; provider declarations only","$defs":definitions},ensure_ascii=False,indent=2)+"\n")
    facts = {name:sorted(getattr(document,name)) for name in ("NODES","MARKS","INLINE","BLOCKS")}
    facts.update({name:{key:sorted(value) for key,value in getattr(document,name).items()} for name in ("ATTRS","CHILDREN")})
    facts.update(CANVAS_KINDS=sorted(canvas.KINDS),CANVAS_ICONS=sorted(canvas.ICONS))
    (target/"rules.json").write_text(json.dumps(facts,ensure_ascii=False,indent=2)+"\n")
    print(json.dumps({"definitions":len(definitions),"static_defaults":defaults}))


if __name__ == "__main__":
    main()
