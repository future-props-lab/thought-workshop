from sqlalchemy import select, text

from fpl_thought.business.knowledge import KnowledgeBases
from fpl_thought.business.knowledge_tools.schemas import LibraryExportSnapshot
from fpl_thought.business.multitable.content import project as project_content
from fpl_thought.business.notes import note_out
from fpl_thought.business.schemas.document import file_ids
from fpl_thought.business.storage.models import ThoughtNote
from fpl_thought.business.website.asset_metadata import AssetMetadata


async def export_snapshot(session, owner_user_id, project_id, *, assets: AssetMetadata):
    # sqlite3's legacy mode does not begin a transaction for SELECT. Start an
    # explicit read snapshot so metadata, documents and assets share one view.
    await session.rollback()
    await session.execute(text("BEGIN"))
    knowledge = KnowledgeBases(session, owner_user_id)
    project = await knowledge.get(project_id)
    output = await knowledge.output(project)
    rows = list(
        await session.scalars(
            select(ThoughtNote)
            .where(
                ThoughtNote.owner_user_id == owner_user_id,
                ThoughtNote.knowledge_base_id == project_id,
                ThoughtNote.deleted_at.is_(None),
            )
            .order_by(ThoughtNote.position, ThoughtNote.id)
        )
    )
    ids = {asset for row in rows for asset in file_ids(row.document)}
    if project.cover_asset_id:
        ids.add(project.cover_asset_id)
    if ids:
        await assets.describe(ids)
    value = LibraryExportSnapshot(
        knowledge_base=output.model_dump(mode="json"),
        documents=[
            {
                **note_out(row).model_dump(mode="json"),
                "kind": "note",
                "document": await project_content(session, owner_user_id, row),
            }
            for row in rows
        ],
        asset_ids=sorted(ids),
    )
    await session.rollback()
    return value
