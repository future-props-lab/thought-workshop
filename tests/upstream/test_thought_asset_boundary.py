from pathlib import Path
import httpx
import pytest
from fpl_thought.business.asset_metadata import HttpAssetMetadata
from fpl_thought.business.errors import ThoughtError
from fpl_thought.business.website.asset_metadata import LibraryAsset, describe_assets
from fpl_thought.contracts.gateway.routing import RouteCatalog
from fpl_thought.contracts.identity.delegation import RequestGrant, permitted, target_permission_path
from fpl_thought.contracts.thought_workshop.thought_assets import PREFIX, AssetQuery
ROOT = Path(__file__).resolve().parents[2]
CATALOG = RouteCatalog.read(ROOT / 'contracts/ownership.json')

def test_fixed_grant_rejects_wrong_source_purpose_and_destination():
    query = AssetQuery(asset_ids=['alpha-file'])
    values = dict(caller='thought', purpose='thought.library.read', source_method='GET', source_path='/v1/thought-workshop/backup', target_service='assets', target_method='POST', target_path=query.path)
    assert permitted(RequestGrant(**values), CATALOG)
    assert target_permission_path(RequestGrant(**values)) == '/v1/files'
    for patch in ({'caller': 'models'}, {'purpose': 'arbitrary'}, {'target_service': 'thought'}, {'source_path': '/v1/community/publications'}, {'source_method': 'PUT'}, {'target_path': PREFIX + '/metadata/not-a-digest'}, {'target_method': 'GET'}):
        assert not permitted(RequestGrant(**{**values, **patch}), CATALOG)
    assert query.digest == AssetQuery(asset_ids=['alpha-file']).digest
    assert query.digest != AssetQuery(asset_ids=['beta-file']).digest

def test_upload_grant_binds_source_endpoint_kind_request_and_digest():
    values = dict(caller='thought', purpose='thought.library.upload', source_method='POST', source_path='/v1/thought-workshop/images', target_service='assets', target_method='POST', target_path=PREFIX + '/uploads/image/operation/' + 'a' * 64)
    assert permitted(RequestGrant(**values), CATALOG)
    assert permitted(RequestGrant(**{**values, 'target_method': 'GET'}), CATALOG)
    assert target_permission_path(RequestGrant(**values)) == '/v1/files'
    for patch in ({'source_path': '/v1/thought-workshop/attachments'}, {'source_method': 'GET'}, {'target_method': 'DELETE'}, {'target_path': PREFIX + '/uploads/attachment/operation/' + 'a' * 64}, {'target_path': PREFIX + '/uploads/image/operation/not-a-digest'}, {'target_path': PREFIX + '/uploads/image/../' + 'a' * 64}, {'caller': 'models'}, {'purpose': 'thought.library.read'}):
        assert not permitted(RequestGrant(**{**values, **patch}), CATALOG)
    attachment = {**values, 'source_path': '/v1/thought-workshop/attachments', 'target_path': PREFIX + '/uploads/attachment/operation/' + 'b' * 64}
    assert permitted(RequestGrant(**attachment), CATALOG)

async def test_missing_asset_reader_rejects_references_without_database_fallback():
    assert await describe_assets(None, set()) == {}
    with pytest.raises(ThoughtError, match='尚未连接'):
        await describe_assets(None, {'asset-a'})

async def test_interrupted_download_removes_only_its_partial_file(tmp_path):
    asset = LibraryAsset('a', 'a.txt', 'text/plain', 'file', 10, 0)

    def handler(request):
        if request.url.host == 'identity':
            return httpx.Response(200, json={'assertion': 'synthetic'})
        return httpx.Response(200, headers={'Content-Length': '10', 'X-Fpl-File-Revision': '0'}, content=b'short')
    port = HttpAssetMetadata(assertion='proof', source_method='GET', source_path='/v1/thought-workshop/backup', credential='service-secret', catalog=CATALOG, transport=httpx.MockTransport(handler))
    target = tmp_path / 'partial'
    with pytest.raises(ThoughtError, match='未完成'):
        await port.download(asset, target)
    assert not target.exists()

async def test_expired_preflight_snapshot_never_refreshes_during_mutation():
    import time
    calls = 0
    row = LibraryAsset('a', 'a.txt', 'text/plain', 'file', 1, 0)

    def handler(_request):
        nonlocal calls
        calls += 1
        raise AssertionError('A stale snapshot must not make another network request')
    port = HttpAssetMetadata(assertion='proof', source_method='POST', source_path='/v1/thought-workshop/notes', credential='service-secret', catalog=CATALOG, transport=httpx.MockTransport(handler))
    port.snapshots['a'] = (row, time.monotonic() - 6)
    with pytest.raises(ThoughtError, match='已过期'):
        await port.describe({'a'})
    assert calls == 0

async def test_sync_snapshot_discards_partial_files_after_reader_cancellation(tmp_path):
    import asyncio
    from fpl_thought.business.synchronization.sync_artifacts import SyncArtifacts

    class CancelledReader:

        async def describe(self, _ids):
            return {'asset': LibraryAsset('asset', 'image.png', 'image/png', 'image', 10, 1)}

        async def download(self, _asset, target):
            target.write_bytes(b'partial')
            raise asyncio.CancelledError
    artifacts = SyncArtifacts(tmp_path)
    with pytest.raises(asyncio.CancelledError):
        await artifacts.capture(CancelledReader(), ['asset'])
    assert list(artifacts.root.iterdir()) == []
