"""Hermes harness adapter (G8).

Interface: the filesystem Hermes itself maintains — the same two source-of-truth
files the deployed office's `integrations.js` reads. No private imports, nothing
routed through OpenClaw. Operations without a documented programmatic interface
return `supported: false` explicitly.
"""

import json
import os
import re
from pathlib import Path

UNSUPPORTED_OPERATIONS = (
    "task.submit",
    "task.result",
    "task.cancel",
    "activity.observe",
)


def _pid_alive(pid: object) -> bool:
    try:
        os.kill(int(str(pid)), 0)
        return True
    except (OverflowError, ValueError, TypeError):
        return False
    except PermissionError:
        return True  # foreign process we cannot signal = alive
    except OSError:
        return False


class HermesHomeAdapter:
    """G5 handler contract: invoke(operation, payload) -> dict."""

    provider_id = "hermes_home"
    category = "agent_harness"
    implementation = "python"

    def __init__(
        self, hermes_home: str | None = None, liveness_fn=None, liveness_mode: str = "pid"
    ) -> None:
        self.home = Path(hermes_home or os.environ.get("HERMES_HOME") or Path.home() / ".hermes")
        # Docker Desktop's Linux VM cannot see macOS pids - pid liveness there is
        # noise (random pid collisions). mode "file" trusts the lease/gateway
        # state files as evidence (hermes writes them live while it runs).
        if liveness_mode == "file":
            self._alive = liveness_fn or (lambda pid: True)
        else:
            self._alive = liveness_fn or _pid_alive

    def _read_json(self, relpath: str):
        path = self.home / relpath
        try:
            with open(path, encoding="utf-8") as f:
                return json.load(f)
        except (OSError, ValueError):
            return None

    def probe(self) -> dict:
        sessions_file = self._read_json("runtime/active_sessions.json")
        gateway_file = self._read_json("gateway_state.json")
        entries = sessions_file.get("entries", []) if isinstance(sessions_file, dict) else []
        live_sessions = [
            {
                "session_id": e.get("session_id"),
                "surface": e.get("surface"),
                "pid": e.get("pid"),
                "started_at": e.get("started_at"),
            }
            for e in entries
            if isinstance(e, dict) and self._alive(e.get("pid"))
        ]
        gateway_running = bool(
            gateway_file
            and gateway_file.get("gateway_state") == "running"
            and self._alive(gateway_file.get("pid"))
        )
        platforms = [
            name
            for name, p in (gateway_file or {}).get("platforms", {}).items()
            if isinstance(p, dict) and p.get("state") == "connected"
        ]
        # D7: the harness may claim per-platform available operations (e.g.
        # mattermost: read_channels/send_message). Names/status only - the
        # office records the AWARENESS; executing any operation stays a
        # separately authorized act. Unlisted/invalid shapes contribute nothing.
        _op_re = re.compile(r"^[a-z][a-z0-9_.]{0,63}$")
        platform_operations = {
            name: [
                op for op in (p.get("operations") or []) if isinstance(op, str) and _op_re.match(op)
            ]
            for name, p in (gateway_file or {}).get("platforms", {}).items()
            if isinstance(p, dict) and p.get("state") == "connected"
        }
        # D8: a harness may also claim a suggested SCOPE per platform. The
        # claim is a PROPOSAL - it never changes the organizational scope of
        # the record, and household proposals additionally need the CHO's
        # household decision (carried blocker). Junk/unknown enums drop.
        _SCOPES = ("company", "household", "unclassified")
        platform_scope_suggestions = {
            name: p["suggested_scope"]
            for name, p in (gateway_file or {}).get("platforms", {}).items()
            if isinstance(p, dict)
            and p.get("state") == "connected"
            and p.get("suggested_scope") in _SCOPES
        }
        # E2: a harness may claim a resource INSTANCE discriminator (slug) so
        # independent instances of one provider family are distinguishable;
        # claims are evidence only — records are never merged on name alone.
        platform_instances = {
            name: p["instance"]
            for name, p in (gateway_file or {}).get("platforms", {}).items()
            if isinstance(p, dict)
            and p.get("state") == "connected"
            and isinstance(p.get("instance"), str)
            and re.fullmatch(r"[a-z][a-z0-9_-]{0,63}", p["instance"])
        }
        # E5: a harness may report PER-CAPABILITY maturity within one service
        # (e.g. OpenProject: api available, smtp unknown, notifications
        # unverified). Independent states - a missing capability never
        # downgrades the working ones. Only the fixed enum passes.
        _CAPS = ("available", "missing", "unknown", "unverified")
        platform_capabilities = {
            name: {
                c: s
                for c, s in (p.get("capabilities") or {}).items()
                if isinstance(c, str) and re.fullmatch(r"[a-z][a-z0-9_.]{0,63}", c) and s in _CAPS
            }
            for name, p in (gateway_file or {}).get("platforms", {}).items()
            if (
                isinstance(p, dict)
                and p.get("state") == "connected"
                and isinstance(p.get("capabilities"), dict)
            )
        }
        # F4: harness may report MAILBOX LABELS it sees on an email platform
        # (slugs only, no addresses, no credentials). Provider access never
        # implies mailbox access - each label gets its own ownership decision.
        platform_mailboxes = {
            name: sorted(
                slug
                for slug in (p.get("mailboxes") or [])
                if isinstance(slug, str) and re.fullmatch(r"[a-z][a-z0-9_-]{0,63}", slug)
            )
            for name, p in (gateway_file or {}).get("platforms", {}).items()
            if isinstance(p, dict) and p.get("state") == "connected"
        }
        # F6: harness may report TEAM LABELS on a platform (slugs only).
        # Channel names never imply authorization - each team gets its own
        # ownership decision; instance access never implies team access.
        platform_teams = {
            name: sorted(
                slug
                for slug in (p.get("teams") or [])
                if isinstance(slug, str) and re.fullmatch(r"[a-z][a-z0-9_-]{0,63}", slug)
            )
            for name, p in (gateway_file or {}).get("platforms", {}).items()
            if isinstance(p, dict) and p.get("state") == "connected"
        }
        # G37-E2: harness may declare the CREDENTIAL AUTHORITY resolving a
        # platform (slug: env|sops|vaultwarden|os|none). Reference label only —
        # the slug cap and charset reject secret-shaped strings and values
        # never ride; a changed authority later flags re-authorization (E1).
        platform_credential_authorities = {
            name: p["credential_authority"]
            for name, p in (gateway_file or {}).get("platforms", {}).items()
            if isinstance(p, dict)
            and p.get("state") == "connected"
            and isinstance(p.get("credential_authority"), str)
            and re.fullmatch(r"[a-z][a-z0-9_-]{0,23}", p["credential_authority"])
        }
        return {
            "home": str(self.home),
            "online": gateway_running or bool(live_sessions),
            "gateway": {
                "state": "running" if gateway_running else "offline",
                "pid": gateway_file.get("pid") if gateway_file else None,
                "active_agents": (gateway_file or {}).get("active_agents", 0),
            },
            "platforms": platforms,
            "platform_operations": platform_operations,
            "platform_scope_suggestions": platform_scope_suggestions,
            "platform_instances": platform_instances,
            "platform_capabilities": platform_capabilities,
            "platform_mailboxes": platform_mailboxes,
            "platform_teams": platform_teams,
            "platform_credential_authorities": platform_credential_authorities,
            "sessions": live_sessions,
            "profiles": self.profiles(),
        }

    def profiles(self) -> list[str]:
        profiles_dir = self.home / "profiles"
        names = ["default"]
        try:
            if profiles_dir.is_dir():
                names += sorted(p.name for p in profiles_dir.iterdir() if p.is_dir())
        except OSError:
            # RO hostPath into a foreign-uid hermes home (e.g. profiles/ unreadable
            # to the container uid): EACCES must stay honest, never fatal.
            pass
        return names

    def invoke(self, operation: str, payload: dict | None = None) -> dict:
        _ = payload
        if operation in ("gateway.health", "session.status"):
            return {
                "supported": True,
                "kind": "health" if operation == "gateway.health" else "sessions",
                "result": self.probe(),
            }
        if operation in ("profile.discovery", "native_agent.discover"):
            probe = self.probe()
            return {
                "supported": True,
                "kind": "discovery",
                "result": {
                    "profiles": probe["profiles"],
                    "live_sessions": probe["sessions"],
                    "bindings": "employee binding is G9 (runtime identity binding), not yet wired",
                },
            }
        if operation in UNSUPPORTED_OPERATIONS:
            return {
                "supported": False,
                "operation": operation,
                "reason": "no programmatic task interface; Hermes uses the office REST API",
            }
        return {"supported": False, "operation": operation, "reason": "unknown operation"}
