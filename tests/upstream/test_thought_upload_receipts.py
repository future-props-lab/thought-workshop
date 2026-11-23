import hashlib
import io
import pytest
from starlette.datastructures import UploadFile
from fpl_thought.contracts.thought_workshop.thought_uploads import ThoughtUploadDescription
from fpl_thought.runtime.database.migrations import apply
from fpl_thought.runtime.database.sessions import Database
CONTENT = b'\x89PNG\r\n\x1a\nsynthetic image bytes'

def description(content=CONTENT, *, kind='image', filename='image.png'):
    return ThoughtUploadDescription(kind, filename, 'image/png', len(content), hashlib.sha256(content).hexdigest())

def incoming(content=CONTENT):
    return UploadFile(io.BytesIO(content), filename='image.png')

def test_upload_delegation_matches_kind_caller_method_id_and_digest_exactly():
    from dataclasses import replace
    from fpl_thought.contracts.identity.delegation import RequestGrant
    from fpl_thought.contracts.thought_workshop.thought_assets import upload_grant
    from fpl_thought.contracts.thought_workshop.thought_uploads import upload_path
    desc = description()
    grant = RequestGrant('thought', 'thought.library.upload', 'POST', '/v1/thought-workshop/images', 'assets', 'POST', upload_path('image', 'one', desc.fingerprint))
    assert upload_grant(grant)
    assert upload_grant(replace(grant, source_path='/v1/thought-workshop/attachments', target_path=upload_path('attachment', 'one', desc.fingerprint)))
    for denied in (replace(grant, caller='models'), replace(grant, purpose='thought.library.read'), replace(grant, source_method='PUT'), replace(grant, target_method='DELETE'), replace(grant, target_service='thought'), replace(grant, source_path='/v1/thought-workshop/attachments'), replace(grant, source_path='/v1/thought-workshop/community/publications/pub/uploads'), replace(grant, target_path=grant.target_path + '/extra'), replace(grant, target_path=grant.target_path.replace('/one/', '/../')), replace(grant, target_path=grant.target_path.upper())):
        assert not upload_grant(denied)

async def test_thought_staging_preserves_bytes_until_confirmed_receipt(tmp_path, monkeypatch):
    from fpl_thought.business.storage.migrations.registry import MIGRATIONS as THOUGHT_MIGRATIONS
    from fpl_thought.business.storage.service_models import ACCOUNT_MODELS
    from fpl_thought.business.storage.service_models import MODELS as THOUGHT_MODELS
    from fpl_thought.business.storage.upload_records import ThoughtUploadIntent
    from fpl_thought.business.uploads.upload_intents import confirm_upload, stage_path, stage_upload
    apply(tmp_path / 'service.db', 'thought', THOUGHT_MIGRATIONS)
    db = Database('thought', tmp_path, models=THOUGHT_MODELS, account_models=ACCOUNT_MODELS)
    desc = description()
    path = stage_path(tmp_path, 'alpha', 'one', desc.fingerprint)
    async with db.sessions(info={'owner_user_id': 'alpha'}) as session:
        result = await stage_upload(session, root=tmp_path, owner='alpha', request_id='one', description=desc, incoming=incoming())
        assert result.state == 'staged' and path.read_bytes() == CONTENT
        assert path.stat().st_mode & 511 == 384
    async with db.sessions(info={'owner_user_id': 'beta'}) as session:
        assert await session.get(ThoughtUploadIntent, ('alpha', 'one')) is None
    async with db.sessions(info={'owner_user_id': 'alpha'}) as session:
        real_commit = session.commit

        async def lost():
            await real_commit()
            raise RuntimeError('lost confirmation')
        monkeypatch.setattr(session, 'commit', lost)
        with pytest.raises(RuntimeError, match='lost confirmation'):
            await confirm_upload(session, root=tmp_path, owner='alpha', request_id='one', description=desc, asset_id='asset')
        assert path.read_bytes() == CONTENT
    async with db.sessions(info={'owner_user_id': 'alpha'}) as session:
        row = await session.get(ThoughtUploadIntent, ('alpha', 'one'))
        assert row.state == 'confirmed' and row.result == {'asset_id': 'asset'}
        await session.rollback()
        await confirm_upload(session, root=tmp_path, owner='alpha', request_id='one', description=desc, asset_id='asset')
        assert not path.exists()
    await db.close()

