import asyncio
import pytest
from fpl_thought.business.official_projections import OfficialProjections

async def test_failed_prepare_preserves_successful_batch_entries_for_abort():
    prepared_second = asyncio.Event()
    aborted = []

    class References:

        async def prepare(self, *, change, **_kwargs):
            if change.resource_id == 'failure':
                await prepared_second.wait()
                raise ValueError('preparation failed')
            prepared_second.set()
            return change.resource_id

        async def abort_after_rollback(self, _session, reference):
            aborted.append(reference)
    projections = OfficialProjections(owner='test', identity=None, assertion='synthetic', source_method='POST', source_path='/official-import', references=References())
    with pytest.raises(ValueError, match='preparation failed'):
        await projections.prepare({('note', 'failure'): set(), ('note', 'prepared'): set()})
    await projections.abort(None)
    assert aborted == ['prepared']
