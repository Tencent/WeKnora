"""PDF parser backed by OpenDataLoader PDF (Apache-2.0).

Requires Java 11+ on PATH and the ``opendataloader-pdf`` Python package.
Each ``convert()`` spawns a JVM; concurrency is limited via
``DOCREADER_ODL_MAX_WORKERS``.

Hybrid mode (``docling-fast``, etc.) needs a running
``opendataloader-pdf-hybrid`` server — configure ``DOCREADER_ODL_HYBRID_URL``.
"""

from __future__ import annotations

import base64
import hashlib
import html
import logging
import os
import re
import shutil
import tempfile
from urllib.parse import urlsplit

import urllib3
from typing import Any, Callable, Dict, Iterable, Iterator, List, Mapping, Optional, Set, Tuple

from docreader.config import CONFIG
from docreader.models.document import Document
from docreader.parser.base_parser import BaseParser
from docreader.parser.concurrency import parser_worker_limit
from docreader.parser.stream import ParsedDocumentStream, StreamedImage
from docreader.utils.ssrf import is_ssrf_safe_url
from docreader.utils.ssrf_proxy import checked_address_sync

logger = logging.getLogger(__name__)

_MIN_CHARS_PER_PAGE = 20
# Match Go ImageResolver.minImageDimension (64px) so tiny decorative/split
# fragments are filtered before consuming the image budget.
_MIN_IMAGE_DIMENSION = 64
_HASH_CHUNK_BYTES = 65536
_IMAGE_SUFFIXES = (".png", ".jpg", ".jpeg", ".gif", ".webp", ".bmp")
_IMAGE_REF_RE = re.compile(
    r"!\[(?P<alt>[^\]]*)\]\((?P<md_url>[^)]+)\)"
    r"|<img\b(?P<html_pre>[^>]*?\ssrc\s*=\s*)(?P<quote>[\"'])(?P<html_url>[^\"']+)(?P=quote)(?P<html_post>[^>]*)>",
    re.IGNORECASE,
)
_MD_TITLE_SUFFIX_RE = re.compile(r"""\s+(?:"[^"]*"|'[^']*')\s*$""")
_IMAGE_FILE_NUM_RE = re.compile(r"^imageFile(\d+)\.", re.I)
_EXCESS_BLANK_LINES_RE = re.compile(r"\n{3,}")


def _override_str(overrides: Optional[Mapping[str, Any]], key: str, default: str = "") -> str:
    if overrides:
        v = overrides.get(key)
        if v is not None and str(v).strip() != "":
            return str(v).strip()
    return default


def _override_bool(overrides: Optional[Mapping[str, Any]], key: str, default: bool) -> bool:
    if overrides:
        v = overrides.get(key)
        if v is not None and str(v).strip() != "":
            return str(v).strip().lower() in {"1", "true", "yes", "y", "on"}
    return default


def _java_available() -> Tuple[bool, str]:
    if not shutil.which("java"):
        return False, "需要 Java 11+（JRE），请安装并在 PATH 中配置 java"
    return True, ""


def _package_available() -> Tuple[bool, str]:
    try:
        import opendataloader_pdf  # noqa: F401
    except ImportError as e:
        return False, f"opendataloader-pdf 未安装: {e}"
    return True, ""


def _ping_hybrid(
    url: str,
    *,
    timeout_sec: float = 5.0,
    retries: int = 3,
    retry_delay_sec: float = 2.0,
) -> Tuple[bool, str]:
    import time

    try:
        parsed = urlsplit(url)
        if (parsed.scheme not in {"http", "https"} or not parsed.hostname
                or parsed.username is not None or parsed.query or parsed.fragment
                or "\\" in url or parsed.port == 0):
            raise ValueError("invalid hybrid base URL")
        path = parsed.path.rstrip("/") + "/health"
        ip, port = checked_address_sync(parsed._replace(path=path).geturl())
    except ValueError as exc:
        return False, f"OpenDataLoader hybrid URL 被 SSRF 防护拦截: {exc}"

    # Dial only the validated address. Preserve the original host for HTTP,
    # SNI and certificate verification. Health checks never follow redirects.
    if parsed.scheme == "https":
        pool = urllib3.HTTPSConnectionPool(
            ip, port, server_hostname=parsed.hostname, assert_hostname=parsed.hostname,
        )
    else:
        pool = urllib3.HTTPConnectionPool(ip, port)
    last_err = ""
    with pool:
        for attempt in range(max(1, retries)):
            try:
                with pool.urlopen(
                    "GET", path, headers={"Host": parsed.netloc}, retries=False,
                    redirect=False, timeout=timeout_sec, preload_content=False,
                ) as resp:
                    if 200 <= resp.status < 300:
                        return True, ""
                    last_err = f"hybrid 健康检查 HTTP {resp.status}"
            except (urllib3.exceptions.HTTPError, OSError) as exc:
                last_err = f"hybrid 健康检查失败: {exc}"
            if attempt + 1 < retries:
                time.sleep(retry_delay_sec)
    hint = (
        "；若刚执行 make dev-start --odl-hybrid，请等待镜像构建/服务就绪"
        "（docker logs WeKnora-odl-hybrid）"
    )
    return False, last_err + hint


