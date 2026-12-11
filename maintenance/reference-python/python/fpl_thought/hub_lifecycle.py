"""Provider-owned durable uninstall barrier. The hub never examines business databases."""

import asyncio
import hmac
import json
import secrets
import sqlite3

from fastapi import HTTPException, Request

from .owner_access import atomic_json


class HubLifecycle:
    def __init__(self, root, transport):
        self.root, self.transport = root, transport
        self.path = root / "hub-lifecycle.json"
        self.value = (
            json.loads(self.path.read_text())
            if self.path.exists()
            else {"phase": "idle", "sessions": {}}
        )
        self.lock = asyncio.Lock()
        self.inflight = 0
        token_path = root / "hub-control.json"
        if not token_path.exists():
            atomic_json(token_path, {"token": secrets.token_urlsafe(48)})
        self.token = json.loads(token_path.read_text())["token"]

    @property
    def paused(self):
        return self.value["phase"] not in {"idle", "failed"}

    def save(self):
        atomic_json(self.path, self.value)

    def session(self, owner, body):
        identity = body.get("id")
        if not isinstance(identity, str) or not 16 <= len(identity) <= 100:
            raise HTTPException(422, "编辑会话无效")
        sessions = self.value["sessions"]
        if identity not in sessions:
            if self.paused:
                raise HTTPException(409, "应用正在停止，暂不接受新编辑会话")
            sessions[identity] = {"owner": owner, "ack": None}
        row = sessions[identity]
        if row["owner"] != owner:
            raise HTTPException(403, "编辑会话不属于当前账号")
        operation = self.value.get("operation")
        if body.get("operation") == operation and operation:
            row["ack"] = operation if body.get("saved") is True else None
            row["error"] = str(body.get("error") or "")[:300]
        if body.get("close") and not self.paused:
            sessions.pop(identity)
        self.save()
        return {"phase": self.value["phase"], "operation": operation}

    def allows_write(self, request):
        if not self.paused:
            return True
        if self.value["phase"] != "saving":
            return False
        session = self.value["sessions"].get(request.headers.get("x-fpl-editor-session", ""))
        # Existing registered editors may flush current document/table state only.
        return bool(
            session
            and request.method in {"PUT", "PATCH", "POST"}
            and "/v1/thought-workshop/notes/" in request.url.path
        )

    async def core(self, action):
        results = []
        pool = self.transport.core
        for directory in (self.root / "account-core").glob("*"):
            if not (directory / "core.json").exists():
                continue
            port = pool.start(directory.name)
            await asyncio.wait_for(port.connected.wait(), 15)
            results.append(
                await port.call(
                    "application.lifecycle",
                    {
                        "application_id": pool.application_id,
                        "action": action,
                        "operation": self.value["operation"],
                    },
                    timeout=30,
                )
            )
        return [row for result in results for row in result["blocked"]]

    async def workers(self, action):
        business = self.transport.components["thought"].state
        for name in (
            "thought_sync_runner",
            "thought_archive_delivery",
            "thought_community_uploads",
            "thought_reference_delivery",
        ):
            runner = getattr(business, name, None)
            if runner:
                await getattr(runner, action)()

    def blockers(self):
        # Explicit provider-owned ledgers; never discover another application's tables.
        checks = {
            "thought": {
                "thought_archive_imports": ("state", {"published", "discarded", "retry"}),
                "thought_community_upload_intents": ("state", {"published", "discarded", "retry"}),
                "thought_reference_mutations": ("state", {"delivered", "aborted"}),
                "thought_upload_intents": ("state", {"confirmed", "aborted"}),
                "thought_sync_tasks": (
                    "status",
                    {"succeeded", "cancelled", "failed", "conflict", "preview"},
                ),
            },
        }
        result = []
        for service, tables in checks.items():
            path = self.root / service / "service.db"
            with sqlite3.connect(f"file:{path}?mode=ro", uri=True) as db:
                for table, (column, terminal) in tables.items():
                    exists = db.execute(
                        "SELECT 1 FROM sqlite_master WHERE type=? AND name=?", ("table", table)
                    ).fetchone()
                    if not exists:
                        raise RuntimeError("生命周期账本缺失：" + table)
                    values = db.execute(f'SELECT DISTINCT "{column}" FROM "{table}"').fetchall()
                    result.extend(
                        {"kind": table, "state": value[0]}
                        for value in values
                        if value[0] not in terminal
                    )
        from .storage_models import models_for

        for service in ("assets", "rendering"):
            path = self.root / service / "service.db"
            with sqlite3.connect(f"file:{path}?mode=ro", uri=True) as db:
                for model in models_for(service):
                    if "status" not in model.__table__.columns:
                        continue
                    name = model.__tablename__
                    values = db.execute(f'SELECT DISTINCT status FROM "{name}"').fetchall()
                    result.extend(
                        {"kind": name, "state": row[0]}
                        for row in values
                        if row[0] not in {"completed", "succeeded", "failed", "cancelled"}
                    )
        from .adapter_store import DispatchStore

        with DispatchStore(self.root / "core-dispatch.db").db() as db:
            result.extend(
                {"kind": "core_submission_unknown"}
                for _ in db.execute("SELECT 1 FROM dispatch WHERE status='sending'")
            )
        return result

    async def command(self, action, operation):
        async with self.lock:
            if action == "resume":
                if self.value.get("operation"):
                    await self.core("resume")
                if self.value["phase"] == "ready":
                    self.value["sessions"] = {}
                self.value["phase"] = "idle"
                self.save()
                await self.workers("start")
                return {"phase": "idle"}
            if action == "begin":
                if self.paused and operation != self.value.get("operation"):
                    raise HTTPException(409, "另一卸载操作尚未完成")
                if not self.paused:
                    self.value.update(phase="saving", operation=operation, blockers=[])
                    for session in self.value["sessions"].values():
                        session.update(ack=None, error="")
                    self.save()
                return self.summary()
            if action == "finish":
                if operation != self.value.get("operation") or not self.paused:
                    raise HTTPException(409, "卸载操作不匹配")
                pending = [s for s in self.value["sessions"].values() if s.get("ack") != operation]
                if pending:
                    blocked = [
                        {"kind": "editor_not_saved", "error": s.get("error", "")} for s in pending
                    ]
                    if any(s.get("error") for s in pending):
                        self.value.update(phase="blocked", blockers=blocked)
                        self.save()
                    return {**self.summary(), "blocked": blocked}
                self.value["phase"] = "stopping"
                self.save()
                blocked = await self.core("stop")
                if self.inflight:
                    return {**self.summary(), "blocked": [{"kind": "writes_inflight"}]}
                from sqlalchemy import select

                business = self.transport.components["thought"].state
                for name in ("thought_archive_delivery", "thought_community_uploads"):
                    delivery = getattr(business, name, None)
                    if delivery is None:
                        continue
                    async with delivery.sessions(info={"allow_system_reads": True}) as session:
                        abandoned = (
                            await session.execute(
                                select(
                                    delivery.records.owner_user_id, delivery.records.batch_id
                                ).where(delivery.records.state == "staging")
                            )
                        ).all()
                    for owner, batch in abandoned:
                        await delivery.release(owner, batch, retry=False)
                    await delivery.process_once()
                # Let durable publication decisions settle before stopping their runners.
                for _ in range(20):
                    local = self.blockers()
                    if not local:
                        break
                    await asyncio.sleep(0.25)
                runner = self.transport.components["thought"].state.thought_sync_runner
                await runner.stop()
                from sqlalchemy import update

                from .business.external_sync.models import ArticleSyncTask
                from .runtime.time import utc_now

                for owner, identity in await runner.jobs("queued"):
                    async with runner.sessions(info={"owner_user_id": owner}) as session:
                        await session.execute(
                            update(ArticleSyncTask)
                            .where(
                                ArticleSyncTask.id == identity, ArticleSyncTask.status == "queued"
                            )
                            .values(
                                status="cancelled",
                                message="应用卸载前取消排队任务",
                                updated_at=utc_now(),
                            )
                        )
                        await session.commit()
                await runner.recover()
                await self.workers("stop")
                blocked += self.blockers()
                self.value.update(phase="blocked" if blocked else "ready", blockers=blocked)
                self.save()
                return self.summary()
            raise HTTPException(422, "未知生命周期操作")

    def summary(self):
        return {key: self.value.get(key) for key in ("phase", "operation", "blockers")}


