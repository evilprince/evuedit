"""Schema-aware, page-preserving structured extraction over inference jobs."""

from __future__ import annotations

import hashlib
import io
import json
import os
from pathlib import Path
import re
from typing import Any, Callable, Dict, List, Mapping, Optional, Sequence, Union
import uuid
import zipfile


JsonObject = Dict[str, Any]
PageInput = Union[str, Mapping[str, Any]]
ProgressCallback = Callable[[JsonObject], None]


class _ChunkJSONError(ValueError):
    """A chunk response was truncated or malformed JSON and can be retried smaller."""

DEFAULT_PROMPT_CHAR_LIMIT = 32_000
DEFAULT_CHUNK_CHAR_TARGET = 18_000
DEFAULT_OVERLAP_CHARS = 500
DEFAULT_MAX_OUTPUT_TOKENS = 8_000
MAX_OUTPUT_TOKENS = 8_192
DEFAULT_POLL_REQUEST_TIMEOUT = 630.0
MAX_ADAPTIVE_SPLIT_DEPTH = 7
MIN_ADAPTIVE_SPLIT_CHARS = 500


def extract_structured_pages(
    client: Any,
    pages: Sequence[PageInput],
    schema: Mapping[str, Any],
    *,
    max_tokens: int = DEFAULT_MAX_OUTPUT_TOKENS,
    chunk_char_target: int = DEFAULT_CHUNK_CHAR_TARGET,
    overlap_chars: int = DEFAULT_OVERLAP_CHARS,
    prompt_char_limit: int = DEFAULT_PROMPT_CHAR_LIMIT,
    job_timeout: float = 900.0,
    poll_request_timeout: float = DEFAULT_POLL_REQUEST_TIMEOUT,
    poll_interval: float = 1.0,
    checkpoint_dir: Optional[Union[str, os.PathLike]] = None,
    on_progress: Optional[ProgressCallback] = None,
) -> JsonObject:
    """Extract structured data from page text using the full schema per chunk.

    ``pages`` accepts strings (numbered from one) or mappings with ``page`` and
    ``text`` keys. PDF parsing and OCR are intentionally left to the caller.
    Each inference request contains the complete schema and a bounded set of
    page text. The result merges chunk data and retains evidence and conflicts.
    """
    if not isinstance(schema, Mapping) or schema.get("type", "object") != "object":
        raise TypeError("schema must be a JSON Schema object")
    if isinstance(max_tokens, bool) or not isinstance(max_tokens, int) or not 1 <= max_tokens <= MAX_OUTPUT_TOKENS:
        raise ValueError("max_tokens must be between 1 and 8192")
    if chunk_char_target < 1 or overlap_chars < 0 or overlap_chars >= chunk_char_target:
        raise ValueError("chunk_char_target must be positive and overlap_chars smaller than the target")
    if prompt_char_limit < 1 or job_timeout <= 0 or poll_request_timeout <= 0 or poll_interval < 0:
        raise ValueError("prompt_char_limit, job_timeout, and poll_request_timeout must be positive; poll_interval cannot be negative")

    normalized_pages = _normalize_pages(pages)
    schema_text = json.dumps(schema, ensure_ascii=False, separators=(",", ":"))
    prefix = _prompt_prefix(schema_text)
    suffix = "\n\nExtract only facts supported by this chunk. Omit unsupported fields rather than returning null."
    text_budget = prompt_char_limit - len(prefix) - len(suffix) - 64
    if text_budget < 1:
        raise ValueError("schema and extraction instructions exceed the server prompt character limit")
    text_budget = min(text_budget, chunk_char_target)
    chunks = _make_chunks(normalized_pages, text_budget, overlap_chars)
    if not chunks:
        raise ValueError("pages contain no extractable text")

    checkpoint_path = _prepare_checkpoint_dir(checkpoint_dir) if checkpoint_dir is not None else None
    run_id = uuid.uuid4().hex[:12]
    merged: JsonObject = {}
    evidence: List[JsonObject] = []
    conflicts: List[JsonObject] = []
    warnings: List[str] = []
    completed: List[JsonObject] = []
    evidence_by_path: Dict[str, List[JsonObject]] = {}
    total = len(chunks)

    for index, chunk in enumerate(chunks, start=1):
        chunk_text = chunk["text"]
        prompt = _chunk_prompt(prefix, suffix, chunk)
        if len(prompt) > prompt_char_limit:
            raise ValueError("generated chunk exceeds prompt_char_limit; lower chunk_char_target")
        digest = hashlib.sha256((schema_text + "\0" + prompt).encode("utf-8")).hexdigest()
        checkpoint_file = checkpoint_path / "chunk-{:04d}-{}.json".format(index, digest) if checkpoint_path else None
        parsed = _read_checkpoint(checkpoint_file) if checkpoint_file else None
        job_ids: List[str] = []

        if parsed is None:
            _notify(on_progress, {"phase": "chunk_started", "chunk": index, "total": total,
                                  "pageStart": chunk["pageStart"], "pageEnd": chunk["pageEnd"]})
            parsed, job_ids = _run_chunk_with_recovery(
                client, chunk, index, prefix, suffix, run_id,
                max_tokens=max_tokens, job_timeout=job_timeout,
                poll_request_timeout=poll_request_timeout,
                poll_interval=poll_interval, on_progress=on_progress,
                checkpoint_path=checkpoint_path,
            )
            if checkpoint_file:
                _write_checkpoint(checkpoint_file, parsed)
        else:
            _notify(on_progress, {"phase": "chunk_reused", "chunk": index, "total": total,
                                  "pageStart": chunk["pageStart"], "pageEnd": chunk["pageEnd"]})

        chunk_evidence = parsed.get("evidence", [])
        warnings.extend(parsed.get("warnings", []))
        conflicts.extend(parsed.get("conflicts", []))
        for item in chunk_evidence:
            key = _evidence_key(item)
            if key not in {_evidence_key(existing) for existing in evidence}:
                evidence.append(item)
            path = item.get("path")
            if isinstance(path, str):
                evidence_by_path.setdefault(path, []).append(item)
        _merge_values(merged, parsed["data"], "", conflicts, evidence_by_path, index)
        job_info = ({"jobId": job_ids[0]} if len(job_ids) == 1 else
                    {"jobIds": job_ids} if job_ids else {"cached": True})
        completed.append({
            "chunk": index,
            "pageStart": chunk["pageStart"],
            "pageEnd": chunk["pageEnd"],
            **job_info,
        })
        _notify(on_progress, {"phase": "chunk_completed", "chunk": index, "total": total,
                              "pageStart": chunk["pageStart"], "pageEnd": chunk["pageEnd"],
                              **job_info})

    missing_required = _missing_required_paths(schema, merged)
    return {
        "data": merged,
        "evidence": evidence,
        "conflicts": conflicts,
        "missingRequired": missing_required,
        "needsReview": bool(conflicts or warnings or missing_required),
        "warnings": warnings,
        "chunks": completed,
        "schemaHash": hashlib.sha256(schema_text.encode("utf-8")).hexdigest(),
    }