def opendataloader_available(
    overrides: Optional[Mapping[str, Any]] = None,
    quick: bool = False,
) -> Tuple[bool, str]:
    """Registry / ListEngines availability probe.

    When ``quick`` is set the hybrid health check uses a single short-timeout
    attempt with no retries, so it can be used for fast status listing without
    blocking on long retry/backoff loops. Parsing keeps the patient retry
    behavior to tolerate a hybrid service that is still starting up.
    """
    ok, msg = _java_available()
    if not ok:
        return False, msg
    ok, msg = _package_available()
    if not ok:
        return False, msg

    hybrid = _resolve_hybrid(overrides)
    if hybrid and hybrid.lower() not in ("off", ""):
        url = _resolve_hybrid_url(overrides)
        if url:
            if quick:
                return _ping_hybrid(url, retries=1, timeout_sec=2.0)
            return _ping_hybrid(url, retries=6, retry_delay_sec=5.0, timeout_sec=5.0)
    return True, ""


def _resolve_hybrid(overrides: Optional[Mapping[str, Any]] = None) -> str:
    return _override_str(overrides, "odl_hybrid", CONFIG.odl_hybrid)


def _resolve_hybrid_url(overrides: Optional[Mapping[str, Any]] = None) -> str:
    return _override_str(overrides, "odl_hybrid_url", CONFIG.odl_hybrid_url)


def _find_markdown_file(output_dir: str, pdf_stem: str) -> str:
    candidates = []
    for root, _, files in os.walk(output_dir):
        for name in files:
            if name.lower().endswith(".md"):
                path = os.path.join(root, name)
                candidates.append(path)
    if not candidates:
        raise FileNotFoundError(f"OpenDataLoader 未在 {output_dir} 生成 markdown 文件")
    for path in candidates:
        base = os.path.splitext(os.path.basename(path))[0]
        if base == pdf_stem or base.startswith(pdf_stem):
            return path
    candidates.sort(key=lambda p: os.path.getmtime(p), reverse=True)
    return candidates[0]


def _normalize_odl_image_url(raw: str) -> str:
    """OpenDataLoader wraps paths as ``<images/foo.png>``; storage may HTML-escape them."""
    s = html.unescape((raw or "").strip())
    s = s.replace("&lt;", "<").replace("&gt;", ">").replace("&amp;", "&")
    s = s.strip().strip("<>").strip().strip('"').strip("'")
    if s.startswith("./"):
        s = s[2:]
    return s.replace("\\", "/")


def _canonical_image_ref(abs_path: str, output_dir: str) -> str:
    """Use ``images/<file>`` keys to match OpenDataLoader markdown conventions."""
    rel = os.path.relpath(abs_path, output_dir).replace("\\", "/")
    name = os.path.basename(abs_path)
    if rel.startswith("images/"):
        return rel
    return f"images/{name}"


def _extract_md_image_url(raw_target: str) -> str:
    """Extract the URL portion of a markdown image destination.

    Handles angle-bracketed URLs (including paths with spaces such as
    ``<images/my fig.png>``), HTML-escaped angle brackets, and optional
    quoted titles without splitting spaces inside the path itself.
    """
    s = (raw_target or "").strip()
    if not s:
        return ""
    if s.startswith("<"):
        end = s.find(">")
        if end > 0:
            return s[: end + 1]
    if s.startswith("&lt;"):
        end = s.find("&gt;")
        if end > 0:
            return s[: end + 4]
    return _MD_TITLE_SUFFIX_RE.sub("", s).strip()


