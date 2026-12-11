"""Pure article authorization oracle; platform roles do not imply visibility."""
import ast
import itertools
import json
from pathlib import Path
from types import SimpleNamespace

def main():
    root=Path(__file__).resolve().parents[1];source=root/'maintenance/reference-python/python/fpl_thought/business/publication/access.py'
    functions=[n for n in ast.parse(source.read_text()).body if isinstance(n,ast.FunctionDef) and n.name=='effective_role'];scope={};exec(compile(ast.Module(body=functions,type_ignores=[]),str(source),'exec'),scope)
    cases=[]
    for owner,platform,original,member,visibility,read_only,editable in itertools.product([True,False],['admin','user'],[None,'read','edit','manage'],[None,'read','edit','manage'],['public','members'],[True,False],[[],['admin'],['user']]):
        policy=dict(owner_user_id='source',read_only=read_only,editable_platform_roles=editable);actor=dict(user_id='source' if owner else 'viewer',platform_role=platform)
        result=scope['effective_role'](SimpleNamespace(**policy),SimpleNamespace(**actor),original,member,visibility)
        cases.append(dict(policy=policy,actor=actor,original=original,member=member,visibility=visibility,expected=result))
    target=root/'internal/community/testdata/python-access.json';target.parent.mkdir(parents=True,exist_ok=True);target.write_text(json.dumps(cases,ensure_ascii=False,indent=2)+'\n');print(json.dumps(dict(cases=len(cases))))

if __name__=='__main__':main()