def _chunk_prompt(prefix: str, suffix: str, chunk: Mapping[str, Any]) -> str:
    return "{}\n\nDocument pages {}-{} (source page labels are retained):\n{}{}".format(
        prefix, chunk["pageStart"], chunk["pageEnd"], chunk["text"], suffix
    )


def _run_chunk_with_recovery(
    client: Any,
    chunk: Mapping[str, Any],
    chunk_number: int,
    prefix: str,
    suffix: str,
    run_id: str,
    *,
    max_tokens: int,
    job_timeout: float,
    poll_request_timeout: float,
    poll_interval: float,
    on_progress: Optional[ProgressCallback],
    checkpoint_path: Optional[Path] = None,
    prompt_char_limit: int = DEFAULT_PROMPT_CHAR_LIMIT,
    depth: int = 0,
    branch: str = "",
) -> tuple[JsonObject, List[str]]:
    prompt = _chunk_prompt(prefix, suffix, chunk)
    if len(prompt) > prompt_char_limit:
        raise ValueError("retry chunk exceeds prompt_char_limit")
    retry_checkpoint = None
    if checkpoint_path is not None:
        digest = hashlib.sha256(prompt.encode("utf-8")).hexdigest()
        retry_checkpoint = checkpoint_path / "retry-chunk-{}-{}.json".format(chunk_number, digest)
        cached = _read_checkpoint(retry_checkpoint)
        if cached is not None:
            return cached, []
    suffix_name = "-" + branch if branch else ""
    output_name = "document-{}-chunk-{:04d}{}.txt".format(run_id, chunk_number, suffix_name)
    job = client.submit_job("evuinference", options={
        "capability": "generate_text",
        "prompt": prompt,
        "max_tokens": max_tokens,
        "output": output_name,
    })
    try:
        wait_options = {"poll_interval": poll_interval, "timeout": job_timeout}
        if getattr(job, "client", None) is not None:
            wait_options["request_timeout"] = poll_request_timeout
        snapshot = job.wait(**wait_options)
    except TimeoutError:
        try:
            job.cancel()
        except Exception:
            pass
        raise
    if snapshot.get("state") != "succeeded":
        raise RuntimeError("document extraction chunk {} failed (job {}): {}".format(
            chunk_number, job.id, snapshot.get("error") or snapshot.get("state", "unknown error")
        ))
    try:
        if hasattr(job, "get_response"):
            job_response = job.get_response()
            raw_data = job_response.get("rawData") if isinstance(job_response, Mapping) else None
            response_text = raw_data if isinstance(raw_data, str) else json.dumps(raw_data, ensure_ascii=False)
        else:
            response_text = _read_text_result(job.download_result(), output_name, job.id)
        parsed = _parse_chunk_response(
            response_text, chunk_number, chunk["pageStart"], chunk["pageEnd"]
        )
        if retry_checkpoint is not None:
            _write_checkpoint(retry_checkpoint, parsed)
        return parsed, [job.id]
    except _ChunkJSONError as error:
        smaller = _split_chunk(chunk)
        if depth >= MAX_ADAPTIVE_SPLIT_DEPTH or smaller is None:
            raise ValueError(
                "chunk {} remained invalid JSON after {} adaptive split retries: {}".format(
                    chunk_number, depth, error
                )
            ) from error
        _notify(on_progress, {
            "phase": "chunk_split_retry", "chunk": chunk_number, "depth": depth + 1,
            "pageStart": chunk["pageStart"], "pageEnd": chunk["pageEnd"],
            "reason": "model response was not complete JSON",
        })
        left, right = smaller
        left_result, left_jobs = _run_chunk_with_recovery(
            client, left, chunk_number, prefix, suffix, run_id,
            max_tokens=max_tokens, job_timeout=job_timeout,
            poll_request_timeout=poll_request_timeout, poll_interval=poll_interval,
            on_progress=on_progress, checkpoint_path=checkpoint_path,
            prompt_char_limit=prompt_char_limit,
            depth=depth + 1, branch=branch + "a",
        )
        right_result, right_jobs = _run_chunk_with_recovery(
            client, right, chunk_number, prefix, suffix, run_id,
            max_tokens=max_tokens, job_timeout=job_timeout,
            poll_request_timeout=poll_request_timeout, poll_interval=poll_interval,
            on_progress=on_progress, checkpoint_path=checkpoint_path,
            prompt_char_limit=prompt_char_limit,
            depth=depth + 1, branch=branch + "b",
        )
        combined = _combine_chunk_results([left_result, right_result], chunk_number)
        if retry_checkpoint is not None:
            _write_checkpoint(retry_checkpoint, combined)
        return combined, left_jobs + right_jobs