async def test_failed_staging_does_not_publish_intent_or_keep_partial_bytes(tmp_path):
    from fpl_thought.business.storage.migrations.registry import MIGRATIONS as THOUGHT_MIGRATIONS
    from fpl_thought.business.storage.service_models import ACCOUNT_MODELS
    from fpl_thought.business.storage.service_models import MODELS as THOUGHT_MODELS
    from fpl_thought.business.storage.upload_records import ThoughtUploadIntent
    from fpl_thought.business.uploads.upload_intents import stage_path, stage_upload
    apply(tmp_path / 'service.db', 'thought', THOUGHT_MIGRATIONS)
    db = Database('thought', tmp_path, models=THOUGHT_MODELS, account_models=ACCOUNT_MODELS)
    desc = description(CONTENT + b'x')
    path = stage_path(tmp_path, 'alpha', 'one', desc.fingerprint)
    async with db.sessions(info={'owner_user_id': 'alpha'}) as session:
        with pytest.raises(Exception, match='摘要或长度'):
            await stage_upload(session, root=tmp_path, owner='alpha', request_id='one', description=desc, incoming=incoming())
        assert not path.exists()
        assert await session.get(ThoughtUploadIntent, ('alpha', 'one')) is None
    await db.close()

async def test_staged_transport_delegates_exact_upload_and_preserves_unknown_result(tmp_path, monkeypatch):
    import httpx
    from fpl_thought.business.uploads.upload_transport import send_staged_upload
    from fpl_thought.contracts.gateway.routing import RouteCatalog
    from fpl_thought.contracts.thought_workshop.thought_uploads import upload_path
    from fpl_thought.runtime.http.capability_client import CapabilityDenied, CapabilityUnavailable
    desc = description()
    staged = tmp_path / 'staged'
    staged.write_bytes(CONTENT)
    calls = []
    failure = False
    signature_mode = 'valid'
    monkeypatch.setattr('fpl_thought.business.uploads.upload_transport.secrets.token_hex', lambda _n: 'b' * 32)
    target = upload_path('image', 'one', desc.fingerprint)

    async def handle(request):
        calls.append(request)
        if request.url.host == 'identity':
            import json
            grant = json.loads(request.content)
            assert grant['source_path'] == '/v1/thought-workshop/images'
            assert grant['target_path'] == target
            assert grant['assertion'] == 'signed-source'
            return httpx.Response(200, json={'assertion': 'delegated'})
        assert request.url.path == target
        assert request.headers['x-fpl-context'] == 'delegated'
        assert 'cookie' not in request.headers and 'authorization' not in request.headers
        assert await request.aread() == CONTENT
        if failure:
            raise httpx.ReadTimeout('lost response', request=request)
        response = httpx.Response(200, json={'id': 'asset', 'project_id': None, 'folder_id': None, 'original_filename': 'image.png', 'display_name': 'image.png', 'media_kind': 'image', 'mime_type': 'image/png', 'byte_size': len(CONTENT), 'revision': 0, 'created_at': '2026-01-01', 'updated_at': '2026-01-01', 'source': 'library', 'is_reference': False, 'reference_id': None})
        from fpl_thought.contracts.thought_workshop.thought_uploads import ThoughtUploadReceiptAuthenticator
        if signature_mode != 'missing':
            response.headers['X-Fpl-Upload-Receipt'] = ThoughtUploadReceiptAuthenticator('u' * 48).sign(method='POST', owner='alpha', request_id='one', fingerprint=desc.fingerprint, nonce='a' * 32 if signature_mode == 'stale' else request.headers['x-fpl-upload-nonce'], body=response.content)
        return response
    options = dict(path=staged, description=desc, request_id='one', owner='alpha', assertion='signed-source', source_path='/v1/thought-workshop/images', credential='c' * 48, receipt_credential='u' * 48, catalog=RouteCatalog.read(__import__('pathlib').Path(__file__).resolve().parents[2] / 'contracts/ownership.json'), transport=httpx.MockTransport(handle))
    receipt = await send_staged_upload(**options)
    assert receipt.id == 'asset'
    assert len(calls) == 2 and staged.read_bytes() == CONTENT
    signature_mode = 'missing'
    with pytest.raises(CapabilityUnavailable):
        await send_staged_upload(**options)
    assert staged.read_bytes() == CONTENT
    signature_mode = 'stale'
    with pytest.raises(CapabilityUnavailable):
        await send_staged_upload(**options)
    assert staged.read_bytes() == CONTENT
    signature_mode = 'valid'
    with pytest.raises(CapabilityUnavailable):
        await send_staged_upload(**{**options, 'owner': 'beta'})
    assert staged.read_bytes() == CONTENT
    failure = True
    with pytest.raises(CapabilityUnavailable):
        await send_staged_upload(**options)
    assert len(calls) == 10 and staged.read_bytes() == CONTENT
    with pytest.raises(CapabilityDenied):
        await send_staged_upload(**{**options, 'source_path': '/v1/thought-workshop/attachments'})
    assert len(calls) == 10

