import json

def test_template_creation_operation_matches_public_contract():
    import json
    from pathlib import Path
    from fastapi import FastAPI
    from fpl_thought.business.transport.mutations_http import router
    app = FastAPI()
    app.include_router(router, prefix='/v1')
    expected = json.loads((Path(__file__).resolve().parents[2] / 'contracts/source-openapi.json').read_text())
    actual = app.openapi()
    path = '/v1/thought-workshop/templates'
    assert actual['paths'][path]['post'] == expected['paths'][path]['post']

def test_template_apply_operation_matches_public_contract():
    import json
    from pathlib import Path
    from fastapi import FastAPI
    from fpl_thought.business.transport.mutations_http import router
    app = FastAPI()
    app.include_router(router, prefix='/v1')
    expected = json.loads((Path(__file__).resolve().parents[2] / 'contracts/source-openapi.json').read_text())
    path = '/v1/thought-workshop/templates/{template_id}/apply'
    assert app.openapi()['paths'][path]['post'] == expected['paths'][path]['post']

def test_note_creation_operations_match_public_contract():
    import json
    from pathlib import Path
    from fastapi import FastAPI
    from fpl_thought.business.transport.mutations_http import router
    app = FastAPI()
    app.include_router(router, prefix='/v1')
    expected = json.loads((Path(__file__).resolve().parents[2] / 'contracts/source-openapi.json').read_text())
    for path in ('/v1/thought-workshop/notes', '/v1/thought-workshop/knowledge-bases/{project_id}/documents'):
        assert app.openapi()['paths'][path]['post'] == expected['paths'][path]['post']

def test_knowledge_base_mutations_match_public_contract():
    import json
    from pathlib import Path
    from fastapi import FastAPI
    from fpl_thought.business.transport.mutations_http import router
    app = FastAPI()
    app.include_router(router, prefix='/v1')
    expected = json.loads((Path(__file__).resolve().parents[2] / 'contracts/source-openapi.json').read_text())
    path = '/v1/thought-workshop/knowledge-bases'
    assert app.openapi()['paths'][path]['post'] == expected['paths'][path]['post']
    path += '/{project_id}'
    assert app.openapi()['paths'][path]['put'] == expected['paths'][path]['put']

def test_account_owned_knowledge_tools_match_public_contract():
    import json
    from pathlib import Path
    from fastapi import FastAPI
    from fpl_thought.business.content_exports_http import router as conversion_router
    from fpl_thought.business.knowledge_tools.http import router
    app = FastAPI()
    app.include_router(router, prefix='/v1/thought-workshop', tags=['thought-workshop'])
    app.include_router(conversion_router, prefix='/v1')
    expected = json.loads((Path(__file__).resolve().parents[2] / 'contracts/source-openapi.json').read_text())
    operations = app.openapi()['paths']
    assert len(operations) == 13
    for path, methods in operations.items():
        for method, operation in methods.items():
            assert operation == expected['paths'][path][method]
