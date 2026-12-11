"""Synthetic editor operation oracle; executes only the reviewed pure transform."""
import ast
from copy import deepcopy
import hashlib
import json
from pathlib import Path
from types import SimpleNamespace

from fpl_thought.business.schemas.workshop import ThoughtNoteIn,ThoughtNotePut
from fpl_thought.business.schemas.operations import ThoughtOperationsIn
from fpl_thought.runtime.operation_errors import OperationError


def main():
    root=Path(__file__).resolve().parents[1]
    source=root/"maintenance/reference-python/python/fpl_thought/business/operations.py"
    functions=[node for node in ast.parse(source.read_text()).body if isinstance(node,ast.FunctionDef) and node.name=="transform"]
    if len(functions)!=1:
        raise ValueError("review editor transform before exporting")
    scope=dict(deepcopy=deepcopy,OperationError=OperationError,ThoughtNotePut=ThoughtNotePut)
    exec(compile(ast.Module(body=functions,type_ignores=[]),str(source),"exec"),scope)
    document={"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"中文🧭 test"}]},{"type":"paragraph","content":[{"type":"text","text":"Second"}]}]}
    cases=[]
    def add(name,operations,mutate=lambda d:None):
        doc=deepcopy(document);mutate(doc)
        current=SimpleNamespace(**ThoughtNoteIn(knowledge_base_id="library",title="Synthetic",document=doc).model_dump())
        batch={"request_id":"edit-once","expected_revision":0,"operations":operations}
        body=ThoughtOperationsIn.model_validate(batch)
        case=dict(name=name,document=doc,batch=batch,fingerprint=hashlib.sha256(json.dumps(body.model_dump(mode="json"),ensure_ascii=False,sort_keys=True).encode()).hexdigest())
        try:
            result=scope["transform"](current,body)
            case.update(valid=True,expected=result.document)
        except (ValueError,OperationError):
            case.update(valid=False)
        cases.append(case)
    add("replace Unicode code point",[{"action":"replace_text","path":[0,0],"start":2,"end":3,"text":"✅"}])
    add("append text to existing node",[{"action":"replace_text","path":[0,0],"start":8,"text":"!"}])
    add("remove complete text node keeps empty paragraph",[{"action":"replace_text","path":[0,0],"start":0,"text":""}])
    add("text range too large",[{"action":"replace_text","path":[0,0],"end":100,"text":"x"}])
    add("text operation requires text node",[{"action":"replace_text","path":[0],"text":"x"}])
    add("insert editable heading",[{"action":"insert","path":[0],"value":{"type":"heading","attrs":{"level":2},"content":[{"type":"text","text":"Heading"}]}}])
    add("insert at end",[{"action":"insert","path":[2],"value":{"type":"horizontalRule"}}])
    add("insert outside range rejected",[{"action":"insert","path":[3],"value":{"type":"paragraph"}}])
    add("replace whole subtree",[{"action":"replace","path":[0],"value":{"type":"codeBlock","content":[{"type":"text","text":"native Go"}]}}])
    add("remove paragraph",[{"action":"remove","path":[0]}])
    add("move within same siblings",[{"action":"move","path":[0],"target_index":1}])
    add("move requires valid destination",[{"action":"move","path":[0],"target_index":2}])
    add("negative path rejected",[{"action":"remove","path":[-1]}])
    add("missing nested path rejected",[{"action":"remove","path":[2,0]}])
    add("set text marks",[{"action":"set_marks","path":[0,0],"marks":[{"type":"bold"},{"type":"link","attrs":{"href":"mailto:test@example.invalid"}}]}])
    add("block marks rejected after transformation",[{"action":"set_marks","path":[0],"marks":[{"type":"bold"}]}])
    add("set and merge attributes",[{"action":"set_attrs","path":[0],"value":{"textAlign":"right"}}])
    add("unknown attrs rejected",[{"action":"set_attrs","path":[0],"value":{"onclick":"unsafe"}}])
    add("multi operation insert then modify remains detached",[{"action":"insert","path":[0],"value":{"type":"paragraph","content":[{"type":"text","text":"Before"}]}},{"action":"replace_text","path":[0,0],"start":0,"text":"After"}])
    add("integral float indices retain canonical receipt",[{"action":"move","path":[0.0],"target_index":1.0}])
    target=root/"internal/document/testdata/python-operations.json"
    target.write_text(json.dumps(cases,ensure_ascii=False,indent=2)+"\n")
    print(json.dumps({"cases":len(cases),"valid":sum(c["valid"] for c in cases)}))


if __name__=="__main__":
    main()
