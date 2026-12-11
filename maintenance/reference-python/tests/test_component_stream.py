import asyncio

import anyio
import httpx
import pytest
from fpl_thought.internal import ComponentTransport

PATH = "/_internal/v1/writing/completions/note/digest"


def client_for(component):
    transport = ComponentTransport()
    transport.components["models"] = component
    return httpx.AsyncClient(transport=transport, base_url="http://models")


async def test_writing_delivers_first_event_before_completion():
    release, complete = asyncio.Event(), asyncio.Event()

    async def component(scope, receive, send):
        assert scope["path"] == PATH
        assert dict(scope["headers"])[b"x-fpl-context"] == b"scoped-assertion"
        await send({"type": "http.response.start", "status": 200})
        await send({"type": "http.response.body", "body": b"data: first\n\n", "more_body": True})
        await release.wait()
        await send({"type": "http.response.body", "body": b"data: complete\n\n"})
        complete.set()

    async with client_for(component) as client:
        async with client.stream(
            "POST", PATH, headers={"X-Fpl-Context": "scoped-assertion"}
        ) as response:
            chunks = response.aiter_raw()
            first = await asyncio.wait_for(anext(chunks), 1)
            assert first == b"data: first\n\n"
            assert not complete.is_set()
            release.set()
            await asyncio.wait_for(complete.wait(), 1)


async def test_disconnect_cancels_producer_and_allows_shielded_cleanup():
    cancelled = asyncio.Event()

    async def component(scope, receive, send):
        try:
            await send({"type": "http.response.start", "status": 200})
            await send({"type": "http.response.body", "body": b"first", "more_body": True})
            await asyncio.Event().wait()
        finally:
            with anyio.CancelScope(shield=True):
                await asyncio.sleep(0)
                cancelled.set()

    async with client_for(component) as client:
        async with client.stream("POST", PATH) as response:
            # Keep the iterator alive so its own finalizer does not close early.
            chunks = response.aiter_raw()
            assert await asyncio.wait_for(anext(chunks), 1) == b"first"
        assert cancelled.is_set()


async def test_producer_is_backpressured_and_stream_failure_is_visible():
    produced = []
    blocked = asyncio.Event()

    async def component(scope, receive, send):
        await send({"type": "http.response.start", "status": 200})
        for index in range(5):
            produced.append(index)
            if index == 4:
                blocked.set()
            await send({"type": "http.response.body", "body": b"delta", "more_body": True})
        raise RuntimeError("provider failed")

    async with client_for(component) as client:
        async with client.stream("POST", PATH) as response:
            await asyncio.wait_for(blocked.wait(), 1)
            assert len(produced) == 5  # Fifth send is waiting on the bounded queue.
            with pytest.raises(RuntimeError, match="provider failed"):
                await response.aread()


async def test_header_failure_does_not_leave_a_background_task():
    async def component(scope, receive, send):
        raise ValueError("invalid scope")

    async with client_for(component) as client:
        with pytest.raises(ValueError, match="invalid scope"):
            await client.post(PATH)