def _list_image_refs(output_dir: str) -> Dict[str, str]:
    """Map canonical ref -> absolute path for extracted images without reading bytes.

    OpenDataLoader can emit one image file per detected layout element (e.g.
    ~100k files on watermark/split-element PDFs, #7012). Keep only paths during
    markdown rewriting; image files stay on disk until inspected and streamed.
    """
    ref_paths: Dict[str, str] = {}
    for root, _, files in os.walk(output_dir):
        for name in files:
            if not name.lower().endswith(_IMAGE_SUFFIXES):
                continue
            abs_path = os.path.join(root, name)
            ref = _canonical_image_ref(abs_path, output_dir)
            ref_paths.setdefault(ref, abs_path)
    return ref_paths


def _register_image_alias(aliases: Dict[str, str], alias: str, canonical: str) -> None:
    key = _normalize_odl_image_url(alias)
    if key:
        aliases[key] = canonical


def _build_path_alias_map(refs: Iterable[str]) -> Dict[str, str]:
    """Map normalized ODL markdown/HTML spellings to canonical image refs."""
    aliases: Dict[str, str] = {}
    for ref in refs:
        base = os.path.basename(ref)
        for variant in (ref, base, f"images/{base}"):
            _register_image_alias(aliases, variant, ref)
    return aliases


def _numbered_image_index(
    aliases: Dict[str, str],
) -> Tuple[Dict[int, str], List[str]]:
    """Build O(1) lookup table + ordered list for ``imageFile<N>`` refs."""
    by_num: Dict[int, str] = {}
    for ref in {aliases[k] for k in aliases}:
        m = _IMAGE_FILE_NUM_RE.match(os.path.basename(ref))
        if m:
            by_num.setdefault(int(m.group(1)), ref)
    ordered = [by_num[n] for n in sorted(by_num)]
    return by_num, ordered


def _resolve_image_ref(
    url: str,
    aliases: Dict[str, str],
    numbered_index: Optional[Callable[[], Tuple[Dict[int, str], List[str]]]] = None,
) -> Optional[str]:
    key = _normalize_odl_image_url(url)
    if not key or key.startswith("data:"):
        return None
    if key in aliases:
        return aliases[key]
    base = os.path.basename(key)
    for candidate in (base, f"images/{base}"):
        if candidate in aliases:
            return aliases[candidate]
    m = _IMAGE_FILE_NUM_RE.match(base)
    if m:
        num = int(m.group(1))
        by_num, ordered = (
            numbered_index() if numbered_index else _numbered_image_index(aliases)
        )
        if num in by_num:
            return by_num[num]
        if ordered and 1 <= num <= len(ordered):
            return ordered[num - 1]
    return None


def _referenced_image_refs(
    markdown: str, refs: Iterable[str]
) -> Tuple[str, List[str], Dict[str, int]]:
    """Rewrite markdown and HTML ``<img>`` URLs to canonical refs without reading files.

    Returns ``(rewritten_markdown, referenced_refs_in_order, ref_counts)`` where
    ``ref_counts`` records how many times each canonical ref appears in the text.
    """
    aliases = _build_path_alias_map(refs)
    if not aliases:
        return markdown, [], {}

    cache: Dict[str, Optional[Tuple[Dict[int, str], List[str]]]] = {"numbered": None}

    def numbered_index() -> Tuple[Dict[int, str], List[str]]:
        if cache["numbered"] is None:
            cache["numbered"] = _numbered_image_index(aliases)
        return cache["numbered"]

    referenced: List[str] = []
    ref_counts: Dict[str, int] = {}

    def repl(match: re.Match[str]) -> str:
        md_url = match.group("md_url")
        if md_url is not None:
            url = _extract_md_image_url(md_url)
            canonical = _resolve_image_ref(url, aliases, numbered_index)
            if canonical is None:
                return match.group(0)
            if canonical not in ref_counts:
                referenced.append(canonical)
                ref_counts[canonical] = 1
            else:
                ref_counts[canonical] += 1
            return f"![{match.group('alt')}]({canonical})"

        html_url = match.group("html_url")
        canonical = _resolve_image_ref(html_url, aliases, numbered_index)
        if canonical is None:
            return match.group(0)
        if canonical not in ref_counts:
            referenced.append(canonical)
            ref_counts[canonical] = 1
        else:
            ref_counts[canonical] += 1
        quote = match.group("quote")
        return (
            f"<img{match.group('html_pre')}{quote}{canonical}{quote}"
            f"{match.group('html_post')}>"
        )

    return _IMAGE_REF_RE.sub(repl, markdown), referenced, ref_counts


