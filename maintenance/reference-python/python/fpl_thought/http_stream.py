"""Backpressured in-process ASGI response for the private writing boundary."""

import asyncio
from contextlib import suppress

import anyio
import httpx


class ComponentStream(httpx.AsyncByteStream):
    def __init__(self, queue, task, disconnected):
        self.queue, self.task, self.disconnected = queue, task, disconnected
        self.closed = False

    async def __aiter__(self):
        try:
            while True:
                chunk = await self.queue.get()
                if chunk is None:
                    return
                if isinstance(chunk, Exception):
                    raise chunk
                yield chunk
        finally:
            await self.aclose()

    async def aclose(self):
        if self.closed:
            return
        self.closed = True
        self.disconnected.set()
        if not self.task.done():
            self.task.cancel()
        # Starlette cancels the surrounding response task on browser disconnect.
        # Allow the component's finally block to cancel its Core task as well.
        with anyio.CancelScope(shield=True):
            with suppress(asyncio.CancelledError, asyncio.TimeoutError):
                await asyncio.wait_for(self.task, 5)


async def stream_component(component, request):
    scope = {
        "type": "http",
        "asgi": {"version": "3.0", "spec_version": "2.3"},
        "http_version": "1.1",
        "method": request.method,
        "headers": [(key.lower(), value) for key, value in request.headers.raw],
        "scheme": request.url.scheme,
        "path": request.url.path,
        "raw_path": request.url.raw_path.split(b"?")[0],
        "query_string": request.url.query,
        "server": (request.url.host, request.url.port),
        "client": ("127.0.0.1", 0),
        "root_path": "",
    }
    body = request.stream.__aiter__()
    request_complete = False
    disconnected = asyncio.Event()
    started = asyncio.get_running_loop().create_future()
    # Writing emits small SSE records; never accumulate a whole completion.
    queue = asyncio.Queue(maxsize=4)

    async def receive():
        nonlocal request_complete
        if request_complete:
            await disconnected.wait()
            return {"type": "http.disconnect"}
        try:
            chunk = await anext(body)
        except StopAsyncIteration:
            request_complete = True
            return {"type": "http.request", "body": b"", "more_body": False}
        return {"type": "http.request", "body": chunk, "more_body": True}

    async def send(message):
        if message["type"] == "http.response.start":
            started.set_result((message["status"], message.get("headers", [])))
        elif message["type"] == "http.response.body":
            if not started.done():
                raise RuntimeError("Component sent body before response headers")
            chunk = message.get("body", b"")
            if chunk and request.method != "HEAD":
                await queue.put(chunk)

    async def run():
        try:
            await component(scope, receive, send)
            if not started.done():
                raise RuntimeError("Component did not start a response")
        except asyncio.CancelledError:
            if not started.done():
                started.cancel()
            raise
        except Exception as exc:
            if not started.done():
                started.set_exception(exc)
                return
            await queue.put(exc)
        await queue.put(None)

    task = asyncio.create_task(run(), name="thought-writing-component")
    stream = ComponentStream(queue, task, disconnected)
    try:
        status, headers = await started
        return httpx.Response(status, headers=headers, stream=stream)
    except BaseException:
        await stream.aclose()
        raise
