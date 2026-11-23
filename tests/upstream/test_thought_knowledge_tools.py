import pytest
ROOT = '/v1/thought-workshop'

def doc(text):
    return {'type': 'doc', 'content': [{'type': 'paragraph', 'content': [{'type': 'text', 'text': text}]}]}

async def project(c, title='知识库'):
    result = await c.post(ROOT + '/knowledge-bases', json={'title': title})
    assert result.status_code == 200, result.text
    return result.json()

async def note(c, p, title, document=None, parent=None):
    current = (await c.get(ROOT + '/knowledge-bases/' + p['id'])).json()
    result = await c.post(ROOT + '/notes', json={'knowledge_base_id': p['id'], 'expected_knowledge_revision': current['revision'], 'title': title, 'document': document or doc(title), 'parent_id': parent, 'schema_version': 3})
    assert result.status_code == 200, result.text
    return result.json()

@pytest.mark.real_auth
@pytest.mark.asyncio
async def test_personal_preferences_do_not_open_another_accounts_snapshot(paired_clients):
    owner,other=paired_clients
    if True:
        p = await project(owner)
        n = await note(owner, p, '私人文章')
        saved = await other.post(ROOT + '/preferences/filters', json={'name': '我的筛选', 'criteria': {'query': '私人'}})
        assert saved.status_code == 200, saved.text
        assert (await owner.get(ROOT + '/preferences/filters')).json() == []
        assert (await other.get(ROOT + f"/knowledge-bases/{p['id']}/export-snapshot")).status_code == 404
        assert (await other.post(ROOT + '/preferences/reading', json={'resource_id': n['id'], 'title': n['title']})).status_code == 404
