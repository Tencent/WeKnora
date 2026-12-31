#!/usr/bin/env python3
"""Static security guardrails for Python services, Dockerfiles, Compose, and Helm.

Designed for fast, zero-dependency execution in both local pre-push/Make checks
and GitHub Actions CI. Existing technical debt is explicitly ratcheted so new
PRs cannot introduce regressions, and cleared debt entries must be removed to
lock in fixes permanently.
"""

from __future__ import annotations

import ast
import pathlib
import re
import sys
from typing import Dict, List

ROOT = pathlib.Path(__file__).resolve().parents[1]


def check_ratcheted(
    rule: str,
    guidance: str,
    found: Dict[str, List[str]],
    baseline: Dict[str, int],
    errors: List[str],
) -> None:
    for rel in sorted(set(found) | set(baseline)):
        hits = found.get(rel, [])
        allowed = baseline.get(rel, 0)
        if len(hits) > allowed:
            details = "\n    - ".join(hits)
            errors.append(
                f"[{rule}] {rel} has {len(hits)} violation(s), exceeding baseline {allowed}.\n"
                f"  Fix: {guidance}\n"
                f"  Sites:\n    - {details}"
            )
        elif allowed > 0 and len(hits) == 0:
            errors.append(
                f"[{rule}] {rel} now has 0 violations (baseline was {allowed}): "
                "remove it from the baseline in scripts/security_guard.py to lock in the fix"
            )


def _attr_chain(node: ast.AST) -> str:
    parts: List[str] = []
    cur = node
    while isinstance(cur, ast.Attribute):
        parts.append(cur.attr)
        cur = cur.value
    if isinstance(cur, ast.Name):
        parts.append(cur.id)
    return ".".join(reversed(parts))


def audit_python_sources(errors: List[str]) -> None:
    """Enforce strict zero-tolerance for dangerous Python execution/deserialization sinks."""
    found: Dict[str, List[str]] = {}
    scan_dirs = [ROOT / "docreader", ROOT / "mcp-server"]

    for base in scan_dirs:
        if not base.exists():
            continue
        for py_file in sorted(base.rglob("*.py")):
            parts = set(py_file.parts)
            if (
                "__pycache__" in parts
                or ".venv" in parts
                or "tests" in parts
                or py_file.name.startswith("test_")
                or py_file.name.endswith("_test.py")
            ):
                continue
            rel = py_file.relative_to(ROOT).as_posix()
            try:
                tree = ast.parse(py_file.read_text(encoding="utf-8"), filename=rel)
            except SyntaxError as exc:
                errors.append(f"[python-ast] syntax error parsing {rel}: {exc}")
                continue

            for node in ast.walk(tree):
                if not isinstance(node, ast.Call):
                    continue
                name = _attr_chain(node.func)
                line = getattr(node, "lineno", 0)
                if name in {"eval", "exec", "os.system", "os.popen", "pickle.load", "pickle.loads"}:
                    found.setdefault(rel, []).append(f"line {line}: {name}()")
                elif name == "yaml.load":
                    has_safe_loader = any(
                        kw.arg == "Loader"
                        and _attr_chain(kw.value).endswith(("SafeLoader", "CSafeLoader"))
                        for kw in node.keywords
                    )
                    if not has_safe_loader:
                        found.setdefault(rel, []).append(f"line {line}: yaml.load() without SafeLoader")
                elif name.startswith("subprocess.") or name in {"Popen", "run", "call", "check_call", "check_output"}:
                    for kw in node.keywords:
                        if kw.arg == "shell" and isinstance(kw.value, ast.Constant) and kw.value.value is True:
                            found.setdefault(rel, []).append(f"line {line}: {name}(..., shell=True)")

    check_ratcheted(
        "python-no-dangerous-sinks",
        "avoid eval/exec/os.system/pickle.loads/unsafe yaml.load/subprocess(shell=True)",
        found,
        {},
        errors,
    )


def audit_docreader_fail_closed(errors: List[str]) -> None:
    """Verify DocReader authentication stays fail-closed and its container stays non-root."""
    auth_py = ROOT / "docreader" / "auth.py"
    if auth_py.exists():
        text = auth_py.read_text(encoding="utf-8")
        if re.search(
            r'DOCREADER_ALLOW_UNAUTHENTICATED["\']\s*,\s*["\']true["\']',
            text,
            re.IGNORECASE,
        ):
            errors.append(
                "[docreader-auth-fail-closed] docreader/auth.py must never default "
                "DOCREADER_ALLOW_UNAUTHENTICATED to true"
            )

    dockerfile = ROOT / "docker" / "Dockerfile.docreader"
    if dockerfile.exists():
        users = [
            m.group(1).strip()
            for m in re.finditer(r"^\s*USER\s+(\S+)", dockerfile.read_text(encoding="utf-8"), re.MULTILINE)
        ]
        if not users or users[-1].lower() in {"root", "0", "0:0"}:
            errors.append(
                "[docreader-non-root] docker/Dockerfile.docreader must finish with a non-root USER"
            )