def _rewrite_markdown_image_refs(
    markdown: str, images: Dict[str, str]
) -> str:
    """Rewrite markdown/HTML image URLs against a loaded ``{ref: data}`` dict."""
    if not images:
        return markdown
    text, _, _ = _referenced_image_refs(markdown, images.keys())
    return text


def _hash_file(path: str) -> bytes:
    """Compute a 16-byte BLAKE2b digest in bounded memory."""
    hasher = hashlib.blake2b(digest_size=16)
    with open(path, "rb") as f:
        while True:
            chunk = f.read(_HASH_CHUNK_BYTES)
            if not chunk:
                break
            hasher.update(chunk)
    return hasher.digest()


def _image_dimensions(path: str) -> Optional[Tuple[int, int]]:
    """Read image ``(width, height)`` from headers only; ``None`` if undecodable."""
    try:
        from PIL import Image
    except ImportError:
        return None
    try:
        with Image.open(path) as img:
            return img.size
    except Exception:
        return None


def _plan_referenced_images(
    refs: Iterable[str],
    ref_paths: Mapping[str, str],
    ref_counts: Mapping[str, int],
    *,
    max_images: int,
    max_image_bytes: int,
    max_total_bytes: int,
    repeat_threshold: int,
    min_dimension: int = _MIN_IMAGE_DIMENSION,
) -> Tuple[List[Tuple[str, str]], Dict[str, str], Set[str], Dict[str, int]]:
    """Filter, deduplicate, and bound referenced image files on disk.

    No image payload is retained in memory here: only file sizes, header
    dimensions, and streaming digests are inspected.

    Ordering guarantees:
    - Dedup and high-frequency watermark eviction run *before* count/byte caps
      (gated by ``known_sizes`` so over-cap files with unseen sizes incur zero
      file opens or reads).
    - Tiny decorative fragments (both dimensions < ``min_dimension``) are
      dropped before consuming ``max_images``.
    - Identical images whose total document occurrences reach
      ``repeat_threshold`` (per-page headers/footers/watermarks) are evicted,
      reclaiming their count slot and byte budget, and all of their refs are
      marked for stripping from the markdown.
    """
    kept_by_ref: Dict[str, Tuple[str, int]] = {}
    dup_aliases: Dict[str, str] = {}
    dropped_refs: Set[str] = set()
    owner_by_digest: Dict[bytes, str] = {}
    digest_refs: Dict[bytes, List[str]] = {}
    digest_occurrences: Dict[bytes, int] = {}
    repeat_digests: Set[bytes] = set()
    small_digests: Set[bytes] = set()
    known_sizes: Set[int] = set()
    cap_deferred: List[Tuple[str, str, int]] = []
    ref_order: Dict[str, int] = {}
    stats = {
        "referenced": 0,
        "kept": 0,
        "deduped": 0,
        "skipped_small": 0,
        "skipped_repeat": 0,
        "skipped_oversize": 0,
        "skipped_cap": 0,
        "skipped_truncated": 0,
    }
    total_bytes = 0

    def consider(
        ref: str, path: str, size: int, *, from_deferred: bool = False
    ) -> bool:
        """Process one candidate; return True if a watermark was evicted."""
        nonlocal total_bytes

        at_cap = len(kept_by_ref) >= max_images or total_bytes + size > max_total_bytes
        if from_deferred:
            if at_cap and size not in known_sizes:
                cap_deferred.append((ref, path, size))
                return False
            dropped_refs.discard(ref)
            stats["skipped_cap"] -= 1
        elif at_cap and size not in known_sizes:
            dropped_refs.add(ref)
            stats["skipped_cap"] += 1
            if repeat_threshold > 0:
                cap_deferred.append((ref, path, size))
            return False

        try:
            digest = _hash_file(path)
        except OSError:
            return False

        if digest in small_digests:
            dropped_refs.add(ref)
            stats["skipped_small"] += 1
            return False
        if digest in repeat_digests:
            dropped_refs.add(ref)
            stats["skipped_repeat"] += 1
            return False

        count = max(1, int(ref_counts.get(ref, 1)))
        owner = owner_by_digest.get(digest)
        if owner is not None:
            digest_occurrences[digest] += count
            if repeat_threshold > 0 and digest_occurrences[digest] >= repeat_threshold:
                owner_by_digest.pop(digest, None)
                _, owner_size = kept_by_ref.pop(owner)
                total_bytes -= owner_size
                prior_refs = digest_refs.pop(digest, [owner])
                for prior_alias in prior_refs[1:]:
                    dup_aliases.pop(prior_alias, None)
                dropped_refs.update(prior_refs)
                dropped_refs.add(ref)
                repeat_digests.add(digest)
                stats["kept"] -= 1
                stats["deduped"] -= len(prior_refs) - 1
                stats["skipped_repeat"] += len(prior_refs) + 1
                return True
            dup_aliases[ref] = owner
            digest_refs[digest].append(ref)
            stats["deduped"] += 1
            return False

        # New distinct payload: if already at cap, defer without decoding headers.
        if at_cap:
            dropped_refs.add(ref)
            stats["skipped_cap"] += 1
            if repeat_threshold > 0:
                cap_deferred.append((ref, path, size))
            return False

        dims = _image_dimensions(path)
        if dims is not None and dims[0] < min_dimension and dims[1] < min_dimension:
            small_digests.add(digest)
            dropped_refs.add(ref)
            stats["skipped_small"] += 1
            return False

        if repeat_threshold > 0 and count >= repeat_threshold:
            repeat_digests.add(digest)
            known_sizes.add(size)
            dropped_refs.add(ref)
            stats["skipped_repeat"] += 1
            return False

        kept_by_ref[ref] = (path, size)
        owner_by_digest[digest] = ref
        digest_refs[digest] = [ref]
        digest_occurrences[digest] = count
        known_sizes.add(size)
        total_bytes += size
        stats["kept"] += 1
        return False

    def backfill_deferred() -> None:
        """Reclaim slots/bytes freed by watermark eviction in document order."""
        while cap_deferred:
            pending = list(cap_deferred)
            cap_deferred.clear()
            evicted_again = False
            for cand_ref, cand_path, cand_size in pending:
                if consider(cand_ref, cand_path, cand_size, from_deferred=True):
                    evicted_again = True
            if not evicted_again:
                break

    for order_idx, ref in enumerate(refs):
        ref_order[ref] = order_idx
        stats["referenced"] += 1
        path = ref_paths.get(ref)
        if path is None:
            continue
        try:
            size = os.path.getsize(path)
        except OSError:
            continue
        if size <= 0:
            dropped_refs.add(ref)
            stats["skipped_small"] += 1
            continue
        if size > max_image_bytes:
            dropped_refs.add(ref)
            stats["skipped_oversize"] += 1
            continue

        if consider(ref, path, size):
            backfill_deferred()

    if stats["skipped_oversize"] or stats["skipped_cap"] or stats["skipped_repeat"]:
        logger.warning(
            "OpenDataLoaderParser: filtered referenced images "
            "(kept=%d deduped=%d small=%d repeat_dropped=%d oversize=%d cap=%d)",
            stats["kept"],
            stats["deduped"],
            stats["skipped_small"],
            stats["skipped_repeat"],
            stats["skipped_oversize"],
            stats["skipped_cap"],
        )

    kept_entries = [
        (ref, kept_by_ref[ref][0])
        for ref in sorted(kept_by_ref, key=lambda r: ref_order[r])
    ]
    return kept_entries, dup_aliases, dropped_refs, stats


