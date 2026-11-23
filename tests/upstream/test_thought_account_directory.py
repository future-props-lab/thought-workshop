import os
import subprocess
import sys
import time
from pathlib import Path
from types import SimpleNamespace
import pytest
from fpl_thought.business.account_directory import HttpAccountDirectory
from fpl_thought.business.errors import ThoughtError
from fpl_thought.contracts.gateway.routing import RouteCatalog
from fpl_thought.contracts.identity.account_directory import AccountProfile, CallerProfile, DirectoryQuery
from fpl_thought.contracts.identity.delegation import RequestGrant, permitted, target_permission_path
from fpl_thought.contracts.identity.principal import StudioPrincipal
ROOT = Path(__file__).resolve().parents[2]

def test_directory_grants_are_bound_to_owned_source_and_exact_digest():
    catalog = RouteCatalog.read(ROOT / 'contracts/ownership.json')
    query = DirectoryQuery(ids=['alpha'])
    values = dict(caller='thought', purpose='thought.accounts.read', source_method='GET', source_path='/v1/thought-workshop/notes', target_service='identity', target_method='POST', target_path=query.path)
    assert permitted(RequestGrant(**values), catalog)
    assert target_permission_path(RequestGrant(**values)) == '/v1/thought-workshop/notes'
    for patch in ({'caller': 'models'}, {'source_path': '/v1/model-inference/options'}, {'target_method': 'GET'}, {'target_service': 'models'}, {'target_path': '/_internal/v1/thought-account-directory/not-a-digest'}):
        assert not permitted(RequestGrant(**{**values, **patch}), catalog)
    assert query.digest != DirectoryQuery(ids=['beta']).digest

async def test_actor_snapshot_expires_without_silent_refresh():
    principal = StudioPrincipal(user_id='alpha', platform_role='user', auth_kind='session', must_change_password=False, scopes=frozenset({'studio:read', 'studio:private_read', 'studio:write'}), session_id='session')
    directory = HttpAccountDirectory(principal=principal, assertion='proof', source_method='GET', source_path='source', credential='token', catalog=SimpleNamespace())
    directory.caller = CallerProfile(id='alpha', username='alpha', display_name='Alpha', active=True, platform_role='user', revision=1)
    directory.checked_at = time.monotonic() - 6
    with pytest.raises(ThoughtError, match='过期'):
        await directory.current(principal)
    directory.checked_at = time.monotonic()
    assert (await directory.current(principal)).user_id == 'alpha'

def test_public_directory_profile_has_no_credentials_or_private_fields():
    assert set(AccountProfile.model_fields) == {'id', 'username', 'display_name', 'active'}
