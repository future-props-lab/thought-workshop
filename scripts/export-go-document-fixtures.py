"""Synthetic rich-text/canvas oracle from this provider's pure validators."""
from copy import deepcopy
import json
from pathlib import Path

from fpl_thought.business.schemas.document import validate_document, document_text, image_ids, file_ids


def main():
    cases=[]
    paragraph={"type":"paragraph","content":[{"type":"text","text":"中文 🧭 editable"}]}
    def add(name,nodes=None,mutate=lambda d:None):
        doc={"type":"doc","content":deepcopy(nodes if nodes is not None else [paragraph])}
        mutate(doc)
        case={"name":name,"document":doc}
        try:
            validate_document(doc)
            case.update(valid=True,text=document_text(doc),images=sorted(image_ids(doc)),files=sorted(file_ids(doc)))
        except (ValueError,TypeError,AttributeError,OverflowError):
            case.update(valid=False)
        cases.append(case)
    add("Unicode text and emoji preserved")
    add("empty paragraph",[{"type":"paragraph"}])
    add("empty root rejected",[])
    add("unknown node rejected",[{"type":"script"}])
    add("unknown null attribute rejected",mutate=lambda d:d["content"][0].update(attrs={"unknown":None}))
    add("text marks",mutate=lambda d:d["content"][0]["content"][0].update(marks=[{"type":"bold"},{"type":"textStyle","attrs":{"color":"#123456","fontSize":"72px","fontFamily":"serif"}}]))
    add("invalid text style size",mutate=lambda d:d["content"][0]["content"][0].update(marks=[{"type":"textStyle","attrs":{"fontSize":"70px"}}]))
    add("external safe link",mutate=lambda d:d["content"][0]["content"][0].update(marks=[{"type":"link","attrs":{"href":"https://example.invalid/path"}}]))
    add("allowed opaque HTTP link matches legacy",mutate=lambda d:d["content"][0]["content"][0].update(marks=[{"type":"link","attrs":{"href":"http:example"}}]))
    add("javascript link rejected",mutate=lambda d:d["content"][0]["content"][0].update(marks=[{"type":"link","attrs":{"href":"javascript:alert(1)"}}]))
    add("official internal link",mutate=lambda d:d["content"][0]["content"][0].update(marks=[{"type":"link","attrs":{"href":"/apps/thought-workshop/official-knowledge-bases/library/documents/document"}}]))
    add("link control character rejected",mutate=lambda d:d["content"][0]["content"][0].update(marks=[{"type":"link","attrs":{"href":"https://example.invalid/\n"}}]))
    add("non-inline marks rejected",mutate=lambda d:d["content"][0].update(marks=[{"type":"bold"}]))
    add("null children rejected",mutate=lambda d:d["content"][0].update(content=None))
    add("null marks rejected",mutate=lambda d:d["content"][0].update(marks=None))
    add("null attrs rejected",mutate=lambda d:d["content"][0].update(attrs=None))
    add("nontext text rejected",mutate=lambda d:d["content"][0].update(text="unsafe"))
    add("empty text rejected",mutate=lambda d:d["content"][0]["content"][0].update(text=""))
    add("wrong nesting rejected",[{"type":"paragraph","content":[{"type":"paragraph"}]}])
    add("headings and breaks",[{"type":"heading","attrs":{"level":6},"content":[{"type":"text","text":"Heading"},{"type":"hardBreak"},{"type":"inlineMath","attrs":{"latex":"x^2"}}]}])
    add("heading float rejected",[{"type":"heading","attrs":{"level":2.0}}])
    add("heading boolean rejected",[{"type":"heading","attrs":{"level":True}}])
    add("list structures",[{"type":"orderedList","attrs":{"start":1,"type":"1"},"content":[{"type":"listItem","content":[paragraph]}]},{"type":"taskList","content":[{"type":"taskItem","attrs":{"checked":True},"content":[paragraph]}]}])
    add("list requires paragraph first",[{"type":"bulletList","content":[{"type":"listItem","content":[{"type":"horizontalRule"}]}]}])
    add("details summary and content",[{"type":"details","attrs":{"open":False},"content":[{"type":"detailsSummary","content":[{"type":"text","text":"Summary"}]},{"type":"detailsContent","content":[paragraph]}]}])
    add("details order enforced",[{"type":"details","content":[{"type":"detailsContent","content":[paragraph]},{"type":"detailsSummary"}]}])
    add("code text",[{"type":"codeBlock","attrs":{"language":"go"},"content":[{"type":"text","text":"fmt.Println(1)"}]}])
    add("code cannot carry marks",[{"type":"codeBlock","content":[{"type":"text","text":"code","marks":[{"type":"bold"}]}]}])
    add("callout and mermaid",[{"type":"callout","attrs":{"variant":"tip","title":"Tip"},"content":[paragraph]},{"type":"mermaid","attrs":{"source":"graph LR; A-->B"}}])
    add("callout variant required",[{"type":"callout","content":[paragraph]}])
    add("object-valued enum rejected",[{"type":"callout","attrs":{"variant":{}},"content":[paragraph]}])
    add("image caption crop and attachment",[{"type":"image","attrs":{"assetId":"image-id","caption":"Caption","alt":"Alternative","align":"center","width":100,"height":200,"cropLeft":10,"cropTop":0,"cropWidth":90,"cropHeight":100}},{"type":"attachment","attrs":{"assetId":"attachment-id","filename":"中文.pdf","mimeType":"application/pdf","byteSize":123}}])
    add("incomplete image crop rejected",[{"type":"image","attrs":{"assetId":"image-id","cropLeft":0}}])
    add("empty image ID rejected",[{"type":"image","attrs":{"assetId":""}}])
    add("image float dimensions rejected",[{"type":"image","attrs":{"assetId":"image-id","width":100.0}}])
    add("negative attachment size rejected",[{"type":"attachment","attrs":{"assetId":"attachment-id","byteSize":-1}}])
    add("table column widths retain legacy boolean acceptance",[{"type":"table","content":[{"type":"tableRow","content":[{"type":"tableHeader","attrs":{"colspan":1,"rowspan":1,"colwidth":[True,100]},"content":[paragraph]}]}]}])
    add("document references and cards",[{"type":"paragraph","content":[{"type":"documentReference","attrs":{"kind":"note","noteId":"note-id","label":"Target","customLabel":"Chosen"}}]},{"type":"cardGrid","content":[{"type":"documentCard","attrs":{"kind":"official","libraryId":"library","documentId":"document","style":"featured","eyebrow":"Read"}}]},{"type":"documentDirectory","attrs":{"style":"cards","parentId":"parent"}}])
    add("placeholder document card",[{"type":"documentCard"}])
    add("empty card grid",[{"type":"cardGrid"}])
    add("foreign card target shape rejected",[{"type":"documentCard","attrs":{"kind":"official","libraryId":"library"}}])
    add("multitable placeholder",[{"type":"multitableView"}])
    add("incomplete multitable reference rejected",[{"type":"multitableView","attrs":{"noteId":"note"}}])
    scene={"sceneVersion":2,"title":"Canvas","elements":[{"id":"frame","kind":"frame","x":0,"y":0,"width":500,"height":500,"text":"Group","fill":"#FFFFFF","stroke":"#000000"},{"id":"image","kind":"image","x":10.5,"y":20,"width":100,"height":100,"text":"Original","fill":"#FFFFFF","stroke":"#000000","assetId":"canvas-image","parentId":"frame","fontSize":20,"textAlign":"center"}],"edges":[{"id":"edge","source":"frame","target":"image","label":"Connection","arrow":True,"style":"step","sourceAnchor":"bottom","targetAnchor":"top"}]}
    def canvas_case(name,mutate=lambda s:None):
        value=deepcopy(scene);mutate(value);add(name,[{"type":"canvas","attrs":{"scene":value}}])
    canvas_case("canvas v2 image frame edge text")
    canvas_case("canvas duplicate identity rejected",lambda s:s["elements"][1].update(id="frame"))
    canvas_case("canvas self edge rejected",lambda s:s["edges"][0].update(target="frame"))
    canvas_case("canvas missing endpoint rejected",lambda s:s["edges"][0].update(target="missing"))
    canvas_case("canvas image requires asset",lambda s:s["elements"][1].pop("assetId"))
    canvas_case("canvas cannot nest frames",lambda s:s["elements"][0].update(parentId="image"))
    canvas_case("canvas frame requires numeric geometry",lambda s:s["elements"][0].update(width=True))
    canvas_case("canvas strict integer version",lambda s:s.update(sceneVersion=2.0))
    canvas_case("canvas strict font size",lambda s:s["elements"][1].update(fontSize=20.0))
    canvas_case("canvas out of bounds",lambda s:s["elements"][1].update(x=100001))
    canvas_case("canvas unknown field rejected",lambda s:s.update(script="unsafe"))
    canvas_case("canvas v1 does not accept v2 styles",lambda s:s.update(sceneVersion=1))
    def deeply_nested(d):
        for _ in range(34):
            d["content"]=[{"type":"blockquote","content":d["content"]}]
    add("depth bounded",mutate=deeply_nested)
    add("node count bounded",[{"type":"paragraph"} for _ in range(20001)])
    target=Path(__file__).resolve().parents[1]/"internal/document/testdata/python-documents.json"
    target.parent.mkdir(parents=True,exist_ok=True)
    target.write_text(json.dumps(cases,ensure_ascii=False,indent=2)+"\n")
    print(json.dumps({"cases":len(cases),"valid":sum(c["valid"] for c in cases)}))


if __name__ == "__main__":
    main()