def audit_dockerfiles(errors: List[str]) -> None:
    """Ratchet supply-chain anti-patterns in Dockerfiles (curl|sh, GOSUMDB=off)."""
    pipe_sh: Dict[str, List[str]] = {}
    gosumdb_off: Dict[str, List[str]] = {}

    for df in sorted((ROOT / "docker").glob("Dockerfile*")):
        if not df.is_file():
            continue
        rel = df.relative_to(ROOT).as_posix()
        for idx, line in enumerate(df.read_text(encoding="utf-8").splitlines(), 1):
            stripped = line.strip()
            if stripped.startswith("#"):
                continue
            if re.search(r"\b(curl|wget)\b.*\|\s*(sh|bash)\b", line):
                pipe_sh.setdefault(rel, []).append(f"line {idx}: {stripped}")
            if re.search(r"\bGOSUMDB(_ARG)?\s*=\s*off\b", line):
                gosumdb_off.setdefault(rel, []).append(f"line {idx}: {stripped}")

    check_ratcheted(
        "dockerfile-no-unverified-pipe-to-shell",
        "copy pinned binaries from digest-pinned images or verify SHA-256 checksums instead of curl|sh",
        pipe_sh,
        {
            # Known debt in Dockerfile.app (rustup + uv installers); do not add new ones.
            "docker/Dockerfile.app": 2,
        },
        errors,
    )
    check_ratcheted(
        "dockerfile-gosumdb-enabled",
        "keep GOSUMDB enabled (sum.golang.org) during Go image builds",
        gosumdb_off,
        {
            # Known debt in Dockerfile.app; do not propagate to other Dockerfiles.
            "docker/Dockerfile.app": 1,
        },
        errors,
    )


def audit_compose_and_helm(errors: List[str]) -> None:
    """Prevent introducing privileged containers, host networking, or new insecure defaults."""
    compose = ROOT / "docker-compose.yml"
    if compose.exists():
        text = compose.read_text(encoding="utf-8")
        lines = text.splitlines()
        rel = "docker-compose.yml"

        privileged: Dict[str, List[str]] = {}
        host_net: Dict[str, List[str]] = {}
        unconfined: Dict[str, List[str]] = {}
        anon_auth: Dict[str, List[str]] = {}
        neo4j_apoc: Dict[str, List[str]] = {}

        for idx, line in enumerate(lines, 1):
            stripped = line.strip()
            if stripped.startswith("#"):
                continue
            if re.match(r"privileged:\s*true\b", stripped, re.IGNORECASE):
                privileged.setdefault(rel, []).append(f"line {idx}: {stripped}")
            if re.match(r"network_mode:\s*[\"']?host[\"']?\b", stripped, re.IGNORECASE):
                host_net.setdefault(rel, []).append(f"line {idx}: {stripped}")
            if "seccomp:unconfined" in stripped:
                unconfined.setdefault(rel, []).append(f"line {idx}: {stripped}")
            if re.search(r"AUTHENTICATION_ANONYMOUS_ACCESS_ENABLED\s*[:=]\s*['\"]?true", stripped, re.IGNORECASE):
                anon_auth.setdefault(rel, []).append(f"line {idx}: {stripped}")
            if re.search(r"NEO4J_apoc_(export|import)_file_enabled\s*[:=]\s*['\"]?true", stripped, re.IGNORECASE):
                neo4j_apoc.setdefault(rel, []).append(f"line {idx}: {stripped}")

        check_ratcheted("compose-no-privileged", "never run services with privileged: true", privileged, {}, errors)
        check_ratcheted("compose-no-host-network", "never run services with network_mode: host", host_net, {}, errors)
        check_ratcheted(
            "compose-no-new-seccomp-unconfined",
            "avoid seccomp:unconfined in docker-compose.yml",
            unconfined,
            {rel: 1},
            errors,
        )
        check_ratcheted(
            "compose-no-new-anonymous-auth",
            "require authentication on backend/vector services",
            anon_auth,
            {rel: 1},
            errors,
        )
        check_ratcheted(
            "compose-no-new-neo4j-apoc-file-io",
            "disable NEO4J_apoc_export_file_enabled / NEO4J_apoc_import_file_enabled",
            neo4j_apoc,
            {rel: 2},
            errors,
        )

    helm_docreader = ROOT / "helm" / "templates" / "docreader.yaml"
    if helm_docreader.exists():
        text = helm_docreader.read_text(encoding="utf-8")
        if ".Values.docreader.securityContext" not in text:
            errors.append(
                "[helm-docreader-hardening] helm/templates/docreader.yaml must mount .Values.docreader.securityContext"
            )

    helm_values = ROOT / "helm" / "values.yaml"
    if helm_values.exists():
        vtext = helm_values.read_text(encoding="utf-8")
        m = re.search(r"^docreader:\n([\s\S]*?)(?=^\S|\Z)", vtext, re.MULTILINE)
        block = m.group(1) if m else ""
        for token in ("runAsNonRoot: true", "readOnlyRootFilesystem: true"):
            if token not in block:
                errors.append(
                    f"[helm-docreader-hardening] helm/values.yaml docreader section must retain `{token}`"
                )


def main() -> int:
    errors: List[str] = []
    audit_python_sources(errors)
    audit_docreader_fail_closed(errors)
    audit_dockerfiles(errors)
    audit_compose_and_helm(errors)

    if errors:
        print("Security guardrails FAILED:\n", file=sys.stderr)
        for err in errors:
            print(err, "\n", file=sys.stderr)
        return 1

    print("All Python / DocReader / Dockerfile / Compose / Helm security guardrails passed.")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
