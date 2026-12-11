"""Shared HTTP operations on community metadata and favorites."""

from fastapi import APIRouter, HTTPException

from fpl_thought.business.errors import ThoughtError
from fpl_thought.business.http_bindings import CommunityDirectoryDep
from fpl_thought.business.http_bindings import CommunitySessionDep as SessionDep
from fpl_thought.business.knowledge_tools.schemas import ResolveReferences
from fpl_thought.business.publication.official_source import (
    LegacyTarget,
    SeedPreview,
    preview,
    receipt,
    resolve_legacy,
)
from fpl_thought.business.publication.references import CommunityReferenceTarget
from fpl_thought.business.publication.references import resolve as resolve_references
from fpl_thought.business.publication.schemas import (
    ArticleConfig,
    CommunityManagement,
    FavoriteInput,
    FavoritesOut,
    PermissionInput,
)
from fpl_thought.business.publication.use_cases import Community
from fpl_thought.business.schemas.workshop import ThoughtImportOut
from fpl_thought.http_dependencies import PublicStudioAuth


async def call(operation):
    try:
        return await operation
    except ThoughtError as exc:
        raise HTTPException(exc.status, {"code": exc.code, "message": str(exc)}) from None


router = APIRouter()


@router.put("/favorites/{namespace}/{resource_id}", response_model=FavoritesOut)
async def favorite(
    namespace: str,
    resource_id: str,
    body: FavoriteInput,
    session: SessionDep,
    accounts: CommunityDirectoryDep,
    principal: PublicStudioAuth,
):
    return await call(
        Community(session, principal, accounts=accounts).favorite(
            namespace + "/" + resource_id, body
        )
    )


@router.get("/publications/{publication_id}/management", response_model=CommunityManagement)
async def management(
    publication_id: str,
    session: SessionDep,
    accounts: CommunityDirectoryDep,
    principal: PublicStudioAuth,
):
    return await call(Community(session, principal, accounts=accounts).management(publication_id))


@router.put("/publications/{publication_id}/permissions", response_model=list[ArticleConfig])
async def permissions(
    publication_id: str,
    body: PermissionInput,
    session: SessionDep,
    accounts: CommunityDirectoryDep,
    principal: PublicStudioAuth,
):
    return await call(
        Community(session, principal, accounts=accounts).permissions(publication_id, body)
    )


@router.get("/official-import/preview", response_model=SeedPreview)
async def import_preview(principal: PublicStudioAuth):
    try:
        return preview(principal)
    except ThoughtError as exc:
        raise HTTPException(exc.status, {"code": exc.code, "message": str(exc)}) from None


@router.get("/official-import/{request_id}", response_model=ThoughtImportOut)
async def import_receipt(request_id: str, session: SessionDep, principal: PublicStudioAuth):
    return await call(receipt(session, principal, request_id))


@router.get("/official-links/{library_key}", response_model=list[LegacyTarget])
async def legacy_link(
    library_key: str,
    session: SessionDep,
    accounts: CommunityDirectoryDep,
    principal: PublicStudioAuth,
    document_key: str = "",
):
    return await call(
        Community(session, principal, accounts=accounts).run(
            resolve_legacy, library_key, document_key
        )
    )


@router.post(
    "/publications/{publication_id}/references", response_model=list[CommunityReferenceTarget]
)
async def references(
    publication_id: str,
    body: ResolveReferences,
    session: SessionDep,
    accounts: CommunityDirectoryDep,
    principal: PublicStudioAuth,
):
    return await call(
        Community(session, principal, accounts=accounts).run(
            resolve_references, publication_id, body.ids
        )
    )
