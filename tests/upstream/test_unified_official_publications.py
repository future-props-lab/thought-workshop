from types import SimpleNamespace
from fpl_thought.business.publication.access import effective_role

async def test_role_grants_never_open_hidden_articles_or_grant_management():
    p = SimpleNamespace(read_only=True, editable_platform_roles=['admin', 'user'], publisher_id='owner', owner_user_id='owner')
    u = SimpleNamespace(user_id='other', platform_role='user')
    assert effective_role(p, u, None, None, 'members') is None
    assert effective_role(p, u, None, None, 'public') == 'edit'
    p.editable_platform_roles = []
    assert effective_role(p, u, 'edit', None, 'public') == 'read'
    p.read_only = False
    assert effective_role(p, u, 'edit', None, 'members') == 'edit'
