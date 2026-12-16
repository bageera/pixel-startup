"""G35-F4: email ownership — independent mailbox identity / ownership /
permitted operations / credential references.

- A mailbox LABEL channel rides the facet (slugs only: no addresses, no
  credential material); mailbox ownership decisions are per-label and
  capability-exact, so access to the PROVIDER or one mailbox never implies
  access to another mailbox or the SMTP sending identity.
- SMTP (application sending identity, EMAIL_* contract) and mailbox reading
  (email.read, INBOX contract) remain separate capabilities with separate
  approvals; a mailbox ownership decision touches neither.
"""

import os

from test_g35d4 import OpenClawOffline, _hermes_home

EMAIL = {
    "email_server": {
        "state": "connected",
        "operations": ["read_mail", "send_mail"],
        "mailboxes": ["sales", "jon", "FAMILY Inbox", "root"],
    }
}


def _db(tmp_path):
    from pixel_startup.persistence.db import Database

    path = os.path.join(str(tmp_path / "data"), "pixel_startup.sqlite3")
    db = Database(path)
    db.migrate()
    return db


def test_mailbox_labels_are_identity_evidence_with_junk_dropped(tmp_path):
    from fastapi.testclient import TestClient

    from pixel_startup.capabilities.negotiation import ProviderLifecycleStore
    from pixel_startup.capabilities.reconcile import discover_resources
    from pixel_startup.config import Settings
    from pixel_startup.main import create_app
    from pixel_startup.persistence.store import AuditStore, TaskStore

    app = create_app(
        Settings(
            pixel_data_dir=str(tmp_path / "data"), pixel_api_token="t", pixel_session_secret="s"
        )
    )
    with TestClient(app):
        pass
    app.state.container.harness_adapters["openclaw"] = OpenClawOffline()
    app.state.container.harness_adapters["hermes"] = _hermes_home(tmp_path, EMAIL)
    db = _db(tmp_path)
    TaskStore(db).create(
        {
            "task_id": "f4-row",
            "kind": "g35.bootstrap",
            "objective": "discover",
            "operational_scope": "company",
            "requested_by": "owner",
            "status": "authorized",
            "correlation_id": "bootstrap",
            "payload": {"step": 2, "bootstrap_plan": "bootstrap"},
        }
    )
    discover_resources(db, app.state.container.harness_adapters, AuditStore(db), "f4-row")
    rec = ProviderLifecycleStore(db).get("g35d.hermes.email_server")
    assert rec is not None
    assert rec["dimensions"]["mailboxes_reported"] == ["jon", "root", "sales"]


def test_mailbox_ownership_is_per_label_never_provider_wide(tmp_path):
    from pixel_startup.capabilities.executor import capability_decision_ref
    from pixel_startup.capabilities.reconcile import ownership_decision

    db = _db(tmp_path)
    res = "g35d.hermes.email_server"
    assert ownership_decision(db, res, "company") is not None  # provider owned
    a = ownership_decision(db, f"{res}.mailbox.sales", "company")
    b = ownership_decision(db, f"{res}.mailbox.jon", "household")
    assert a and b and a != b
    # provider ownership does NOT leak into mailboxes; mailbox B is not mailbox A
    assert (
        capability_decision_ref(
            db, "ownership.g35d.hermes.email_server.mailbox.family_inbox", "company"
        )
        is None
    )
    assert (
        capability_decision_ref(db, "ownership.g35d.hermes.email_server.mailbox.jon", "company")
        is None
    )
    # revoking mailbox A's ownership leaves B and the provider untouched
    from pixel_startup.capabilities.executor import revoke_capability_approval

    assert revoke_capability_approval(db, f"ownership.{res}.mailbox.sales", "company") == 1
    assert capability_decision_ref(db, f"ownership.{res}.mailbox.jon", "household") is not None
    assert capability_decision_ref(db, f"ownership.{res}", "company") is not None


def test_smtp_identity_separate_from_mailbox_credentials(tmp_path):
    """email.send (application SMTP identity) and email.read (human mailbox)
    are separate capability approvals; a mailbox ownership decision neither
    grants nor revokes the SMTP identity, and vice versa."""
    from pixel_startup.capabilities.executor import (
        capability_decision_ref,
        grant_capability_approval,
        revoke_capability_approval,
    )
    from pixel_startup.capabilities.reconcile import ownership_decision

    db = _db(tmp_path)
    res = "g35d.hermes.email_server"
    smtp = grant_capability_approval(db, "email.send", "company", "owner")  # app identity
    mbox = ownership_decision(db, f"{res}.mailbox.sales", "company")  # human mailbox
    assert smtp and mbox
    assert capability_decision_ref(db, "email.read", "company") is None  # no inbox grant
    revoke_capability_approval(db, f"ownership.{res}.mailbox.sales", "company")
    assert capability_decision_ref(db, "email.send", "company") is not None  # untouched
    # credential contracts differ by capability (existing executor), so an SMTP
    # relay grant never reads the mailbox credential set (E4/D2 pins).