def install(app, root, transport, actor):
    lifecycle = HubLifecycle(root, transport)
    app.state.hub_lifecycle = lifecycle

    @app.post("/v1/app/editor-session")
    async def editor(request: Request):
        return lifecycle.session(actor(request).user_id, await request.json())

    @app.post("/__hub/lifecycle")
    async def control(request: Request):
        if (
            request.headers.get("origin")
            or request.headers.get("cookie")
            or not hmac.compare_digest(
                request.headers.get("x-fpl-hub-control", ""), lifecycle.token
            )
        ):
            raise HTTPException(403, "本机控制凭据无效")
        body = await request.json()
        operation = body.get("operation")
        if not isinstance(operation, str) or not 1 <= len(operation) <= 100:
            raise HTTPException(422, "操作编号无效")
        return await lifecycle.command(body.get("action"), operation)

    return lifecycle


def cli(root, port, action, operation):
    import httpx

    token_file = root / "hub-control.json"
    if token_file.is_symlink() or token_file.stat().st_mode & 0o077:
        raise ValueError("本机控制配置必须仅所有者可读")
    token = json.loads(token_file.read_text())["token"]
    response = httpx.post(
        f"http://127.0.0.1:{port}/__hub/lifecycle",
        headers={"x-fpl-hub-control": token},
        json={"action": action, "operation": operation},
        trust_env=False,
        timeout=60,
    )
    response.raise_for_status()
    print(json.dumps(response.json()))
