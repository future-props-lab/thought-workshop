"""Run the provider's reviewed SQL builder against isolated synthetic SQLite."""
import ast
from copy import deepcopy
import json
from pathlib import Path

from sqlalchemy import JSON,String,Integer,and_,case,cast,create_engine,exists,func,or_,select
from sqlalchemy.orm import DeclarativeBase,Session,Mapped,mapped_column
from fpl_thought.business.errors import ThoughtError
from fpl_thought.business.multitable.schemas import TableSpec,QueryIn,RecordSpec
from fpl_thought.business.multitable.validation import validate_table

class Base(DeclarativeBase):pass
class DataRecord(Base):
    __tablename__="thought_data_records"
    id:Mapped[str]=mapped_column(String,primary_key=True)
    table_id:Mapped[str]=mapped_column(String)
    position:Mapped[int]=mapped_column(Integer)
    values:Mapped[dict]=mapped_column(JSON)


def main():
    root=Path(__file__).resolve().parents[1];source=root/"maintenance/reference-python/python/fpl_thought/business/multitable/query.py"
    functions=[n for n in ast.parse(source.read_text()).body if isinstance(n,ast.FunctionDef) and n.name=="statement"]
    scope=dict(DataRecord=DataRecord,ThoughtError=ThoughtError,String=String,and_=and_,case=case,cast=cast,exists=exists,func=func,or_=or_,select=select,json=json)
    exec(compile(ast.Module(body=functions,type_ignores=[]),str(source),"exec"),scope)
    fields=[dict(id=id,name=id,type=kind,position=i) for i,(id,kind) in enumerate([("name","text"),("number","number"),("status","single"),("tags","multi"),("people","person"),("checked","checkbox"),("linked","note"),("files","attachment"),("date","date")])]
    fields[2]["options"]=[dict(id="a",label="Z label"),dict(id="b",label="A 'label")]
    fields[3]["options"]=[dict(id="one",label="北京 STRAßE"),dict(id="two",label="第二项")]
    fields[4]["config"]=dict(allow_multiple=True)
    table=dict(id="table",name="Synthetic SQL",position=0,fields=fields,views=[dict(id="grid",name="Grid",position=0)])
    records=[dict(id="a",position=3,values=dict(name="Literal %_ / row",number=2,status="a",tags=["one"],people=["member"],checked=True,linked=["note"],files=["file"],date="2024-02-29")),dict(id="b",position=1,values=dict(name="北京",number=10,status="b",tags=["two","one"],people=["other"],checked=False,date="2025-01-01")),dict(id="c",position=1,values=dict(name="Empty",number=None,status=None,tags=[],people=None,checked=None)),dict(id="d",position=0,values=dict(name="",number=-1,status="a",tags=["two"],people=["member","other"],checked=True)),dict(id="e",position=5,values={}),dict(id="f",position=2,values=dict(name="Case ASCII",number=2.5,status="b",tags=["one"],people=["other"]))]
    engine=create_engine("sqlite://");Base.metadata.create_all(engine)
    with Session(engine) as session:
        session.add_all(DataRecord(table_id="table",**r) for r in records);session.add(DataRecord(id="foreign",table_id="different",position=0,values={"name":"never visible"}));session.commit()
        cases=[]
        def add(name,config=None,query=None):
            value=deepcopy(table)
            if config is not None:value["views"][0]["config"]=config
            model=TableSpec.model_validate(value);validate_table(model)
            request=QueryIn.model_validate(dict(view_id="grid",limit=2,offset=1,**(query or {})))
            case=dict(name=name,table=model.model_dump(mode="json"),records=records,query=request.model_dump(mode="json"))
            try:
                stmt,predicates,cfg=scope["statement"](model,request)
                items=list(session.scalars(stmt.offset(request.offset).limit(request.limit)))
                total=session.scalar(select(func.count()).select_from(DataRecord).where(*predicates))
                groups={}
                if cfg and cfg.group_field_id:
                    group=func.json_extract(DataRecord.values,'$."'+cfg.group_field_id+'"')
                    groups={str(int(key) if isinstance(key,float) and key.is_integer() else key) if key is not None else "":count for key,count in session.execute(select(group,func.count()).where(*predicates).group_by(group))}
                case.update(valid=True,ids=[r.id for r in items],total=total,groups=groups)
            except ThoughtError as error:case.update(valid=False,code=error.code)
            cases.append(case)
        add("default order")
        for text in ["%_","/","北京","strasse","第二","Case","never visible","%' OR 1=1 --"]:add("search "+text,query=dict(search=text))
        for field,kind,value in [("name","text","Case"),("number","number",2),("status","single","a"),("tags","multi","one"),("people","person","member"),("checked","checkbox",True),("linked","note","note"),("files","attachment","file"),("date","date","2025-01-01")]:
            ops=["eq","ne","empty","not_empty"]
            if kind in {"number","date"}:ops += ["gt","gte","lt","lte"]
            elif kind not in {"checkbox"}:ops += ["contains"]
            for op in ops:
                argument=None if op in {"empty","not_empty"} else value
                if kind in {"multi","note","attachment"} or kind=="person":
                    if op in {"eq","ne"}:argument=[value]
                add(field+" "+op,dict(filters=[dict(field_id=field,operator=op,value=argument)]))
        add("ne null includes all",dict(filters=[dict(field_id="number",operator="ne",value=None)]))
        add("eq null",dict(filters=[dict(field_id="number",operator="eq",value=None)]))
        add("combined all",dict(filters=[dict(field_id="number",operator="gte",value=2),dict(field_id="status",operator="eq",value="b")]))
        add("combined any",dict(filter_mode="any",filters=[dict(field_id="number",operator="lt",value=0),dict(field_id="name",operator="contains",value="北京")]))
        add("group labels sorted and raw IDs counted",dict(group_field_id="status",sorts=[dict(field_id="number",direction="desc")]))
        add("number groups",dict(group_field_id="number"))
        add("ascending and descending sorts",dict(sorts=[dict(field_id="checked",direction="desc"),dict(field_id="number",direction="asc")]))
        target=root/"internal/multitable/testdata/python-query.json";target.write_text(json.dumps(cases,ensure_ascii=False,indent=2)+"\n")
        print(json.dumps(dict(cases=len(cases))))


if __name__=="__main__":main()
