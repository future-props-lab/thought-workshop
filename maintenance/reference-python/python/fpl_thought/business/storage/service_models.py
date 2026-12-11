"""Thought-owned tables; external IDs remain opaque in the independent schema."""

from fpl_thought.business.external_sync.models import (
    ArticleSyncAsset,
    ArticleSyncBinding,
    ArticleSyncStep,
    ArticleSyncTask,
)
from fpl_thought.business.knowledge_tools.models import (
    ThoughtCheckpoint,
    ThoughtDocumentReference,
    ThoughtReadingState,
    ThoughtSavedFilter,
    ThoughtTemplate,
    ThoughtTemplateAsset,
)
from fpl_thought.business.multitable.models import (
    DataAsset,
    DataChange,
    DataField,
    DataRecord,
    DataTable,
    DataView,
)
from fpl_thought.business.publication.models import (
    ArticleMember,
    CommunityFavorite,
    CommunityUpload,
    OfficialImportReceipt,
    OfficialSource,
    Publication,
    PublishedArticle,
)
from fpl_thought.business.storage.archive_records import ThoughtArchiveImport
from fpl_thought.business.storage.community_upload_records import ThoughtCommunityUpload
from fpl_thought.business.storage.models import (
    ThoughtHistoryAsset,
    ThoughtKnowledgeBase,
    ThoughtNote,
    ThoughtNoteAsset,
    ThoughtNoteHistory,
)
from fpl_thought.business.storage.retention_records import ThoughtReferenceMutation
from fpl_thought.business.storage.upload_records import ThoughtUploadIntent
from fpl_thought.runtime.database.project_operations import ProjectOperationReceipt

MODELS = (
    ThoughtArchiveImport,
    ThoughtCommunityUpload,
    ThoughtReferenceMutation,
    ThoughtUploadIntent,
    ArticleSyncBinding,
    ArticleSyncTask,
    ArticleSyncStep,
    ArticleSyncAsset,
    ThoughtDocumentReference,
    ThoughtTemplate,
    ThoughtTemplateAsset,
    ThoughtCheckpoint,
    ThoughtSavedFilter,
    ThoughtReadingState,
    ThoughtKnowledgeBase,
    ThoughtNote,
    ThoughtNoteAsset,
    ThoughtNoteHistory,
    ThoughtHistoryAsset,
    DataTable,
    DataField,
    DataView,
    DataRecord,
    DataChange,
    DataAsset,
    Publication,
    PublishedArticle,
    ArticleMember,
    CommunityFavorite,
    CommunityUpload,
    OfficialSource,
    OfficialImportReceipt,
    ProjectOperationReceipt,
)

ACCOUNT_MODELS = tuple(model for model in MODELS if hasattr(model, "owner_user_id"))