def _apply_image_decisions(
    markdown: str,
    dup_aliases: Mapping[str, str],
    dropped_refs: Set[str],
) -> str:
    """Apply deduplication aliases and strip dropped ODL image references."""
    if not dup_aliases and not dropped_refs:
        return markdown

    stripped = False

    def repl(match: re.Match[str]) -> str:
        nonlocal stripped
        md_url = match.group("md_url")
        if md_url is not None:
            key = _normalize_odl_image_url(_extract_md_image_url(md_url))
            if key in dropped_refs:
                stripped = True
                return ""
            canonical = dup_aliases.get(key)
            if canonical is None:
                return match.group(0)
            return f"![{match.group('alt')}]({canonical})"

        key = _normalize_odl_image_url(match.group("html_url"))
        if key in dropped_refs:
            stripped = True
            return ""
        canonical = dup_aliases.get(key)
        if canonical is None:
            return match.group(0)
        quote = match.group("quote")
        return (
            f"<img{match.group('html_pre')}{quote}{canonical}{quote}"
            f"{match.group('html_post')}>"
        )

    out = _IMAGE_REF_RE.sub(repl, markdown)
    if stripped:
        out = _EXCESS_BLANK_LINES_RE.sub("\n\n", out).strip()
    return out


def _truncate_markdown_cleanly(text: str, max_chars: int) -> str:
    """Truncate markdown to at most ``max_chars`` without slicing mid-image tag."""
    if max_chars <= 0 or len(text) <= max_chars:
        return text
    candidate = text[:max_chars]
    nl = candidate.rfind("\n")
    if nl >= max_chars // 2:
        candidate = candidate[:nl].rstrip()

    cut = len(candidate)
    last_md_open = candidate.rfind("![")
    if last_md_open >= 0 and _IMAGE_REF_RE.match(candidate, last_md_open) is None:
        cut = min(cut, last_md_open)
    last_img_open = candidate.lower().rfind("<img")
    if last_img_open >= 0 and _IMAGE_REF_RE.match(candidate, last_img_open) is None:
        cut = min(cut, last_img_open)
    if 0 < cut < len(candidate):
        return candidate[:cut].rstrip()
    return candidate


