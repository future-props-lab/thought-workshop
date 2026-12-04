"""Synthetic pure table validation/conversion oracle, no persistence imports."""
from copy import deepcopy
import json
from pathlib import Path

from fpl_thought.business.errors import ThoughtError
from fpl_thought.business.multitable.schemas import FieldSpec,TableSpec,Snapshot,RecordSpec
from fpl_thought.business.multitable.validation import cell,validate_snapshot,validate_table,convert_records


def main():
    cases=[]
    fields=[{"id":"field","name":"Synthetic field","type":kind,"position":0,"options":[{"id":"a","label":"选项 A"},{"id":"b","label":"选项 B"}]} if kind in {"single","multi"} else {"id":"field","name":"Synthetic field","type":kind,"position":0} for kind in ["text","number","checkbox","date","url","single","multi","person","attachment","note"]]
    values=[None,"",False,True,0,1,1.5,"1.0","1_000","１２.５","0x1p0","NaN","true","FALSE","2024-02-29","2025-02-29","0000-01-01","https://example.invalid/path","mailto:test@example.invalid","https://example.invalid:bad/path","https://example.invalid/%zz","a","选项 A","a;b","选项 A;选项 B",[],["a","a"],["a","b"],["member-one"],["a b"],{}]
    for field in fields+[{"id":"field","name":"People","type":"person","position":0,"config":{"allow_multiple":True}}]:
        model=FieldSpec.model_validate(field)
        for index,value in enumerate(values):
            for convert in (False,True):
                case=dict(name=f"{model.type} {'multiple' if model.config.allow_multiple else 'single'} value-{index} convert-{convert}",field=model.model_dump(mode="json"),value=value,convert=convert)
                try:case.update(valid=True,expected=cell(model,deepcopy(value),convert=convert))
                except ThoughtError as error:case.update(valid=False,code=error.code)
                cases.append(case)
    table={"id":"table","name":"Synthetic","position":0,"fields":[{"id":"name","name":"名称","type":"text","position":0},{"id":"price","name":"价格","type":"number","position":1},{"id":"status","name":"状态","type":"single","position":2,"options":[{"id":"a","label":"A"},{"id":"b","label":"B"}]}],"views":[{"id":"grid","name":"Grid","position":0}]}
    snapshots=[]
    def add(name,mutate=lambda s:None):
        value={"tables":[deepcopy(table)],"records":{"table":[{"id":"record","position":0,"values":{"name":"Record","price":1.5,"status":"a"}}]}}
        mutate(value);case=dict(name=name,input=value)
        try:
            state=Snapshot.model_validate(value);validate_snapshot(state);case.update(valid=True,expected=state.model_dump(mode="json"))
        except (ThoughtError,ValueError) as error:case.update(valid=False,code=getattr(error,"code","validation_error"))
        snapshots.append(case)
    add("complete typed table")
    add("numeric display configuration",lambda s:s["tables"][0]["fields"][1].update(config={"decimal_places":2,"use_grouping":True}))
    add("strict decimal configuration rejects float",lambda s:s["tables"][0]["fields"][1].update(config={"decimal_places":2.0}))
    add("wrong field configuration",lambda s:s["tables"][0]["fields"][0].update(config={"use_grouping":False}))
    add("duplicate field rejected",lambda s:s["tables"][0]["fields"][1].update(id="name"))
    add("primary name must remain text",lambda s:s["tables"][0]["fields"][0].update(type="number"))
    add("nonselect options rejected",lambda s:s["tables"][0]["fields"][0].update(options=[{"id":"x","label":"X"}]))
    add("unknown record field rejected",lambda s:s["records"]["table"][0]["values"].update(missing="Value"))
    add("global entity IDs unique",lambda s:s["records"]["table"][0].update(id="grid"))
    add("known selection ID required",lambda s:s["records"]["table"][0]["values"].update(status="missing"))
    add("field grouping",lambda s:s["tables"][0].update(groups=[{"id":"group","name":"Details","field_ids":["price","status"]}]))
    add("group field only once",lambda s:s["tables"][0].update(groups=[{"id":"group-one","name":"One","field_ids":["price"]},{"id":"group-two","name":"Two","field_ids":["price"]}]))
    add("blank group rejected",lambda s:s["tables"][0].update(groups=[{"id":"group","name":" ","field_ids":["price"]}]))
    add("view filters sorts and colors",lambda s:s["tables"][0]["views"][0].update(config={"filters":[{"field_id":"status","operator":"contains","value":"a"}],"sorts":[{"field_id":"price","direction":"desc"}],"group_field_id":"status","color_rules":[{"id":"color","field_id":"price","operator":"gte","value":1}]}))
    add("invalid sort reference",lambda s:s["tables"][0]["views"][0].update(config={"sorts":[{"field_id":"missing"}]}))
    add("invalid column width",lambda s:s["tables"][0]["views"][0].update(config={"column_widths":{"name":79}}))
    add("kanban requires single select stack",lambda s:s["tables"][0]["views"][0].update(type="kanban",config={"stack_field_id":"status"}))
    add("wrong kanban field",lambda s:s["tables"][0]["views"][0].update(type="kanban",config={"stack_field_id":"price"}))
    add("calendar needs date",lambda s:s["tables"][0]["views"][0].update(type="calendar"))
    add("invalid filter operation for field type",lambda s:s["tables"][0]["views"][0].update(config={"filters":[{"field_id":"price","operator":"contains","value":"1"}]}))
    add("removed filter option rejected",lambda s:s["tables"][0]["views"][0].update(config={"filters":[{"field_id":"status","operator":"contains","value":"missing"}]}))
    add("person default deduplicates after validation",lambda s:s["tables"][0]["fields"].append({"id":"person","name":"People","type":"person","position":3,"config":{"allow_multiple":True,"default_user_ids":["a","a"]}}))
    add("single person defaults cannot contain duplicates",lambda s:s["tables"][0]["fields"].append({"id":"person","name":"People","type":"person","position":3,"config":{"default_user_ids":["a","a"]}}))
    conversions=[]
    def conversion(name,mutate,rows=None):
        old=TableSpec.model_validate(deepcopy(table));candidate=deepcopy(table);mutate(candidate);new=TableSpec.model_validate(candidate)
        records=[RecordSpec.model_validate(r) for r in (rows if rows is not None else [{"id":"record","position":0,"values":{"name":"Record","price":1.0,"status":"a"}}])]
        case=dict(name=name,previous=old.model_dump(mode="json"),table=candidate,records=[r.model_dump(mode="json") for r in records])
        try:
            validate_table(new,old);errors=convert_records(new,records,old);case.update(valid=True,expected_table=new.model_dump(mode="json"),expected_records=[r.model_dump(mode="json") for r in records],errors=errors)
        except (ThoughtError,ValueError) as error:case.update(valid=False,code=getattr(error,"code","validation_error"))
        conversions.append(case)
    conversion("convert float to text",lambda t:t["fields"][1].update(type="text"))
    conversion("removed selected option rejected",lambda t:t["fields"][2].update(options=[{"id":"b","label":"B"}]))
    conversion("explicit field removal removes only its cells",lambda t:t["fields"].pop(1))
    conversion("primary field cannot change",lambda t:(t["fields"][0].update(position=5),t["fields"].append({"id":"another","name":"Other","type":"text","position":0})))
    conversion("text to number with underscore",lambda t:t["fields"][1].update(type="number"),rows=[{"id":"record","position":0,"values":{"name":"Record","price":"1_000"}}])
    target=Path(__file__).resolve().parents[1]/"internal/multitable/testdata/python-validation.json";target.parent.mkdir(parents=True,exist_ok=True)
    target.write_text(json.dumps({"cells":cases,"snapshots":snapshots,"conversions":conversions},ensure_ascii=False,indent=2,allow_nan=False)+"\n")
    print(json.dumps({"cell_cases":len(cases),"snapshot_cases":len(snapshots),"conversion_cases":len(conversions)}))


if __name__=="__main__":main()