def _split_chunk(chunk: Mapping[str, Any]) -> Optional[tuple[JsonObject, JsonObject]]:
    text = chunk["text"]
    if len(text) < MIN_ADAPTIVE_SPLIT_CHARS:
        return None
    midpoint = len(text) // 2
    low = len(text) // 4
    high = (len(text) * 3) // 4
    page_boundaries = [
        boundary for boundary in (
            text.rfind("\n\nPage ", low, midpoint),
            text.find("\n\nPage ", midpoint, high),
        ) if boundary > low
    ]
    if page_boundaries:
        cut = min(page_boundaries, key=lambda boundary: abs(boundary - midpoint))
    else:
        cut = text.rfind(" ", low, midpoint)
        if cut <= low:
            cut = midpoint
    left_text, right_text = text[:cut].strip(), text[cut:].strip()
    if not left_text or not right_text:
        return None
    common = {"pageStart": chunk["pageStart"], "pageEnd": chunk["pageEnd"]}
    return ({**common, "text": left_text}, {**common, "text": right_text})


def _combine_chunk_results(parts: Sequence[Mapping[str, Any]], chunk_number: int) -> JsonObject:
    evidence = []
    warnings = []
    conflicts = []
    evidence_by_path: Dict[str, List[JsonObject]] = {}
    for part in parts:
        warnings.extend(part.get("warnings", []))
        for item in part.get("evidence", []):
            evidence.append(item)
            evidence_by_path.setdefault(item["path"], []).append(item)
    data: JsonObject = {}
    for part in parts:
        conflicts.extend(part.get("conflicts", []))
        _merge_values(data, part["data"], "", conflicts, evidence_by_path, chunk_number)
    return {"data": data, "evidence": evidence, "warnings": warnings, "conflicts": conflicts}


