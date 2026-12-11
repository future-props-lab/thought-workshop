"""Published community writes for the independent Thought service."""

from fastapi import APIRouter, File, HTTPException, Request, UploadFile

from fpl_thought.business.community.community_edits import save_note
from fpl_thought.business.community.community_upload import upload_attachment
from fpl_thought.business.http_bindings import CommunityDirectoryDep, CommunitySessionDep
from fpl_thought.business.multitable.schemas import BatchIn, BatchOut
from fpl_thought.business.publication.schemas import CommunityNote, CommunityNotePut
from fpl_thought.business.schemas.workshop import ThoughtAttachmentOut
from fpl_thought.business.storage.community_tables import apply_table
from fpl_thought.business.transport.mutations_http import guarded
from fpl_thought.business.transport.upload_http import guarded_upload
from fpl_thought.http_dependencies import PublicStudioAuth

router = APIRouter(prefix="/thought-workshop/community", tags=["knowledge-community"])


@router.put("/publications/{publication_id}/notes/{note_id}", response_model=CommunityNote)
async def save(
    request: Request,
    publication_id: str,
    note_id: str,
    body: CommunityNotePut,
    session: CommunitySessionDep,
    accounts: CommunityDirectoryDep,
    principal: PublicStudioAuth,
):
    return await guarded(
        save_note(
            session,
            principal,
            publication_id,
            note_id,
            body,
            accounts=accounts,
            references=request.app.state.thought_references,
            identity=request.app.state.identity,
            assertion=request.state.service_assertion,
            source_path=request.url.path,
        )
    )


@router.post(
    "/publications/{publication_id}/notes/{note_id}/multitable/operations",
    response_model=BatchOut,
)
async def operations(
    request: Request,
    publication_id: str,
    note_id: str,
    body: BatchIn,
    session: CommunitySessionDep,
    accounts: CommunityDirectoryDep,
    principal: PublicStudioAuth,
    parent_note_id: str | None = None,
):
    return await guarded(
        apply_table(
            session,
            principal,
            publication_id,
            note_id,
            body,
            parent_note_id,
            accounts=accounts,
            references=request.app.state.thought_references,
            identity=request.app.state.identity,
            assertion=request.state.service_assertion,
            source_path=request.url.path,
        )
    )


@router.post(
    "/publications/{publication_id}/notes/{note_id}/uploads", response_model=ThoughtAttachmentOut
)
async def upload(
    request: Request,
    publication_id: str,
    note_id: str,
    session: CommunitySessionDep,
    accounts: CommunityDirectoryDep,
    principal: PublicStudioAuth,
    upload: UploadFile = File(),
):
    app = request.app.state
    if app.thought_community_uploads is None:
        await upload.close()
        raise HTTPException(503, "community_upload_unavailable")
    return await guarded_upload(
        upload_attachment(
            session,
            principal,
            publication_id,
            note_id,
            upload,
            accounts=accounts,
            request_key=request.headers.get("idempotency-key"),
            maximum_bytes=app.thought_upload_configuration.maximum_bytes,
            delivery=app.thought_community_uploads,
            identity=app.identity,
            assertion=request.state.service_assertion,
        )
    )