def _prune_kept_images(
    text: str, kept_entries: List[Tuple[str, str]]
) -> List[Tuple[str, str]]:
    """Drop kept images whose references were removed by content truncation."""
    if not kept_entries:
        return kept_entries
    surviving: Set[str] = set()
    for match in _IMAGE_REF_RE.finditer(text):
        raw = match.group("md_url")
        url = _extract_md_image_url(raw) if raw is not None else match.group("html_url")
        key = _normalize_odl_image_url(url)
        if key:
            surviving.add(key)
    return [(ref, path) for ref, path in kept_entries if ref in surviving]


def _iter_kept_images(kept_entries: List[Tuple[str, str]]) -> Iterator[StreamedImage]:
    """Stream kept image files from disk one at a time."""
    for ref, path in kept_entries:
        try:
            with open(path, "rb") as f:
                data = f.read()
        except OSError:
            continue
        yield StreamedImage(ref_path=ref, image_data=data)


def _load_kept_images_base64(kept_entries: List[Tuple[str, str]]) -> Dict[str, str]:
    """Materialize kept image files as base64 for unary callers."""
    images: Dict[str, str] = {}
    for item in _iter_kept_images(kept_entries):
        images[item.ref_path] = base64.b64encode(item.image_data).decode("utf-8")
    return images


_ALLOWED_ODL_HYBRID_BACKENDS = {"docling-fast", "hancom-ai"}
_ALLOWED_ODL_HYBRID_MODES = {"auto", "full"}


def _validate_and_pin_hybrid_url(raw_url: str) -> str:
    """Validate an OpenDataLoader hybrid URL against SSRF rules.

    Rejects embedded credentials, query/fragment smuggling, non-http(s) schemes,
    and private/metadata addresses using the same strict parser as _ping_hybrid.
    """
    parsed = urlsplit(raw_url)
    if (
        parsed.scheme not in {"http", "https"}
        or not parsed.hostname
        or parsed.username is not None
        or parsed.query
        or parsed.fragment
        or "\\" in raw_url
        or parsed.port == 0
    ):
        raise RuntimeError("OpenDataLoader hybrid URL 格式非法")
    safe, reason = is_ssrf_safe_url(raw_url)
    if not safe:
        raise RuntimeError(f"OpenDataLoader hybrid URL 被 SSRF 防护拦截: {reason}")
    try:
        ip, port = checked_address_sync(raw_url)
    except ValueError as exc:
        raise RuntimeError(f"OpenDataLoader hybrid URL 被 SSRF 防护拦截: {exc}") from exc
    if parsed.scheme == "http":
        host = f"[{ip}]" if ":" in ip else ip
        return parsed._replace(netloc=f"{host}:{port}").geturl()
    return raw_url


