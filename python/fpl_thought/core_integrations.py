"""Thought-owned HTTP compatibility ports backed by public Core synchronization RPCs."""

import json
from dataclasses import asdict

from fastapi import FastAPI, HTTPException, Request

from fpl_thought.adapter_store import DispatchStore
from fpl_thought.contracts.identity.claims import Actor
from fpl_thought.contracts.integrations.external_sync import (
    ExternalClose,
    ExternalRead,
    ExternalStep,
    ExternalStepEvidence,
)
from fpl_thought.contracts.integrations.integration_intents import (
    IntegrationDecision,
    IntegrationIntentReceipt,
)
from fpl_thought.integration_clients.authority import IntegrationAuthorizationUnavailable


class CoreIntegrationIntents:
    def __init__(self, *, service, credential, transport, **options):
        self.transport = transport
        self.access = getattr(transport, "access", None)
        self.store = DispatchStore(self.access.root / "core-dispatch.db") if self.access else None

    async def enroll(self, *, request_id, assertion, method, path, scope):
        try:
            actor = self.access.verify(assertion, "thought", method, path, durable=True)
            value = await self.transport.core.call(
                actor,
                "external.enroll",
                {
                    "request_id": str(request_id),
                    "source_path": path,
                    "scope": scope.model_dump(mode="json"),
                    "actor": asdict(actor),
                },
            )
            with self.store.db() as db:
                db.execute(
                    "INSERT OR IGNORE INTO integration_intent VALUES(?,?,?)",
                    (value["id"], actor.user_id, json.dumps(asdict(actor))),
                )
            return IntegrationIntentReceipt.model_validate(value)
        except Exception as error:
            raise IntegrationAuthorizationUnavailable("Core 同步授权结果未确认。") from error

    def actor(self, identity):
        with self.store.db() as db:
            row = db.execute(
                "SELECT actor FROM integration_intent WHERE id=?", (str(identity),)
            ).fetchone()
        if row is None:
            raise IntegrationAuthorizationUnavailable("同步授权不存在。")
        value = json.loads(row[0])
        return Actor(**{**value, "scopes": tuple(value["scopes"])})

    async def check(self, identity):
        try:
            return IntegrationDecision.model_validate(
                await self.transport.core.call(
                    self.actor(identity), "external.intent", {"id": str(identity)}
                )
            )
        except Exception as error:
            raise IntegrationAuthorizationUnavailable("Core 同步授权暂不可用。") from error

    async def external_grant(self, body):
        decision = await self.check(body.intent_id)
        if not decision.allowed:
            raise IntegrationAuthorizationUnavailable("同步授权已撤销。")
        return self.access.assertion(decision.actor, "integrations", "POST", body.path)

    async def close(self):
        pass


def create_integrations(access, pool):
    app = FastAPI(docs_url=None, redoc_url=None, openapi_url=None)
    from fastapi.responses import JSONResponse

    from fpl_thought.core_port import CoreUnavailable

    @app.exception_handler(CoreUnavailable)
    async def unavailable(request, error):
        return JSONResponse(
            {
                "code": getattr(error, "code", "external_connection_unavailable"),
                "detail": str(error),
            },
            status_code=getattr(error, "status", 503),
        )

    def actor(request):
        return access.verify(
            request.headers.get("x-fpl-context", ""),
            "integrations",
            request.method,
            request.url.path,
            durable=True,
        )

    @app.get("/v1/integrations/external-connections")
    async def connections(request: Request):
        current = actor(request)
        return await pool.call(current, "external.connections", {"actor": asdict(current)})

    @app.post("/_internal/v1/external-sync/reads/{note}/{connection}/{fingerprint}")
    async def read(request: Request, note: str, connection: str, fingerprint: str):
        current = actor(request)
        body = ExternalRead.model_validate(await request.json())
        if body.path(note, connection) != request.url.path:
            raise HTTPException(403, "external_read_scope_changed")
        return await pool.call(
            current,
            "external.read",
            {
                "actor": asdict(current),
                "connection_id": connection,
                "body": body.model_dump(mode="json"),
            },
            timeout=130,
        )

    @app.post("/_internal/v1/external-sync/tasks/{intent}/reads/{fingerprint}")
    async def progress(request: Request, intent: str, fingerprint: str):
        current = actor(request)
        value = await request.json()
        body = (
            ExternalStepEvidence.model_validate(value)
            if "step_id" in value
            else ExternalRead.model_validate(value)
        )
        if body.fingerprint() != fingerprint:
            raise HTTPException(403, "external_read_scope_changed")
        return await pool.call(
            current,
            "external.progress",
            {"id": intent, "body": body.model_dump(mode="json")},
            timeout=130,
        )

    @app.post("/_internal/v1/external-sync/tasks/{intent}/steps/{step}/{fingerprint}")
    async def step(request: Request, intent: str, step: str, fingerprint: str):
        current = actor(request)
        body = ExternalStep.model_validate(await request.json())
        if str(body.step_id) != step or body.path(intent) != request.url.path:
            raise HTTPException(403, "external_step_scope_changed")
        return await pool.call(
            current,
            "external.step",
            {"id": intent, "body": body.model_dump(mode="json")},
            timeout=130,
        )

    @app.post("/_internal/v1/external-sync/closed/{note}/{task}/{fingerprint}")
    async def close(request: Request, note: str, task: str, fingerprint: str):
        current = actor(request)
        body = ExternalClose.model_validate(await request.json())
        if body.path() != request.url.path:
            raise HTTPException(403, "external_close_scope_changed")
        return await pool.call(
            current,
            "external.close",
            {"actor": asdict(current), "body": body.model_dump(mode="json")},
            timeout=130,
        )

    return app
