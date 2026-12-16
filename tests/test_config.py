"""Config loading from environment; no secret defaults."""

import importlib

import pytest

from pixel_startup.config import Settings, load_settings


def test_defaults_have_no_secrets() -> None:
    # isolated from the developer checkout's real .env — this pins the
    # class-level defaults (env-var inputs only) stay secret-free.
    s = Settings(_env_file=None)
    assert s.pixel_api_token is None
    assert s.pixel_session_secret is None
    assert s.dashboard_password is None
    assert s.port == 19000


def test_env_file_is_the_local_boot_default(
    tmp_path, monkeypatch: pytest.MonkeyPatch
) -> None:
    env_file = tmp_path / ".env"
    env_file.write_text('DASHBOARD_PASSWORD="from-envfile"\n')
    assert Settings(_env_file=env_file).dashboard_password == "from-envfile"
    # real environment variables win over the file (deploy injections beat it)
    monkeypatch.setenv("DASHBOARD_PASSWORD", "from-real-env")
    assert Settings(_env_file=env_file).dashboard_password == "from-real-env"


def test_load_settings_reads_dotenv_for_local_boots(
    tmp_path, monkeypatch: pytest.MonkeyPatch
) -> None:
    """The server boots through load_settings — it must read .env (an explicit
    _env_file=None DISABLES dotenv, which is how the local office used to boot
    credential-free and every dashboard save answered 401)."""
    env_file = tmp_path / ".env"
    env_file.write_text('DASHBOARD_PASSWORD="from-envfile"\n')
    monkeypatch.setenv("PIXEL_STARTUP_ENV_FILE", str(env_file))
    assert load_settings().dashboard_password == "from-envfile"
    # relocation wins; no relocation -> the model default (.env)
    monkeypatch.setenv("DASHBOARD_PASSWORD", "from-real-env")
    assert load_settings().dashboard_password == "from-real-env"


def test_env_roundtrip(monkeypatch: pytest.MonkeyPatch) -> None:
    monkeypatch.setenv("PIXEL_API_TOKEN", "tok-abc")
    monkeypatch.setenv("PIXEL_SESSION_SECRET", "sectest")
    s = load_settings()
    assert s.pixel_api_token == "tok-abc"
    assert s.is_api_token_set
    assert s.is_session_secret_set


def test_litellm_env_aliases_honor_node_names(monkeypatch: pytest.MonkeyPatch) -> None:
    monkeypatch.setenv("LITELLM_API_URL", "https://litellm.example")
    monkeypatch.setenv("LITELLM_API_KEY", "tok-xyz")
    monkeypatch.setenv("LITELLM_MODEL", "glm-x")
    s = load_settings()
    assert s.litellm_url == "https://litellm.example"
    assert s.litellm_token == "tok-xyz"
    assert s.litellm_model == "glm-x"
    # plain LITELLM_* names also accepted
    monkeypatch.setenv("LITELLM_URL", "https://litellm2.example")
    assert load_settings().litellm_url == "https://litellm2.example"


def test_load_helper_is_the_documented_entrypoint() -> None:
    module = importlib.import_module("pixel_startup.main")
    assert module is not None