def _run_convert(
    pdf_path: str,
    output_dir: str,
    image_dir: str,
    overrides: Optional[Mapping[str, Any]] = None,
) -> None:
    import opendataloader_pdf

    kwargs: Dict[str, Any] = {
        "input_path": pdf_path,
        "output_dir": output_dir,
        "format": "markdown",
        "image_output": "external",
        "image_dir": image_dir,
        "quiet": True,
        "markdown_with_html": _override_bool(
            overrides, "odl_markdown_with_html", CONFIG.odl_markdown_with_html
        ),
    }
    hybrid = _resolve_hybrid(overrides)
    if hybrid and hybrid.lower() not in ("off", ""):
        normalized_hybrid = hybrid.strip().lower()
        if normalized_hybrid not in _ALLOWED_ODL_HYBRID_BACKENDS:
            raise RuntimeError(f"不支持的 OpenDataLoader hybrid 后端: {hybrid}")
        kwargs["hybrid"] = normalized_hybrid
        hybrid_url = _resolve_hybrid_url(overrides)
        if hybrid_url:
            kwargs["hybrid_url"] = _validate_and_pin_hybrid_url(hybrid_url)
        hybrid_mode = _override_str(overrides, "odl_hybrid_mode", CONFIG.odl_hybrid_mode)
        if hybrid_mode:
            normalized_mode = hybrid_mode.strip().lower()
            if normalized_mode not in _ALLOWED_ODL_HYBRID_MODES:
                raise RuntimeError(f"不支持的 OpenDataLoader hybrid 模式: {hybrid_mode}")
            kwargs["hybrid_mode"] = normalized_mode
        if _override_bool(overrides, "odl_hybrid_fallback", CONFIG.odl_hybrid_fallback):
            kwargs["hybrid_fallback"] = True

    opendataloader_pdf.convert(**kwargs)


