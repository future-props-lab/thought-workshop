"""Serve a private Thought backup with response-scoped file cleanup."""

import shutil

from fastapi import APIRouter, Request
from fastapi.responses import FileResponse
from starlette.background import BackgroundTask

from fpl_thought.business.archives.backup import export_backup
from fpl_thought.business.http_bindings import AssetMetadataDep, SessionDep
from fpl_thought.business.transport.mutations_http import guarded
from fpl_thought.http_dependencies import OwnerDep

router = APIRouter()


@router.get("/backup", response_class=FileResponse)
async def backup(
    request: Request,
    session: SessionDep,
    owner_user_id: OwnerDep,
    assets: AssetMetadataDep,
    knowledge_base_id: str | None = None,
):
    path = await guarded(
        export_backup(
            session,
            owner_user_id,
            knowledge_base_id,
            request.app.state.thought_backup_limits,
            assets=assets,
        )
    )
    return FileResponse(
        path,
        filename="thought-workshop.zip",
        media_type="application/zip",
        background=BackgroundTask(shutil.rmtree, path.parent, ignore_errors=True),
    )