def _missing_required_paths(schema: Mapping[str, Any], value: Any, path: str = "") -> List[str]:
    missing = []
    if isinstance(value, Mapping):
        properties = schema.get("properties", {})
        if isinstance(properties, Mapping):
            required = schema.get("required", [])
            if isinstance(required, list):
                for key in required:
                    if isinstance(key, str) and key not in value:
                        missing.append(path + "/" + key.replace("~", "~0").replace("/", "~1"))
            for key, child_schema in properties.items():
                if key in value and isinstance(child_schema, Mapping):
                    child_path = path + "/" + str(key).replace("~", "~0").replace("/", "~1")
                    missing.extend(_missing_required_paths(child_schema, value[key], child_path))
    elif isinstance(value, list) and isinstance(schema.get("items"), Mapping):
        for index, item in enumerate(value):
            missing.extend(_missing_required_paths(schema["items"], item, path + "/" + str(index)))
    return missing


def _normalize_pages(pages: Sequence[PageInput]) -> List[JsonObject]:
    if not isinstance(pages, Sequence) or isinstance(pages, (str, bytes, bytearray)):
        raise TypeError("pages must be a sequence of page strings or page mappings")
    result = []
    seen = set()
    for index, item in enumerate(pages, start=1):
        if isinstance(item, str):
            page_number, text = index, item
        elif isinstance(item, Mapping):
            page_number = item.get("page", index)
            text = item.get("text")
        else:
            raise TypeError("each page must be a string or a mapping with page and text")
        if isinstance(page_number, bool) or not isinstance(page_number, int) or page_number < 1:
            raise TypeError("page numbers must be positive integers")
        if page_number in seen:
            raise ValueError("page numbers must be unique")
        if not isinstance(text, str):
            raise TypeError("page text must be a string")
        seen.add(page_number)
        if text.strip():
            result.append({"page": page_number, "text": text.strip()})
    return result


def _prompt_prefix(schema_text: str) -> str:
    return (
        "Extract facts from the supplied document pages for structured data entry.\n"
        "The complete JSON Schema is included below. Return exactly one JSON object with "
        "keys `data` and `evidence`. `data` may be a partial object: include only values "
        "supported by this chunk and omit unknown fields instead of filling them with null. "
        "Do not repeat the schema or invent missing values. Keep arrays limited to items "
        "supported by these pages. `evidence` must contain concise objects with `path` "
        "(JSON Pointer into data), `page` (integer page number), and `quote` (short exact "
        "supporting text); cite returned values only. Return JSON only, without markdown fences.\n\n"
        "Complete extraction schema:\n" + schema_text
    )