class OpenDataLoaderParser(BaseParser):
    """Parse PDFs with OpenDataLoader (layout-aware markdown + external images)."""

    def __init__(self, *args: Any, **kwargs: Any):
        self._engine_overrides: Dict[str, Any] = {
            k: v
            for k, v in kwargs.items()
            if k.startswith("odl_") or k in ("mineru_endpoint", "mineru_api_key")
        }
        super().__init__(*args, **kwargs)

    def _prepare_conversion(
        self, content: bytes, *, stage_for_stream: bool
    ) -> Optional[
        Tuple[
            Optional[tempfile.TemporaryDirectory],
            str,
            List[Tuple[str, str]],
            Dict[str, str],
            Dict[str, Any],
        ]
    ]:
        ok, msg = opendataloader_available(self._engine_overrides)
        if not ok:
            raise RuntimeError(msg)

        # The temp copy lives in its own directory, so it does not need the upload's
        # name. Long titles (CJK names are 3 bytes per character) would exceed the
        # 255-byte filename limit and fail with "File name too long" (errno 36).
        safe_name = "document.pdf"
        pdf_stem = "document"

        max_workers = CONFIG.odl_max_workers
        # Hold the worker slot until the raw ODL work directory (which may hold
        # tens of thousands of discarded images on a bounded /tmp tmpfs) has
        # been filtered, staged, and deleted.
        with parser_worker_limit("opendataloader", max_workers):
            with tempfile.TemporaryDirectory(prefix="weknora-odl-") as work_dir:
                pdf_path = os.path.join(work_dir, safe_name)
                with open(pdf_path, "wb") as f:
                    f.write(content)
                image_dir = os.path.join(work_dir, "images")
                os.makedirs(image_dir, exist_ok=True)

                _run_convert(
                    pdf_path,
                    work_dir,
                    image_dir,
                    overrides=self._engine_overrides,
                )
                try:
                    os.unlink(pdf_path)
                except OSError:
                    pass

                md_path = _find_markdown_file(work_dir, pdf_stem)
                with open(md_path, encoding="utf-8", errors="replace") as f:
                    text = f.read()

                ref_paths = _list_image_refs(work_dir)
                text, referenced, ref_counts = _referenced_image_refs(text, ref_paths)
                kept_entries, dup_aliases, dropped_refs, img_stats = (
                    _plan_referenced_images(
                        referenced,
                        ref_paths,
                        ref_counts,
                        max_images=CONFIG.odl_max_images,
                        max_image_bytes=CONFIG.odl_max_image_mb << 20,
                        max_total_bytes=CONFIG.odl_max_total_image_mb << 20,
                        repeat_threshold=CONFIG.odl_repeat_image_threshold,
                    )
                )
                text = _apply_image_decisions(text, dup_aliases, dropped_refs)

                if len(text.strip()) < _MIN_CHARS_PER_PAGE:
                    logger.info(
                        "OpenDataLoaderParser: %s yielded little text; "
                        "falling back to builtin scanned renderer",
                        self.file_name,
                    )
                    return None

                max_chars = CONFIG.odl_max_content_chars
                if max_chars > 0 and len(text) > max_chars:
                    orig_len = len(text)
                    text = _truncate_markdown_cleanly(text, max_chars)
                    before_prune = len(kept_entries)
                    kept_entries = _prune_kept_images(text, kept_entries)
                    pruned = before_prune - len(kept_entries)
                    img_stats["kept"] = len(kept_entries)
                    img_stats["skipped_truncated"] = pruned
                    logger.warning(
                        "OpenDataLoaderParser: %s content truncated from %d to %d "
                        "chars (DOCREADER_ODL_MAX_CONTENT_CHARS=%d, pruned_images=%d)",
                        self.file_name,
                        orig_len,
                        len(text),
                        max_chars,
                        pruned,
                    )

                logger.info(
                    "OpenDataLoaderParser: %s -> content_len=%d images=%d "
                    "(referenced=%d kept=%d deduped=%d small=%d repeat=%d "
                    "oversize=%d cap=%d truncated=%d)",
                    self.file_name,
                    len(text),
                    len(kept_entries),
                    img_stats["referenced"],
                    img_stats["kept"],
                    img_stats["deduped"],
                    img_stats["skipped_small"],
                    img_stats["skipped_repeat"],
                    img_stats["skipped_oversize"],
                    img_stats["skipped_cap"],
                    img_stats["skipped_truncated"],
                )
                metadata = {
                    "parser_engine": "opendataloader",
                    "odl_hybrid": _resolve_hybrid(self._engine_overrides) or "off",
                }

                if not stage_for_stream:
                    return None, text, [], _load_kept_images_base64(kept_entries), metadata

                if not kept_entries:
                    return None, text, [], {}, metadata

                # Move only the kept images into a compact stream directory so
                # work_dir (and all discarded/unreferenced files) is deleted
                # before returning or releasing the worker slot.
                stream_dir = tempfile.TemporaryDirectory(prefix="weknora-odl-stream-")
                try:
                    staged: List[Tuple[str, str]] = []
                    for idx, (ref, src_path) in enumerate(kept_entries):
                        dst_name = f"{idx}_{os.path.basename(src_path)}"
                        dst_path = os.path.join(stream_dir.name, dst_name)
                        os.replace(src_path, dst_path)
                        staged.append((ref, dst_path))
                    return stream_dir, text, staged, {}, metadata
                except BaseException:
                    stream_dir.cleanup()
                    raise

    def parse_stream(self, content: bytes) -> ParsedDocumentStream:
        """Parse PDF and lazily stream kept images from disk to bound memory."""
        prepared = self._prepare_conversion(content, stage_for_stream=True)
        if prepared is None:
            from docreader.parser.pdf_parser import PDFScannedParser

            return PDFScannedParser(
                file_name=self.file_name,
                file_type=self.file_type,
                max_pages=CONFIG.odl_max_images,
            ).parse_stream(content)

        stream_dir, text, staged_entries, _, metadata = prepared
        try:
            document = Document(content=text, images={}, metadata=metadata)
            if stream_dir is None or not staged_entries:
                if stream_dir is not None:
                    stream_dir.cleanup()
                return ParsedDocumentStream(document=document, image_count=0)

            return ParsedDocumentStream(
                document=document,
                image_count=len(staged_entries),
                images=_iter_kept_images(staged_entries),
                _cleanup=stream_dir.cleanup,
            )
        except BaseException:
            if stream_dir is not None:
                stream_dir.cleanup()
            raise

    def parse_into_text(self, content: bytes) -> Document:
        prepared = self._prepare_conversion(content, stage_for_stream=False)
        if prepared is None:
            from docreader.parser.pdf_parser import PDFScannedParser

            return PDFScannedParser(
                file_name=self.file_name,
                file_type=self.file_type,
                max_pages=CONFIG.odl_max_images,
            ).parse_into_text(content)

        _, text, _, images, metadata = prepared
        return Document(
            content=text,
            images=images,
            metadata=metadata,
        )
