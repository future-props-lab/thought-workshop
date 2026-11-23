import os
import subprocess
import sys
from pathlib import Path
from types import SimpleNamespace
from fpl_thought.business.assistant import prepare
from fpl_thought.business.schemas.workshop import ThoughtAssistantIn
from fpl_thought.business.writing import WritingModel
from fpl_thought.contracts.gateway.routing import RouteCatalog
from fpl_thought.contracts.identity.delegation import RequestGrant, permitted, target_permission_path
from fpl_thought.contracts.thought_workshop.writing import WRITING_MODELS_PATH, WritingInput
ROOT = Path(__file__).resolve().parents[2]

def test_writing_delegation_cannot_change_source_target_or_method():
    catalog = RouteCatalog.read(ROOT / 'contracts/ownership.json')
    source = '/v1/thought-workshop/notes/note-alpha/assistant'
    body = WritingInput(model_id='model', note_id='note-alpha', revision=0, action='summary', content='note')
    values = dict(caller='thought', purpose='thought.writing.complete', source_method='POST', source_path=source, target_service='models', target_method='POST', target_path=body.path)
    assert permitted(RequestGrant(**values), catalog)
    assert target_permission_path(RequestGrant(**values)) == '/v1/model-inference/text/stream'
    for changes in ({'caller': 'models'}, {'source_method': 'GET'}, {'target_method': 'GET'}, {'target_path': '/v1/model-inference/text/stream'}, {'source_path': '/v1/thought-workshop/notes/note-alpha'}):
        assert not permitted(RequestGrant(**{**values, **changes}), catalog)
    listed = {**values, 'purpose': 'thought.writing.list', 'target_method': 'GET', 'target_path': WRITING_MODELS_PATH}
    assert permitted(RequestGrant(**listed), catalog)
    assert not permitted(RequestGrant(**{**listed, 'source_method': 'DELETE'}), catalog)
    assert body.digest() != body.model_copy(update={'content': 'changed'}).digest()

async def test_note_validation_releases_read_before_model_http():
    order = []

    class Notes:
        owner_user_id = 'alpha'
        session = SimpleNamespace()

        async def get(self, _id):
            return SimpleNamespace(revision=3, deleted_at=None, search_text='content')

    async def rollback():
        order.append('rollback')
    Notes.session.rollback = rollback

    class Writing:

        async def select(self, model_id):
            order.append('select')
            assert order == ['rollback', 'select']
            return WritingModel(model_id, 'fixture', model_id)
    prepared = await prepare(Notes(), 'note', ThoughtAssistantIn(model_id='model', expected_revision=3, action='summary'), writing=Writing())
    assert prepared.content == 'content' and order == ['rollback', 'select']