async def test_delivery_timeout_keeps_intent_and_source_for_exact_replay(tmp_path, monkeypatch):
    from fpl_thought.business.storage.migrations.registry import MIGRATIONS as THOUGHT_MIGRATIONS
    from fpl_thought.business.storage.service_models import ACCOUNT_MODELS
    from fpl_thought.business.storage.service_models import MODELS as THOUGHT_MODELS
    from fpl_thought.business.storage.upload_records import ThoughtUploadIntent
    from fpl_thought.business.uploads import upload_transport
    from fpl_thought.business.uploads.upload_intents import deliver_staged_upload, stage_path, stage_upload
    from fpl_thought.runtime.http.capability_client import CapabilityUnavailable

    async def timeout(**_kwargs):
        raise CapabilityUnavailable('response lost')
    monkeypatch.setattr(upload_transport, 'send_staged_upload', timeout)
    apply(tmp_path / 'service.db', 'thought', THOUGHT_MIGRATIONS)
    db = Database('thought', tmp_path, models=THOUGHT_MODELS, account_models=ACCOUNT_MODELS)
    desc = description()
    try:
        async with db.sessions(info={'owner_user_id': 'alpha'}) as session:
            await stage_upload(session, root=tmp_path, owner='alpha', request_id='one', description=desc, incoming=incoming())
            with pytest.raises(CapabilityUnavailable):
                await deliver_staged_upload(session, root=tmp_path, owner='alpha', request_id='one', description=desc, assertion='source', source_path='/v1/thought-workshop/images', credential='test', receipt_credential='u' * 48, catalog=None)
            row = await session.get(ThoughtUploadIntent, ('alpha', 'one'))
            assert row.state == 'staged' and row.result is None
            assert stage_path(tmp_path, 'alpha', 'one', desc.fingerprint).read_bytes() == CONTENT
    finally:
        await db.close()

async def test_restart_recovers_only_confirmed_and_provably_uncommitted_staging(tmp_path):
    from dataclasses import asdict
    from fpl_thought.business.storage.migrations.registry import MIGRATIONS as THOUGHT_MIGRATIONS
    from fpl_thought.business.storage.service_models import ACCOUNT_MODELS
    from fpl_thought.business.storage.service_models import MODELS as THOUGHT_MODELS
    from fpl_thought.business.storage.upload_records import ThoughtUploadIntent
    from fpl_thought.business.uploads.upload_intents import stage_path
    from fpl_thought.business.uploads.upload_recovery import recover_upload_staging
    from fpl_thought.runtime.lifecycle.locking import service_lock
    apply(tmp_path / 'service.db', 'thought', THOUGHT_MIGRATIONS)
    db = Database('thought', tmp_path, models=THOUGHT_MODELS, account_models=ACCOUNT_MODELS)
    desc = description()
    files = {}
    try:
        for request_id in ('confirmed', 'staged', 'orphan', 'unknown'):
            path = stage_path(tmp_path, 'alpha', request_id, desc.fingerprint)
            path.write_bytes(CONTENT)
            files[request_id] = path
        async with db.sessions(info={'owner_user_id': 'alpha'}) as session:
            for request_id, state, result in (('confirmed', 'confirmed', {'asset_id': 'asset'}), ('staged', 'staged', None), ('unknown', 'unexpected', None)):
                session.add(ThoughtUploadIntent(owner_user_id='alpha', request_id=request_id, descriptor_sha256=desc.fingerprint, descriptor=asdict(desc), state=state, result=result))
            await session.commit()
        outsider = tmp_path / 'outside'
        outsider.mkdir()
        (outsider / 'orphan.upload').write_bytes(b'outside')
        (tmp_path / 'upload-staging' / 'beta').symlink_to(outsider, target_is_directory=True)
        (tmp_path / 'upload-staging' / 'alpha' / 'link.upload').symlink_to(outsider / 'orphan.upload')
        with service_lock(tmp_path):
            await recover_upload_staging(tmp_path, db.sessions)
            await recover_upload_staging(tmp_path, db.sessions)
        assert not files['confirmed'].exists() and (not files['orphan'].exists())
        assert files['staged'].read_bytes() == files['unknown'].read_bytes() == CONTENT
        assert (outsider / 'orphan.upload').read_bytes() == b'outside'
        assert (tmp_path / 'upload-staging' / 'alpha' / 'link.upload').is_symlink()
    finally:
        await db.close()

