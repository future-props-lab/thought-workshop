from types import SimpleNamespace

import pytest
from fastapi import HTTPException
from fpl_thought.hub_lifecycle import HubLifecycle
from fpl_thought.service import initialize


@pytest.mark.asyncio
async def test_save_receipts_are_required_and_retained_across_restart(tmp_path):
    initialize(tmp_path)
    life = HubLifecycle(tmp_path, SimpleNamespace())
    identity = "isolated-editor-session"
    life.session("owner", {"id": identity})
    with pytest.raises(HTTPException):
        life.session("another-owner", {"id": identity})
    await life.command("begin", "one")
    assert (await life.command("finish", "one"))["blocked"][0]["kind"] == "editor_not_saved"
    life.session("owner", {"id": identity, "operation": "wrong", "saved": True})
    assert (await life.command("finish", "one"))["blocked"]
    life.session(
        "owner", {"id": identity, "operation": "one", "saved": False, "error": "revision conflict"}
    )
    reloaded = HubLifecycle(tmp_path, SimpleNamespace())
    assert reloaded.paused
    assert (await reloaded.command("finish", "one"))["blocked"][0]["error"] == "revision conflict"
    with pytest.raises(HTTPException):
        life.session("owner", {"id": "another-new-editor-session"})


def test_provider_ledgers_are_checked_without_discovering_other_apps(tmp_path):
    initialize(tmp_path)
    life = HubLifecycle(tmp_path, SimpleNamespace())
    assert life.blockers() == []
    from fpl_thought.adapter_store import DispatchStore

    ledger = DispatchStore(tmp_path / "core-dispatch.db")
    ledger.claim("unknown-submit", "owner", "digest")
    assert life.blockers() == [{"kind": "core_submission_unknown"}]


def test_only_registered_editors_can_flush_existing_documents(tmp_path):
    initialize(tmp_path)
    life = HubLifecycle(tmp_path, SimpleNamespace())
    life.session("owner", {"id": "isolated-editor-session"})
    life.value["phase"] = "saving"
    request = SimpleNamespace(
        method="PUT", headers={}, url=SimpleNamespace(path="/v1/thought-workshop/notes/note")
    )
    assert not life.allows_write(request)
    request.headers["x-fpl-editor-session"] = "isolated-editor-session"
    assert life.allows_write(request)
    request.url.path = "/v1/thought-workshop/imports"
    assert not life.allows_write(request)
    life.value["phase"] = "stopping"
    request.url.path = "/v1/thought-workshop/notes/note"
    assert not life.allows_write(request)
