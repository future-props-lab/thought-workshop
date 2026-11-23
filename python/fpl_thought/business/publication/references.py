"""Resolve standard note references through visible publications, never private notes."""

from sqlalchemy import select

from fpl_thought.business.errors import ThoughtError
from fpl_thought.business.knowledge_tools.schemas import ReferenceTarget
from fpl_thought.business.publication.access import article, missing, publication
from fpl_thought.business.publication.catalog import visible
from fpl_thought.business.publication.models import Publication
from fpl_thought.business.storage.models import ThoughtNote


class CommunityReferenceTarget(ReferenceTarget):
    publication_id: str | None = None


async def resolve(session, principal, pub_id, ids, *, accounts):
    source = await publication(session, pub_id)
    rows, manager = await visible(session, principal, source, accounts=accounts)
    if not rows and not manager:
        raise missing()
    candidates = (
        await session.execute(
            select(ThoughtNote.id, Publication.id)
            .join(Publication, Publication.knowledge_base_id == ThoughtNote.knowledge_base_id)
            .where(
                ThoughtNote.id.in_(ids),
                ThoughtNote.owner_user_id == source.owner_user_id,
                Publication.owner_user_id == source.owner_user_id,
                Publication.active.is_(True),
            )
        )
    ).all()
    found = {}
    for note_id, target_id in candidates:
        try:
            target = await publication(session, target_id)
            _, note, _ = await article(session, principal, target, note_id, accounts=accounts)
        except ThoughtError as error:
            if error.status != 404:
                raise
            continue
        found[note_id] = CommunityReferenceTarget(
            id=note_id,
            available=True,
            title=note.title,
            knowledge_base_id=note.knowledge_base_id,
            publication_id=target.id,
            excerpt=note.search_text[:240],
            revision=note.revision,
        )
    return [
        found.get(id, CommunityReferenceTarget(id=id, available=False)) for id in dict.fromkeys(ids)
    ]
