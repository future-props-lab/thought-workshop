"""Explicit business, media and rendering composition owned by this application."""

import importlib
from pathlib import Path

from fpl_thought.contracts.gateway.routing import RouteCatalog
from fpl_thought.core_access import CoreAccess as OwnerAccess
from fpl_thought.identity_clients.authorization import LiveAuthorization
from fpl_thought.internal import ComponentTransport, create_identity
from fpl_thought.runtime.http.capability_client import CapabilityClient
from fpl_thought.settings import Settings

APP_ID = "dsh-thought-workshop"
SERVICE = "thought"
PORT = 9363
PROJECT_ROOT = Path(__file__).resolve().parents[2]
CONTRACT_ROOT = Path(__file__).resolve().parent / "resources/contracts"
if not CONTRACT_ROOT.is_dir():
    CONTRACT_ROOT = PROJECT_ROOT / "contracts"


def initialize(root):
    from fpl_thought.owner_access import initialize_auth
    from fpl_thought.runtime.database.migrations import apply

    initialize_auth(root)
    from fpl_thought.core_access import initialize as initialize_identity

    initialize_identity(root)
    from fpl_thought.adapter_store import initialize as initialize_dispatch

    initialize_dispatch(root / "core-dispatch.db")
    for service, module in [(SERVICE, "business"), ("assets", "media"), ("rendering", "rendering")]:
        apply(
            root / service / "service.db",
            service,
            importlib.import_module(
                "fpl_thought." + module + ".storage.migrations.registry"
            ).MIGRATIONS,
        )


def create_components(root, *, run_worker=True, embedded_core=None):
    from fpl_thought.assembly.application.application import create_app as business_app
    from fpl_thought.assembly.media.application import create_app as media_app
    from fpl_thought.assembly.rendering.application import create_app as rendering_app
    from fpl_thought.media.clients.retention import RetentionClient
    from fpl_thought.rendering.settings import RenderingSettings

    if embedded_core is None:
        access = OwnerAccess(root)
    else:
        from .embedded import EmbeddedAccess
        access = EmbeddedAccess(root, embedded_core)
    catalog = RouteCatalog.read(CONTRACT_ROOT / "ownership.json")
    transport = ComponentTransport()
    transport.access = access
    from fpl_thought.core_peer import CorePeer

    transport.peer = CorePeer(root, access, transport, SERVICE)
    transport.components["identity"] = create_identity(access, catalog)
    credentials = access.state["credentials"]
    peers = access.state["peers"]

    def capability(service):
        return CapabilityClient(
            service=service, credential=credentials[service], catalog=catalog, transport=transport
        )

    def identity(service):
        return LiveAuthorization(
            service=service, credential=credentials[service], transport=transport
        )

    import base64
    import hashlib

    key = base64.urlsafe_b64encode(
        hashlib.sha256(access.state["session_secret"].encode()).digest()
    ).decode()
    media_options = {}
    if SERVICE in {"presentation", "galgame"}:
        media_options[SERVICE + "_archive_key"] = peers["archive"]
    if SERVICE == "thought":
        from fpl_thought.media.community_assets import CommunityAssetChecks

        media_options["thought_upload_result_key"] = peers["archive"]
        media_options["community_asset_checks"] = CommunityAssetChecks(
            identity_credential=credentials["assets"],
            thought_credential=peers["segment_assets"],
            transport=transport,
        )
    transport.components["assets"] = media_app(
        settings=Settings(
            fpl_database_path=str((root / "assets/service.db").resolve()), fpl_secrets_key=key
        ),
        catalog=catalog,
        public_key=access.public_key,
        identity=identity("assets"),
        capabilities=capability("assets"),
        cleanup=run_worker,
        **media_options,
    )
    transport.components["rendering"] = rendering_app(
        settings=RenderingSettings(root / "rendering/service.db"),
        catalog=catalog,
        public_key=access.public_key,
        identity=identity("rendering"),
        capabilities=capability("rendering"),
        run_worker=run_worker,
    )
    from fpl_thought.core_models import create_models
    from fpl_thought.core_pool import CorePool

    if embedded_core is None:
        transport.core = CorePool(root, access, "thought-workshop", "思绪工坊")
    else:
        from .embedded import EmbeddedPool
        transport.core = EmbeddedPool(root, access, embedded_core)
    options = dict(
        state_root=root / SERVICE,
        catalog=catalog,
        public_key=access.public_key,
        credential=credentials[SERVICE],
        transport=transport,
        run_worker=run_worker,
        schema_path=CONTRACT_ROOT / "source-openapi.json",
    )
    if SERVICE in {"presentation", "galgame"}:
        options["archive_key"] = peers["archive"]
    if SERVICE == "thought":
        options.update(
            identity=identity("thought"),
            retention_client=RetentionClient(
                service="thought", credential=credentials["thought"], transport=transport
            ),
            assets_peer_credential=peers["segment_assets"],
            upload_receipt_credential=peers["archive"],
        )
    transport.components[SERVICE] = business_app(**options)

    from fpl_thought.core_integrations import create_integrations

    transport.components["integrations"] = create_integrations(access, transport.core)
    transport.components["models"] = create_models(root, access, transport.core)
    return access, catalog, transport
