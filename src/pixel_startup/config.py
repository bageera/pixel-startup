"""Typed configuration from environment (pydantic-settings).

Principle 5/G10: no secret values have defaults; secrets are loaded from the
environment only and are never logged. Presence flags (is_*_set) exist so that
logging and diagnostics can report capability without touching the value.
"""

import os

from pydantic import AliasChoices, Field
from pydantic_settings import BaseSettings, SettingsConfigDict


class Settings(BaseSettings):
    chroma_url: str | None = None  # G11: institutional memory endpoint
    chroma_api_token: str | None = None
    chroma_timeout_seconds: float = 5.0
    # G11 memory-palace wiring: the office searches the Hermes-groomed palace
    # collection; palace queries embed client-side via Ollama (/api/embed).
    chroma_memory_collection: str = "botmarley"
    chroma_embed_url: str | None = None
    chroma_embed_model: str = "nomic-embed-text"
    minio_endpoint: str | None = None  # G12: object storage (host[:port])
    minio_bucket: str = "pixel-artifacts"
    minio_access_key: str | None = None
    minio_secret_key: str | None = None
    mattermost_url: str | None = None  # G13: internal comms (live creds BLOCKED)
    mattermost_token: str | None = None
    mattermost_channels: str = ""  # comma-separated allowlist
    mattermost_team: str = ""  # reference only; the harness owns the team/channel creation
    # G15: read-only infra providers (live rows BLOCKED until owner configures)
    odoo_url: str | None = None
    odoo_api_key: str | None = None
    homeassistant_url: str | None = None
    homeassistant_token: str | None = None
    rundeck_url: str | None = None
    rundeck_token: str | None = None
    grafana_url: str | None = None
    grafana_token: str | None = None
    github_url: str = "https://api.github.com"
    github_token: str | None = None
    freshrss_url: str | None = None
    freshrss_token: str | None = None
    # Aliases honor the node deployment's env names (LITELLM_API_URL/LITELLM_API_KEY)
    # so ONE secret feeds both backends; plain LITELLM_* also accepted.
    litellm_url: str | None = Field(
        default=None, validation_alias=AliasChoices("LITELLM_URL", "LITELLM_API_URL")
    )
    litellm_token: str | None = Field(
        default=None, validation_alias=AliasChoices("LITELLM_TOKEN", "LITELLM_API_KEY")
    )
    litellm_model: str | None = Field(default=None, validation_alias=AliasChoices("LITELLM_MODEL"))
    calendar_url: str | None = None
    calendar_token: str | None = None
    # pydantic-settings silently skips a missing .env; real env vars still win
    # (deploy injections beat the file) — .env is the local-boot default.
    model_config = SettingsConfigDict(env_file=".env", extra="ignore", populate_by_name=True)

    port: int = 19000
    # Operational
    pixel_data_dir: str = "./data"
    # G20 cut-over: internal upstream of the DEPRECATED node backend (strangler).
    # Empty => not-yet-migrated routes answer 501 with the honest deprecation body;
    # set (e.g. http://pixel-legacynode:19000) => they proxy with header passthrough.
    # Secrets (no defaults — fail closed when unset)
    pixel_session_secret: str | None = None
    pixel_api_token: str | None = None
    dashboard_password: str | None = None
    pixel_allow_no_password: bool = False
    # OpenClaw gateway (G7) — no secret defaults
    openclaw_gateway_url: str | None = None
    openclaw_gateway_token: str | None = None
    # Hermes home (G8) — filesystem interface, no secrets
    hermes_home: str | None = None

    @property
    def is_session_secret_set(self) -> bool:
        return bool(self.pixel_session_secret)

    @property
    def is_api_token_set(self) -> bool:
        return bool(self.pixel_api_token)

    @classmethod
    def load(cls) -> "Settings":
        return cls()


def load_settings() -> Settings:
    """Load Settings from the process environment (helper for tests + main).

    PIXEL_STARTUP_ENV_FILE relocations win; otherwise Settings() reads .env.
    NOTE: passing _env_file=None explicitly DISABLES dotenv (it is not a
    'fall back to the model default') — that is why the local server used to
    boot credential-free and every dashboard save answered 401.
    """
    env_file = os.environ.get("PIXEL_STARTUP_ENV_FILE")
    return Settings(_env_file=env_file) if env_file else Settings()  # type: ignore[call-arg]