def test_upload_receipt_signature_binds_response_and_exact_request():
    from fpl_thought.contracts.thought_workshop.thought_uploads import ThoughtUploadReceiptAuthenticator
    signer = ThoughtUploadReceiptAuthenticator('u' * 48)
    binding = dict(method='POST', owner='alpha', request_id='one', fingerprint='a' * 64, nonce='b' * 32, body=b'{"id":"asset"}')
    signature = signer.sign(**binding)
    signer.verify(signature, **binding)
    for changed in ({'method': 'GET'}, {'owner': 'beta'}, {'request_id': 'other'}, {'fingerprint': 'c' * 64}, {'nonce': 'd' * 32}, {'body': b'{"id":"other"}'}):
        with pytest.raises(ValueError):
            signer.verify(signature, **binding | changed)

async def test_confirmed_upload_metadata_is_replayable_and_legacy_receipts_enrich_safely(tmp_path):
    from fpl_thought.business.errors import ThoughtError
    from fpl_thought.business.storage.migrations.registry import MIGRATIONS as THOUGHT_MIGRATIONS
    from fpl_thought.business.storage.service_models import ACCOUNT_MODELS
    from fpl_thought.business.storage.service_models import MODELS as THOUGHT_MODELS
    from fpl_thought.business.storage.upload_records import ThoughtUploadIntent
    from fpl_thought.business.uploads.upload_intents import confirm_upload, stage_upload
    apply(tmp_path / 'service.db', 'thought', THOUGHT_MIGRATIONS)
    db = Database('thought', tmp_path, models=THOUGHT_MODELS, account_models=ACCOUNT_MODELS)
    desc = description()
    metadata = {'filename': 'image.png', 'mime_type': 'image/png', 'byte_size': len(CONTENT)}
    try:
        async with db.sessions(info={'owner_user_id': 'alpha'}) as session:
            await stage_upload(session, root=tmp_path, owner='alpha', request_id='one', description=desc, incoming=incoming())
            await confirm_upload(session, root=tmp_path, owner='alpha', request_id='one', description=desc, asset_id='asset')
        async with db.sessions(info={'owner_user_id': 'alpha'}) as session:
            await confirm_upload(session, root=tmp_path, owner='alpha', request_id='one', description=desc, asset_id='asset', receipt=metadata)
            row = await session.get(ThoughtUploadIntent, ('alpha', 'one'))
            assert row.result == {'asset_id': 'asset', **metadata}
            await session.rollback()
            await confirm_upload(session, root=tmp_path, owner='alpha', request_id='one', description=desc, asset_id='asset', receipt=metadata)
            with pytest.raises(ThoughtError, match='回执不一致'):
                await confirm_upload(session, root=tmp_path, owner='alpha', request_id='one', description=desc, asset_id='asset', receipt={**metadata, 'mime_type': 'image/jpeg'})
    finally:
        await db.close()

def test_independent_upload_operations_match_public_contract():
    import json
    from pathlib import Path
    from fastapi import FastAPI
    from fpl_thought.business.transport.upload_http import router
    app = FastAPI()
    app.include_router(router, prefix='/v1')
    actual = app.openapi()
    expected = json.loads((Path(__file__).resolve().parents[2] / 'contracts/source-openapi.json').read_text())
    for path in ('/v1/thought-workshop/images', '/v1/thought-workshop/attachments'):
        assert actual['paths'][path]['post'] == expected['paths'][path]['post']
        ref = actual['paths'][path]['post']['requestBody']['content']['multipart/form-data']['schema']['$ref']
        name = ref.rsplit('/', 1)[-1]
        assert actual['components']['schemas'][name] == expected['components']['schemas'][name]
