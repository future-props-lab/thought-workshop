"""Own-provider pure backup validation oracle; never opens a service or database."""
import ast
from copy import deepcopy
from datetime import UTC, datetime
import hashlib
import json
from pathlib import Path

from fpl_thought.business.errors import ThoughtError
from fpl_thought.business.schemas.document import empty_document, file_ids, validate_document
from fpl_thought.business.schemas.canvas import remap_canvas
from fpl_thought.business.schemas.history import ThoughtHistorySnapshot
from fpl_thought.business.schemas.knowledge import KnowledgeBaseIn
from fpl_thought.business.schemas.workshop import ThoughtNoteIn
from fpl_thought.business.knowledge_tools.schemas import CheckpointOut, TemplateOut
from fpl_thought.business.multitable.schemas import RecordSpec, Snapshot, TableSpec
from fpl_thought.business.multitable.validation import validate_snapshot


def main():
    root = Path(__file__).resolve().parents[1]
    business = root / 'maintenance/reference-python/python/fpl_thought/business'
    sequence = [0]
    def new_id():
        sequence[0] += 1
        return f'00000000-0000-4000-8000-{sequence[0]:012d}'
    scope = dict(ThoughtError=ThoughtError, empty_document=empty_document,
                 file_ids=file_ids, ThoughtHistorySnapshot=ThoughtHistorySnapshot,
                 KnowledgeBaseIn=KnowledgeBaseIn, ThoughtNoteIn=ThoughtNoteIn,
                 CheckpointOut=CheckpointOut, TemplateOut=TemplateOut, RecordSpec=RecordSpec,
                 Snapshot=Snapshot, TableSpec=TableSpec, validate_snapshot=validate_snapshot,
                 datetime=datetime, UTC=UTC, deepcopy=deepcopy, uuid4=new_id)
    scope['remap_canvas'] = remap_canvas
    sources = {}
    def load(relative, names):
        source = business / relative
        tree = ast.parse(source.read_text())
        functions = [n for n in tree.body if isinstance(n, ast.FunctionDef) and n.name in names]
        assert {n.name for n in functions} == set(names)
        exec(compile(ast.Module(body=functions, type_ignores=[]), str(source), 'exec'), scope)
        sources[relative] = hashlib.sha256(source.read_bytes()).hexdigest()
    load('legacy_import.py', ['convert_legacy_backup'])
    load('archive_structure.py', ['convert_v3_folders_to_notes', 'validate_structure'])
    load('history_archive.py', ['validate_history'])
    load('knowledge_tools/archive.py', ['validate_tools'])
    load('multitable/storage.py', ['entities', 'asset_ids'])
    load('multitable/archive.py', ['normalize_entity', 'from_entities', 'archive_assets', 'validate_archive'])
    load('website/archive_import.py', ['archive_times'])
    load('knowledge_tools/references.py', ['remap_references'])
    load('website/archive_import.py', ['remap_images'])
    load('multitable/archive.py', ['remap_embeds'])
    stamp = '2026-01-02T03:04:05'
    home = dict(id='home', knowledge_base_id='library', title='首页', is_home=True,
                parent_id=None, document=empty_document(), schema_version=2)
    note = dict(id='note', knowledge_base_id='library', title='Original', is_home=False,
                parent_id=None, document=empty_document(), schema_version=3, position=0)
    history = dict(id='history', note_id='note', revision=0, title='Original', document=empty_document(),
                   schema_version=3, tags=[], author_id='old-account', author_name='Original author',
                   source='create', created_at=stamp)
    base = dict(format='thought-workshop-backup', version=9, knowledge_bases=[
        dict(id='library', title='Synthetic library', home_note_id='home')],
        folders=[], notes=[home, note], assets=[], history=[history], templates=[], checkpoints=[])
    cases = []
    def run(name, payload):
        sequence[0] = 0
        value = deepcopy(payload)
        case = dict(name=name, input=payload)
        try:
            if value.get('format') != 'thought-workshop-backup' or value.get('version') not in range(1, 10):
                raise ThoughtError('format')
            value = scope['convert_legacy_backup'](value)
            value = scope['convert_v3_folders_to_notes'](value)
            scope['validate_structure'](value)
            scope['validate_history'](value)
            scope['validate_tools'](value)
            scope['validate_archive'](value)
            for group in ('knowledge_bases', 'notes'):
                for record in value.get(group, []):
                    scope['archive_times'](record)
            case['expected'] = dict(
                knowledge_ids=[r['id'] for r in value.get('knowledge_bases', [])],
                note_ids=[r['id'] for r in value.get('notes', [])],
                parents={r['id']: r.get('parent_id') for r in value.get('notes', [])},
                asset_ids=[r['id'] for r in value.get('assets', [])],
                history_ids=[r['id'] for r in value.get('history', [])],
                template_ids=[r['id'] for r in value.get('templates', [])],
                checkpoint_ids=[r['id'] for r in value.get('checkpoints', [])],
                table_ids=sorted(value.get('multitables', {})))
        except (ValueError, TypeError, KeyError, ThoughtError):
            case['error'] = True
        cases.append(case)
    run('complete current note and history', deepcopy(base))
    for group in ['knowledge_bases','notes','assets','history','templates','checkpoints','multitables']:
        value=deepcopy(base);value[group]=None;run('null '+group+' is not an empty collection',value)
    for version in range(3, 10):
        value = deepcopy(base); value['version'] = version
        if version == 3:
            value['folders'] = [dict(id='folder', knowledge_base_id='library', title='Folder')]
            value['notes'][1]['folder_id'] = 'folder'; value['notes'][1].pop('parent_id')
        run(f'format version {version}', value)
    for version in [1, 2]:
        run(f'notebook format {version}', dict(format=base['format'], version=version,
            notebooks=[dict(id='book', title='Notebook')], notes=[dict(id='legacy-note', title='Legacy',
            notebook_id='book', document=empty_document())], assets=[]))
    for name, mutate in [
        ('unknown version', lambda p: p.update(version=10)),
        ('duplicate document', lambda p: p['notes'].append(deepcopy(p['notes'][1]))),
        ('missing home', lambda p: p['notes'].pop(0)),
        ('home parent', lambda p: p['notes'][0].update(parent_id='note')),
        ('home table', lambda p: p['notes'][0].update(kind='multitable')),
        ('home deleted', lambda p: p['notes'][0].update(deleted_at=stamp)),
        ('cross library note', lambda p: p['notes'][1].update(knowledge_base_id='foreign')),
        ('parent cycle', lambda p: p['notes'][1].update(parent_id='note')),
        ('home as parent', lambda p: p['notes'][1].update(parent_id='home')),
        ('negative position', lambda p: p['notes'][1].update(position=-1)),
        ('missing cover', lambda p: p['knowledge_bases'][0].update(cover_asset_id='missing')),
        ('unknown document node', lambda p: p['notes'][1].update(document={'type':'doc','content':[{'type':'futureWidget'}]})),
        ('invalid stored time', lambda p: p['notes'][1].update(created_at='not-a-date')),
        ('duplicate history revision', lambda p: p['history'].append({**deepcopy(p['history'][0]),'id':'history-2'})),
        ('foreign history', lambda p: p['history'][0].update(note_id='missing')),
        ('missing historical original', lambda p: p['history'][0].update(document={'type':'doc','content':[{'type':'image','attrs':{'assetId':'missing'}}]})),
    ]:
        value = deepcopy(base); mutate(value); run(name, value)
    tools = deepcopy(base)
    tools['templates'] = [dict(id='template', name='Reusable', description='', document=empty_document(),
        kind='note', multitable=None, schema_version=3, tags=[], revision=2, created_at=stamp, updated_at=stamp)]
    tools['checkpoints'] = [dict(id='checkpoint', note_id='note', history_id='history', name='Saved', revision=1, created_at=stamp)]
    run('templates and checkpoints with naive UTC times', tools)
    value = deepcopy(tools); value['checkpoints'][0]['note_id'] = 'home'; run('checkpoint references another note history', value)
    value = deepcopy(tools); value['templates'][0]['kind'] = 'multitable'; run('incomplete table template', value)
    fixture = json.loads((root/'internal/multitable/testdata/python-remap.json').read_text())[0]['input']
    tables = deepcopy(base)
    tables['notes'].append(dict(id='table-note', title='Table', kind='multitable',knowledge_base_id='library', document=empty_document()))
    tables['assets'] = [dict(id='file', path='assets/file', filename='original.txt', content_type='text/plain')]
    tables['multitables'] = {'table-note':dict(state=deepcopy(fixture), revision=0, history=[dict(revision=0, changes=[], checkpoint=deepcopy(fixture), author_id='old-author', created_at=stamp)])}
    run('complete table with original attachment', tables)
    for name, mutate in [
        ('missing table journal', lambda p: p['multitables']['table-note'].update(history=[])),
        ('missing table original', lambda p: p.update(assets=[])),
        ('table current differs from journal', lambda p: p['multitables']['table-note']['state']['tables'][0].update(name='Changed')),
        ('table revision before history', lambda p: p['multitables']['table-note']['history'][0].update(revision=1)),
        ('missing table package', lambda p: p.update(multitables={})),
        ('foreign table package', lambda p: p['multitables'].update(foreign=deepcopy(p['multitables']['table-note']))),
    ]:
        value=deepcopy(tables);mutate(value);run(name,value)
    docs=json.loads((root/'internal/document/testdata/python-documents.json').read_text())
    canvas=next(c['document'] for c in docs if c['name']=='canvas v2 image frame edge text')
    documents=[
        ('internal and external references',{'type':'doc','content':[
            {'type':'paragraph','content':[{'type':'documentReference','attrs':{'kind':'note','noteId':'note','label':'Internal'}},{'type':'documentReference','attrs':{'kind':'note','noteId':'outside','label':'External','customLabel':'Kept label'}}]},
            {'type':'documentCard','attrs':{'noteId':'outside','eyebrow':'Card'}},
            {'type':'documentDirectory','attrs':{'parentId':'outside'}}]}),
        ('internal embedded table',{'type':'doc','content':[{'type':'multitableView','attrs':{'noteId':'table-note','tableId':'table','viewId':'view'}}]}),
        ('external embedded table',{'type':'doc','content':[{'type':'multitableView','attrs':{'noteId':'outside','tableId':'table','viewId':'view'}}]}),
        ('canvas original image',canvas),
    ]
    remaps=[]
    for name,doc in documents:
        original=validate_document(deepcopy(doc));warnings=set();notes={'note':'new-note','table-note':'new-table-note'};entities={'table':'new-table','view':'new-view'};assets={'canvas-image':'new-canvas-image'}
        expected=scope['remap_references'](original,notes,portable=True,warnings=warnings)
        scope['remap_images'](expected,assets);scope['remap_embeds'](expected,entities);expected=validate_document(expected)
        remaps.append(dict(name=name,input=original,notes=notes,entities=entities,assets=assets,expected=expected,warnings=sorted(warnings)))
    output=root/'internal/storage/testdata/python-archives.json';output.parent.mkdir(parents=True,exist_ok=True)
    output.write_text(json.dumps(dict(sources=sources,cases=cases,remaps=remaps),ensure_ascii=False,indent=2)+'\n')
    print(json.dumps(dict(cases=len(cases),valid=sum(not c.get('error') for c in cases),remaps=len(remaps))))


if __name__ == '__main__':
    main()
