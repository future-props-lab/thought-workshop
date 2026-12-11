import os
import sqlite3
import subprocess
import sys
from pathlib import Path
import pytest
from fpl_thought.business.storage.migration_receipts import ThoughtImportReceipt
from fpl_thought.business.storage.migrations.registry import MIGRATIONS
from fpl_thought.business.storage.models import ThoughtKnowledgeBase, ThoughtNoteAsset
from fpl_thought.business.storage.service_models import MODELS
from fpl_thought.runtime.database.migrations import apply, check

def test_thought_schema_owns_every_registered_table_without_external_fks(tmp_path):
    path = tmp_path / 'service.db'
    apply(path, 'thought', MIGRATIONS)
    apply(path, 'thought', MIGRATIONS)
    check(path, 'thought', MIGRATIONS)
    with sqlite3.connect(path.as_uri() + '?mode=ro', uri=True) as db:
        tables = {row[0] for row in db.execute("SELECT name FROM sqlite_master WHERE type='table'")}
        assert tables == {model.__tablename__ for model in (*MODELS, ThoughtImportReceipt)} | {'_fpl_service_schema'}
        assert not tables.intersection({'users', 'visual_assets', 'llm_call_logs', 'integration_external_connections'})
        for table in tables:
            assert all((row[2] in tables for row in db.execute(f'PRAGMA foreign_key_list("{table}")')))
        assert db.execute('PRAGMA foreign_key_check').fetchall() == []
        assert db.execute('PRAGMA integrity_check').fetchone() == ('ok',)
    assert any((fk.target_fullname == 'users.id' for fk in ThoughtKnowledgeBase.__table__.foreign_keys))
    assert any((fk.target_fullname == 'visual_assets.id' for fk in ThoughtNoteAsset.__table__.foreign_keys))
    with pytest.raises(ValueError, match='归属'):
        apply(path, 'models', MIGRATIONS)

def test_thought_models_and_writing_import_without_foreign_orm_or_global_db():
    root = Path(__file__).resolve().parents[2]
    result = subprocess.run([sys.executable, '-c', "\nimport sys\nfrom fpl_thought.business.storage.service_models import MODELS\nfrom fpl_thought.business import assistant\nassert len(MODELS) == 33\nfor name in ('studio.assembly.website.models',\n    'fpl_thought.runtime.database.website',\n    'studio.apps.identity.storage.models.accounts',\n    'studio.apps.model_service.storage.models',\n    'fpl_thought.media.storage.models'):\n    assert name not in sys.modules, name\n"], cwd=root, env={**os.environ, 'PYTHONPATH': str(root / 'maintenance/reference-python/python')}, capture_output=True, text=True, timeout=20)
    assert result.returncode == 0, result.stdout + result.stderr

def test_fresh_process_creates_owned_documents_without_loading_foreign_models(tmp_path):
    root = Path(__file__).resolve().parents[2]
    script = '\nimport asyncio\nimport sys\nfrom pathlib import Path\nfrom fpl_thought.runtime.database.sessions import Database\nfrom fpl_thought.runtime.database.migrations import apply\nfrom fpl_thought.business.storage.migrations.registry import MIGRATIONS\nfrom fpl_thought.business.storage.service_models import MODELS, ACCOUNT_MODELS\nfrom fpl_thought.business.storage.models import ThoughtKnowledgeBase, ThoughtNote\n\nasync def run():\n    root = Path(sys.argv[1])\n    apply(root / "service.db", "thought", MIGRATIONS)\n    database = Database("thought", root, models=MODELS, account_models=ACCOUNT_MODELS)\n    async with database.sessions(info={"owner_user_id": "alpha"}) as session:\n        session.add(ThoughtKnowledgeBase(id="owned-book", owner_user_id="alpha", title="Owned"))\n        await session.flush()\n        session.add(ThoughtNote(\n            id="owned-note", owner_user_id="alpha", knowledge_base_id="owned-book",\n            title="Owned", document={"type": "doc", "content": []},\n            search_text="", kind="note"))\n        await session.commit()\n    await database.close()\n    for name in ("fpl_thought.runtime.database.website",\n        "studio.assembly.website.models",\n        "studio.apps.identity.storage.models.accounts",\n        "studio.apps.model_service.storage.models",\n                 "fpl_thought.media.storage.models"):\n        assert name not in sys.modules, name\nasyncio.run(run())\n'
    result = subprocess.run([sys.executable, '-c', script, str(tmp_path)], cwd=root, env={**os.environ, 'PYTHONPATH': str(root / 'maintenance/reference-python/python')}, capture_output=True, text=True, timeout=20)
    assert result.returncode == 0, result.stdout + result.stderr