def _make_chunks(pages: Sequence[Mapping[str, Any]], text_budget: int,
                 overlap_chars: int) -> List[JsonObject]:
    parts: List[JsonObject] = []
    for page in pages:
        header = "Page {}:\n".format(page["page"])
        part_budget = max(1, text_budget - len(header) - 40)
        text = page["text"]
        start = 0
        part_index = 1
        while start < len(text):
            end = _cut_boundary(text, start, min(len(text), start + part_budget))
            if end <= start:
                end = min(len(text), start + part_budget)
            segment = text[start:end].strip()
            if segment:
                label = header if part_index == 1 else "Page {} (continued, part {}):\n".format(page["page"], part_index)
                parts.append({"page": page["page"], "text": label + segment})
            if end >= len(text):
                break
            start = max(start + 1, end - overlap_chars)
            part_index += 1

    chunks: List[JsonObject] = []
    current: List[JsonObject] = []
    current_len = 0
    for part in parts:
        part_len = len(part["text"]) + 2
        if current and current_len + part_len > text_budget:
            chunks.append(_chunk_record(current))
            current = []
            current_len = 0
        if part_len > text_budget:
            raise ValueError("page text segment exceeds available prompt space")
        current.append(part)
        current_len += part_len
    if current:
        chunks.append(_chunk_record(current))
    return chunks


