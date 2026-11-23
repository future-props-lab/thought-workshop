"""Existing multipart archive import entry for the independent service."""

from fastapi import APIRouter, File, HTTPException, Query, Request, UploadFile

from fpl_thought.business.archives.archive_import import import_archive
from fpl_thought.business.errors import ThoughtError
from fpl_thought.business.http_bindings import AccountDirectoryDep, SessionDep
from fpl_thought.business.schemas.workshop import ThoughtImportOut
from fpl_thought.http_dependencies import StudioAuth
from fpl_thought.runtime.http.capability_client import CapabilityDenied, CapabilityUnavailable

router = APIRouter(prefix="/thought-workshop", tags=["thought-workshop"])


@router.post("/imports", response_model=ThoughtImportOut)
async def imports(
    request: Request,
    session: SessionDep,
    accounts: AccountDirectoryDep,
    principal: StudioAuth,
    upload: UploadFile = File(),
    knowledge_base_id: str | None = None,
    expected_revision: int | None = Query(default=None, ge=0),
):
    app = request.app.state
    if app.thought_archive_delivery is None:
        await upload.close()
        raise HTTPException(503, "thought_archive_unavailable")
    try:
        return await import_archive(
            session,
            owner=principal.user_id,
            accounts=accounts,
            upload=upload,
            request_key=request.headers.get("idempotency-key"),
            knowledge_base_id=knowledge_base_id,
            expected_revision=expected_revision,
            assertion=request.state.service_assertion,
            identity=app.identity,
            limits=app.thought_backup_limits,
            file_limit=app.thought_upload_configuration.maximum_bytes,
            delivery=app.thought_archive_delivery,
        )
    except ThoughtError as exc:
        raise HTTPException(exc.status, {"code": exc.code, "message": str(exc)}) from None
    except CapabilityDenied as exc:
        raise HTTPException(exc.status, "thought_archive_denied") from None
    except CapabilityUnavailable:
        raise HTTPException(503, "thought_archive_unconfirmed") from None