def test_fresh_process_commits_note_batch_and_receipt_without_foreign_models(tmp_path):
    root = Path(__file__).resolve().parents[2]
    script = '\nimport asyncio\nimport sys\nfrom pathlib import Path\nfrom cryptography.hazmat.primitives.asymmetric.ed25519 import Ed25519PrivateKey\nfrom sqlalchemy import select\nfrom fpl_thought.business.storage.models import ThoughtKnowledgeBase, ThoughtNote\nfrom fpl_thought.business.schemas.operations import ThoughtOperationsIn\nfrom fpl_thought.runtime.database.project_operations import ProjectOperationReceipt\nfrom fpl_thought.contracts.identity.claims import Actor\nfrom fpl_thought.runtime.database.sessions import Database\nfrom fpl_thought.runtime.database.migrations import apply\nfrom fpl_thought.contracts.asset_library.retention_authority import issue_retention\nfrom fpl_thought.business.storage.migrations.registry import MIGRATIONS\nfrom fpl_thought.business.storage.service_models import ACCOUNT_MODELS, MODELS\nfrom fpl_thought.business.note_retention import apply_operations_with_references\nfrom fpl_thought.business.retention import ThoughtReferences\nfrom fpl_thought.business.storage.retention_records import ThoughtReferenceMutation\n\nclass Remote:\n    def __init__(self, key): self.key = key\n    async def authorize(self, *, change, **kwargs):\n        actor = Actor("alpha", "user", "session", ("studio:write",), session_id="s")\n        return issue_retention(actor, caller="thought", change=change,\n                               private_key=self.key, key_id="k")\n    async def prepare(self, **kwargs): return {"intent_id": "intent", "state": "prepared"}\n\nasync def run():\n    root = Path(sys.argv[1]); apply(root / "service.db", "thought", MIGRATIONS)\n    database = Database("thought", root, models=MODELS, account_models=ACCOUNT_MODELS)\n    key = Ed25519PrivateKey.generate()\n    references = ThoughtReferences(database.sessions, Remote(key), public_key=key.public_key())\n    async with database.sessions(info={"owner_user_id": "alpha"}) as session:\n        session.add(ThoughtKnowledgeBase(id="book", owner_user_id="alpha", title="Book"))\n        await session.flush()\n        session.add(ThoughtNote(id="note", owner_user_id="alpha", knowledge_base_id="book",\n            title="Note", document={"type": "doc", "content": []}, search_text="", kind="note"))\n        await session.commit()\n        body = ThoughtOperationsIn(expected_revision=0, request_id="one", operations=[\n            {"action": "insert", "path": [0], "value": {"type": "paragraph"}}])\n        result = await apply_operations_with_references(session, owner="alpha", author_id=None,\n            note_id="note", body=body, assertion="source", source_method="POST",\n            source_path="/v1/thought-workshop/notes/note/operations", references=references)\n        assert result.revision == 1\n        assert (await session.scalar(select(ProjectOperationReceipt))).request_id == "one"\n        assert (await session.scalar(select(ThoughtReferenceMutation))).state == "commit"\n    await database.close()\n    for name in ("fpl_thought.runtime.database.website",\n        "studio.assembly.website.models",\n        "studio.apps.identity.storage.models.accounts",\n        "studio.apps.model_service.storage.models",\n                 "fpl_thought.media.storage.models"):\n        assert name not in sys.modules, name\nasyncio.run(run())\n'
    result = subprocess.run([sys.executable, '-c', script, str(tmp_path)], cwd=root, env={**os.environ, 'PYTHONPATH': str(root / 'maintenance/reference-python/python')}, capture_output=True, text=True, timeout=20)
    assert result.returncode == 0, result.stdout + result.stderr

async def test_incomplete_thought_assembly_locks_storage_and_cannot_report_ready(tmp_path):
    import httpx
    from cryptography.hazmat.primitives.asymmetric.ed25519 import Ed25519PrivateKey
    from fpl_thought.business.storage.migrations.registry import MIGRATIONS
    from fpl_thought.assembly.application.application import create_app
    from fpl_thought.contracts.gateway.routing import RouteCatalog
    from fpl_thought.runtime.lifecycle.locking import service_lock

    class Client:

        async def close(self):
            pass
    apply(tmp_path / 'service.db', 'thought', MIGRATIONS)
    root = Path(__file__).resolve().parents[2]
    app = create_app(state_root=tmp_path, catalog=RouteCatalog.read(root / 'contracts/ownership.json'), public_key=Ed25519PrivateKey.generate().public_key(), credential='thought-service-credential-' * 2, identity=Client(), retention_client=Client(), assets_peer_credential='assets-peer-credential-' * 2, run_worker=False)
    async with app.router.lifespan_context(app):
        with pytest.raises(RuntimeError, match='另一个实例'):
            with service_lock(tmp_path):
                pass
        async with httpx.AsyncClient(transport=httpx.ASGITransport(app=app), base_url='http://test') as c:
            assert (await c.get('/health')).status_code == 200
            assert (await c.get('/ready')).status_code == 503
            assert (await c.put('/v1/thought-workshop/notes/note', json={})).status_code == 401
    with service_lock(tmp_path):
        pass

def test_thought_assembly_preserves_published_operation_ids(tmp_path):
    from cryptography.hazmat.primitives.asymmetric.ed25519 import Ed25519PrivateKey
    from fpl_thought.assembly.application.application import create_app
    from fpl_thought.contracts.gateway.routing import RouteCatalog
    root = Path(__file__).resolve().parents[2]
    catalog = RouteCatalog.read(root / 'contracts' / 'ownership.json')
    app = create_app(state_root=tmp_path, catalog=catalog, public_key=Ed25519PrivateKey.generate().public_key(), credential='i' * 48, assets_peer_credential='p' * 48, identity=None, retention_client=None, run_worker=False, schema_path=root / 'contracts/source-openapi.json')
    expected = {(entry.method, entry.path): entry.operation_id for entry in catalog.operations if entry.service == 'thought'}
    actual = {(method.upper(), path): operation['operationId'] for path, operations in app.openapi()['paths'].items() if path.startswith('/v1/') for method, operation in operations.items()}
    assert {key: expected[key] for key in actual} == actual
    assert actual.keys() == expected.keys()