def _cut_boundary(text: str, start: int, proposed_end: int) -> int:
    if proposed_end >= len(text):
        return len(text)
    floor = start + max(1, (proposed_end - start) // 2)
    for separator in ("\n", " "):
        boundary = text.rfind(separator, floor, proposed_end)
        if boundary > start:
            return boundary
    return proposed_end


def _chunk_record(parts: Sequence[Mapping[str, Any]]) -> JsonObject:
    return {
        "pageStart": min(part["page"] for part in parts),
        "pageEnd": max(part["page"] for part in parts),
        "text": "\n\n".join(part["text"] for part in parts),
    }


def _read_text_result(archive_bytes: bytes, expected_name: str, job_id: Optional[str] = None) -> str:
    try:
        with zipfile.ZipFile(io.BytesIO(archive_bytes)) as archive:
            files = [name for name in archive.namelist() if not name.endswith("/")]
            matches = [name for name in files if Path(name).name == expected_name]
            if len(matches) == 1:
                result_name = matches[0]
            elif len(matches) > 1:
                raise ValueError("result archive contains multiple entries named {!r}: {}".format(
                    expected_name, ", ".join(matches)
                ))
            else:
                text_files = [name for name in files if Path(name).suffix.lower() == ".txt"]
                if len(text_files) == 1:
                    result_name = text_files[0]
                else:
                    job_label = " for job {}".format(job_id) if job_id else ""
                    actual = ", ".join(files) if files else "<empty archive>"
                    raise ValueError(
                        "result archive{} has no {!r} entry and {} .txt entries; contains: {}".format(
                            job_label, expected_name, len(text_files), actual
                        )
                    )
            return archive.read(result_name).decode("utf-8")
    except (zipfile.BadZipFile, UnicodeDecodeError) as error:
        raise ValueError("could not read generated extraction result") from error


def _parse_chunk_response(text: str, chunk_number: int,
                          page_start: Optional[int] = None,
                          page_end: Optional[int] = None) -> JsonObject:
    value = text.strip()
    if value.startswith("```"):
        value = re.sub(r"^```(?:json)?\s*|\s*```$", "", value, flags=re.IGNORECASE)
    try:
        result = json.loads(value)
    except json.JSONDecodeError as error:
        raise _ChunkJSONError("chunk {} returned invalid JSON: {}".format(chunk_number, error)) from error
    if not isinstance(result, dict) or not isinstance(result.get("data"), dict):
        raise ValueError("chunk {} must return an object with object-valued data".format(chunk_number))
    evidence = result.get("evidence", [])
    clean_evidence = []
    warnings = []
    if not isinstance(evidence, list):
        warnings.append("chunk {} returned malformed evidence; the evidence array was omitted".format(chunk_number))
        evidence = []
    elif "evidence" not in result:
        warnings.append("chunk {} omitted the evidence array".format(chunk_number))
    for item in evidence:
        if not isinstance(item, dict):
            warnings.append("chunk {} returned a non-object evidence item; omitted".format(chunk_number))
            continue
        page = _normalize_evidence_page(item.get("page"))
        if not isinstance(item.get("path"), str) or not isinstance(item.get("quote"), str) or page is None:
            warnings.append("chunk {} returned malformed evidence; item omitted".format(chunk_number))
            continue
        if page_start is not None and page_end is not None and not page_start <= page <= page_end:
            warnings.append("chunk {} returned evidence for page {} outside its page range {}-{}; item omitted".format(
                chunk_number, page, page_start, page_end
            ))
            continue
        clean_evidence.append({"path": item["path"], "page": page, "quote": item["quote"]})
    return {"data": result["data"], "evidence": clean_evidence, "warnings": warnings}


def _normalize_evidence_page(value: Any) -> Optional[int]:
    if isinstance(value, bool):
        return None
    if isinstance(value, int) and value > 0:
        return value
    if isinstance(value, float) and value.is_integer() and value > 0:
        return int(value)
    if isinstance(value, str):
        match = re.fullmatch(r"(?:page\s*)?([1-9][0-9]*)", value.strip(), flags=re.IGNORECASE)
        if match:
            return int(match.group(1))
    return None


def _merge_values(target: JsonObject, incoming: Mapping[str, Any], path: str,
                  conflicts: List[JsonObject], evidence_by_path: Mapping[str, List[JsonObject]],
                  chunk_number: int) -> None:
    for key, value in incoming.items():
        child_path = path + "/" + str(key).replace("~", "~0").replace("/", "~1")
        if value is None:
            target.setdefault(key, None)
            continue
        if key not in target or target[key] is None:
            target[key] = value
            continue
        existing = target[key]
        if isinstance(existing, dict) and isinstance(value, Mapping):
            _merge_values(existing, value, child_path, conflicts, evidence_by_path, chunk_number)
        elif isinstance(existing, list) and isinstance(value, list):
            for item in value:
                if item not in existing:
                    existing.append(item)
        elif existing != value:
            conflicts.append({
                "path": child_path,
                "existingValue": existing,
                "newValue": value,
                "chunk": chunk_number,
                "evidence": evidence_by_path.get(child_path, []),
            })


def _evidence_key(item: Mapping[str, Any]) -> str:
    return json.dumps(item, ensure_ascii=False, sort_keys=True, separators=(",", ":"))


def _prepare_checkpoint_dir(value: Union[str, os.PathLike]) -> Path:
    path = Path(value)
    path.mkdir(parents=True, exist_ok=True, mode=0o700)
    try:
        path.chmod(0o700)
    except OSError:
        pass
    return path


def _read_checkpoint(path: Optional[Path]) -> Optional[JsonObject]:
    if path is None or not path.is_file():
        return None
    try:
        result = json.loads(path.read_text(encoding="utf-8"))
        if isinstance(result, dict) and isinstance(result.get("data"), dict) and isinstance(result.get("evidence", []), list):
            return result
    except (OSError, json.JSONDecodeError):
        pass
    return None


def _write_checkpoint(path: Path, result: JsonObject) -> None:
    temporary = path.with_suffix(path.suffix + ".tmp")
    temporary.write_text(json.dumps(result, ensure_ascii=False), encoding="utf-8")
    temporary.chmod(0o600)
    temporary.replace(path)


def _notify(callback: Optional[ProgressCallback], event: JsonObject) -> None:
    if callback is not None:
        callback(event)
