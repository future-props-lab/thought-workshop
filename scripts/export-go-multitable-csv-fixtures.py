"""Pure CSV parsing and preview oracle from provider-owned source functions."""
import ast
import csv
import io
import json
from pathlib import Path

from fpl_thought.business.errors import ThoughtError
from fpl_thought.business.multitable.schemas import CsvSource, CsvPreview
from fpl_thought.business.multitable.validation import cell, validate_table


def main():
    root=Path(__file__).resolve().parents[1]
    source=root/"maintenance/reference-python/python/fpl_thought/business/multitable/csv_exchange.py"
    functions=[n for n in ast.parse(source.read_text()).body if isinstance(n,ast.FunctionDef) and n.name in {"parse","preview"}]
    scope=dict(csv=csv,io=io,ThoughtError=ThoughtError,CsvPreview=CsvPreview,cell=cell,validate_table=validate_table)
    exec(compile(ast.Module(body=functions,type_ignores=[]),str(source),"exec"),scope)
    cases=[]
    def add(name,text,header=True,**kwargs):
        body=dict(csv=text,header=header,**kwargs);case=dict(name=name,input=body)
        try:
            result=scope["preview"](CsvSource.model_validate(body));case.update(valid=True,expected=result.model_dump(mode="json"))
        except (ThoughtError,ValueError) as error:case.update(valid=False,code=getattr(error,"code","validation_error"))
        cases.append(case)
    for index,text in enumerate(["","a,b\nc,d","a,b\r\nc,d","a,b\rc,d","a\"b,c","\"a\"x,b","\"a\" ,b","\"a","\n","\r","\r\n",",","a,"," a,b","\"a\r\nb\",c","a,b\nc,d\r","\"a\"\r\nx,y","a,b\n\nc,d","\ufeff\ufeffName,Value\n中文,1","a,b\r\r\nc,d","\"a\"\"b\",c","\"\",","a,b\nlast,",'a,b\n"line\nline",x']):
        for header in (False,True):add(f"dialect-{index}-header-{header}",text,header)
    table=dict(id="table",name="Synthetic",position=0,fields=[dict(id="name",name="Name",type="text",position=0),dict(id="price",name="Price",type="number",position=1)],views=[dict(id="grid",name="Grid",position=0)])
    add("typed numeric conversion and blank cell","Name,Price\nRow,1_000\nEmpty,",table=table,mapping=["name","price"])
    add("typed invalid cells and row length","Name,Price\nRow,nope\nMissing\nToo,many,columns",table=table,mapping=["name","price"])
    add("unknown mapped field","Name,Price\nRow,2",table=table,mapping=["name","missing"])
    add("duplicate mapped field","Name,Price\nRow,2",table=table,mapping=["name","name"])
    add("skipped fields","Name,Price\nRow,Anything",table=table,mapping=["name",None])
    add("too many columns",",".join("x" for _ in range(51)),False)
    add("too many rows","Name\n"+"x\n"*5001)
    add("preview shows first twenty only","Name\n"+"x\n"*25)
    target=root/"internal/multitable/testdata/python-csv.json"
    target.write_text(json.dumps(cases,ensure_ascii=False,indent=2)+"\n")
    print(json.dumps(dict(cases=len(cases),valid=sum(c["valid"] for c in cases))))


if __name__=="__main__":main()
