import pytest
from cryptography.hazmat.primitives.asymmetric.ed25519 import Ed25519PrivateKey

def test_community_capability_has_strict_five_second_lifetime():
    import jwt
    from fpl_thought.contracts.identity.claims import Actor, issue_context
    from fpl_thought.contracts.thought_workshop.community_assets import CommunityAssetEvidence, CommunityAssetRequest, issue_community_asset, verify_community_asset
    key = Ed25519PrivateKey.generate()
    actor = Actor('viewer', 'user', 'session', ('studio:read',), session_id='session')
    path = '/v1/thought-workshop/community/publications/pub/assets/file/content'
    source = issue_context(actor, service='thought', method='GET', path=path, private_key=key, key_id='test')
    body = CommunityAssetRequest(source_assertion=source, source_method='GET', source_path=path, evidence=CommunityAssetEvidence(viewer_id='viewer', source_owner_id='owner', publication_id='pub', publication_revision=1, asset_id='file', note_id='note', note_revision=1, article_revision=1, cover=False))
    expired = issue_community_asset(actor, body, private_key=key, key_id='test', now=100)
    with pytest.raises(jwt.ExpiredSignatureError):
        verify_community_asset(expired, public_key=key.public_key())
