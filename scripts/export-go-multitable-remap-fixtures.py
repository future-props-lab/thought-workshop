"""Pure archive/copy ID remapping oracle; no ORM or application imports."""
import ast
from copy import deepcopy
import json
from pathlib import Path

from fpl_thought.business.multitable.schemas import Snapshot
from fpl_thought.business.multitable.validation import validate_snapshot

def main():
    root=Path(__file__).resolve().parents[1];source=root/'maintenance/reference-python/python/fpl_thought/business/multitable/archive.py'
    functions=[n for n in ast.parse(source.read_text()).body if isinstance(n,ast.FunctionDef) and n.name=='remap_state']
    scope=dict(deepcopy=deepcopy,Snapshot=Snapshot);exec(compile(ast.Module(body=functions,type_ignores=[]),str(source),'exec'),scope)
    query=json.loads((root/'internal/multitable/testdata/python-query.json').read_text())[0]
    table=query['table'];table['groups']=[dict(id='group',name='Grouped',field_ids=['number','status'])]
    config=table['views'][0]['config'];config.update(group_field_id='status',column_order=['name','number'],hidden_fields=['files'],column_widths={'name':200},filters=[dict(field_id='linked',operator='contains',value='note')],sorts=[dict(field_id='number',direction='desc')],color_rules=[dict(id='color',field_id='files',operator='eq',value=['file'],color='#112233')])
    state=Snapshot.model_validate(dict(tables=[table],records={'table':query['records']}));validate_snapshot(state);state=state.model_dump(mode='json')
    mapping={id:'copy_'+id for id in ['table',*[f['id'] for f in table['fields']],*[v['id'] for v in table['views']],*[r['id'] for r in query['records']]]}
    cases=[]
    for name,notes,assets in [('all references remap',{'note':'new-note'},{'file':'new-file'}),('missing external references omitted',{},{}),('same-account references kept',{'note':'note'},{'file':'file'})]:
        before=deepcopy(state);expected=scope['remap_state'](before,mapping,notes,assets)
        assert before==state
        cases.append(dict(name=name,input=state,mapping=mapping,notes=notes,assets=assets,expected=expected.model_dump(mode='json')))
    target=root/'internal/multitable/testdata/python-remap.json';target.write_text(json.dumps(cases,ensure_ascii=False,indent=2)+'\n');print(json.dumps(dict(cases=len(cases))))

if __name__=='__main__':main()
