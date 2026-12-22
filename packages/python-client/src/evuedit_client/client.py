"""Synchronous Evuedit HTTP and WebSocket client."""

from __future__ import annotations

from contextlib import ExitStack
import json
import os
from pathlib import Path
import time
from typing import Any, Dict, Iterator, List, Mapping, Optional, Sequence, Union
from urllib.parse import quote, urlencode, urlsplit, urlunsplit
import uuid

import requests
import websocket

from .document_extraction import PageInput, ProgressCallback, extract_structured_pages as _extract_structured_pages


JsonObject = Dict[str, Any]
FileValue = Union[str, os.PathLike, bytes, bytearray, Mapping[str, Any], Sequence[Any]]
_TERMINAL_STATES = {"succeeded", "failed", "canceled"}
_WORKFLOW_AGENTS = {
    "evubgrm": "image",
    "evufilters": "image",
    "evuthumb": "image",
    "evumotion": "video",
    "preset": "video",
}


class EvueditAPIError(RuntimeError):
    """An HTTP or WebSocket API error returned by Evuedit."""

    def __init__(self, message: str, status: Optional[int] = None,
                 code: Optional[str] = None, body: Optional[JsonObject] = None):
        super().__init__(message)
        self.status = status
        self.code = code
        self.body = body


def _base_url(value: str) -> str:
    if not isinstance(value, str) or not value.strip():
        raise TypeError("base_url is required")
    return value.rstrip("/")


def _websocket_url(base_url: str, path: str, query: Optional[Mapping[str, Any]] = None) -> str:
    parts = urlsplit(base_url)
    scheme = "wss" if parts.scheme == "https" else "ws"
    encoded_query = urlencode(query or {})
    return urlunsplit((scheme, parts.netloc, path, encoded_query, ""))


def _api_error(response: requests.Response) -> EvueditAPIError:
    try:
        body = response.json()
    except ValueError:
        body = {"message": response.text}
    detail = body.get("error", {}) if isinstance(body, dict) else {}
    if isinstance(detail, str):
        message = detail
        code = None
    else:
        fallback = body.get("message") if isinstance(body, dict) else None
        message = (detail.get("message") if isinstance(detail, dict) else None) or fallback or response.reason
        code = detail.get("code") if isinstance(detail, dict) else None
    return EvueditAPIError(message, response.status_code, code, body)


def _ws_error(error: BaseException) -> EvueditAPIError:
    status = getattr(error, "status_code", None)
    response = getattr(error, "resp", None)
    body: Optional[JsonObject] = None
    message = str(error)
    code = None
    if response is not None:
        try:
            raw = response.read()
            body = json.loads(raw.decode("utf-8")) if raw else {}
            detail = body.get("error", {})
            if isinstance(detail, dict):
                message = detail.get("message") or body.get("message") or message
                code = detail.get("code")
            elif isinstance(detail, str):
                message = detail or message
        except (ValueError, AttributeError):
            pass
    return EvueditAPIError(message, status, code, body)


class EvueditClient:
    """Client for authenticated Evuedit jobs, planning, and tool suggestions.

    Args:
        base_url: Server URL, for example ``http://127.0.0.1:8080``.
        token: Regular client token. Use this for normal job and planner calls.
        admin_token: Admin token for token management and usage statistics.
        timeout: Default HTTP timeout in seconds.
        session: Optional ``requests.Session`` for connection reuse/customization.
    """

    def __init__(self, base_url: str, token: Optional[str] = None,
                 admin_token: Optional[str] = None, timeout: float = 30.0,
                 session: Optional[requests.Session] = None):
        self.base_url = _base_url(base_url)
        if not token and not admin_token:
            raise TypeError("token or admin_token is required")
        self.token = token or admin_token
        self.admin_token = admin_token
        self.timeout = timeout
        self.session = session or requests.Session()

    def close(self) -> None:
        self.session.close()

    def __enter__(self) -> "EvueditClient":
        return self

    def __exit__(self, *_: Any) -> None:
        self.close()

    def _request(self, path: str, method: str = "GET", *,
                 auth_token: Optional[str] = None, timeout: Optional[float] = None,
                 **kwargs: Any) -> requests.Response:
        headers = dict(kwargs.pop("headers", {}) or {})
        headers["Authorization"] = "Bearer " + (auth_token or self.token or "")
        response = self.session.request(
            method,
            self.base_url + path,
            headers=headers,
            timeout=self.timeout if timeout is None else timeout,
            **kwargs,
        )
        if not response.ok:
            raise _api_error(response)
        return response

    def health(self) -> JsonObject:
        return self._request("/v1/health").json()

    def capabilities(self) -> JsonObject:
        return self._request("/v1/capabilities").json()

    def stats(self) -> JsonObject:
        self._require_admin("read server usage stats")
        return self._request("/v1/stats", auth_token=self.admin_token).json()

    def token_stats(self, token_id: str) -> JsonObject:
        self._require_admin("read client usage stats")
        if not token_id:
            raise TypeError("token_id is required")
        return self._request(
            "/v1/admin/tokens/{}/stats".format(quote(token_id, safe="")),
            auth_token=self.admin_token,
        ).json()

    def create_token(self, name: str, *, expires_in: Optional[int] = None,
                     expires_at: Optional[str] = None,
                     inference_daily_limit: Optional[int] = None) -> JsonObject:
        self._require_admin("create client tokens")
        if expires_in is not None and expires_at is not None:
            raise TypeError("provide expires_in or expires_at, not both")
        if expires_in is None and expires_at is None:
            raise TypeError("expires_in or expires_at is required")
        body: JsonObject = {"name": name}
        if inference_daily_limit is not None:
            self._validate_inference_limit(inference_daily_limit)
            body["inferenceDailyLimit"] = inference_daily_limit
        if expires_in is not None:
            body["expiresIn"] = expires_in
        if expires_at is not None:
            body["expiresAt"] = expires_at
        return self._request("/v1/admin/tokens", "POST", auth_token=self.admin_token, json=body).json()

    def list_tokens(self) -> JsonObject:
        self._require_admin("list client tokens")
        return self._request("/v1/admin/tokens", auth_token=self.admin_token).json()

    def revoke_token(self, token_id: str) -> JsonObject:
        self._require_admin("revoke client tokens")
        if not token_id:
            raise TypeError("token_id is required")
        return self._request(
            "/v1/admin/tokens/{}".format(quote(token_id, safe="")),
            "DELETE",
            auth_token=self.admin_token,
        ).json()

    def set_token_inference_limit(self, token_id: str, inference_daily_limit: int) -> JsonObject:
        self._require_admin("update client token limits")
        if not token_id:
            raise TypeError("token_id is required")
        self._validate_inference_limit(inference_daily_limit)
        return self._request(
            "/v1/admin/tokens/{}".format(quote(token_id, safe="")),
            "PATCH",
            auth_token=self.admin_token,
            json={"inferenceDailyLimit": inference_daily_limit},
        ).json()

    @staticmethod
    def _validate_inference_limit(value: int) -> None:
        if isinstance(value, bool) or not isinstance(value, int) or not 100 <= value <= 1_000_000:
            raise TypeError("inference_daily_limit must be an integer from 100 to 1000000")

    def _require_admin(self, operation: str) -> None:
        if not self.admin_token:
            raise TypeError("admin_token is required to {}".format(operation))

    def plan(self, query: str, *, session: Optional[str] = None,
             modules: Optional[str] = None, agent: Optional[str] = None,
             agents: Optional[Union[str, Sequence[str]]] = None,
             model: Optional[str] = None, user_token: Optional[str] = None,
             timeout: float = 300.0) -> JsonObject:
        if not isinstance(query, str) or not query.strip():
            raise TypeError("query is required")
        if user_token is not None:
            if not isinstance(user_token, str) or not user_token.strip():
                raise TypeError("user_token must be a non-empty string when provided")
            if len(user_token) > 256:
                raise TypeError("user_token is invalid")
            if not self.admin_token or self.token != self.admin_token:
                raise TypeError("user_token delegation requires a client configured with admin_token")
        if session is not None and (not isinstance(session, str) or not session.strip()):
            raise TypeError("session must be a non-empty string when provided")
        supported_agents = {"image", "video", "inference", "damage", "meta", "linkedin", "tiktok", "msads"}
        if agent is not None and agent not in supported_agents:
            raise TypeError("agent must be image, video, inference, damage, meta, linkedin, tiktok, or msads")
        if agent is not None and agents is not None:
            raise TypeError("provide either agent or agents, not both")
        agent_list: Optional[List[str]] = None
        if isinstance(agents, str):
            agent_list = [item.strip() for item in agents.split(",")]
        elif agents is not None:
            agent_list = list(agents)
        if agent_list is not None and (not agent_list or any(item not in supported_agents for item in agent_list)):
            raise TypeError("agents must contain image, video, inference, damage, meta, linkedin, tiktok, and/or msads")
        request_id = str(uuid.uuid4())
        payload: JsonObject = {"type": "plan", "requestId": request_id, "query": query}
        for key, value in (("userToken", user_token), ("session", session), ("modules", modules), ("agent", agent), ("agents", agent_list), ("model", model)):
            if value is not None:
                payload[key] = value
        message = self._agent_request(payload, "plan", request_id, timeout)
        result: JsonObject = {"requestId": request_id, "output": message.get("output", "")}
        if isinstance(message.get("agents"), list):
            result["agents"] = message["agents"]
        if isinstance(message.get("steps"), list):
            result["steps"] = message["steps"]
        return result

    def extract_structured_pages(
        self,
        pages: Sequence[PageInput],
        schema: Mapping[str, Any],
        *,
        max_tokens: int = 8000,
        chunk_char_target: int = 18000,
        overlap_chars: int = 500,
        prompt_char_limit: int = 32000,
        job_timeout: float = 900.0,
        poll_request_timeout: float = 630.0,
        poll_interval: float = 1.0,
        checkpoint_dir: Optional[Union[str, os.PathLike]] = None,
        on_progress: Optional[ProgressCallback] = None,
    ) -> JsonObject:
        """Extract schema-bound data from page text using one inference job per chunk.

        The complete schema is sent with each chunk. PDF text extraction and OCR
        remain the caller's responsibility; page numbers are retained in evidence.
        """
        return _extract_structured_pages(
            self,
            pages,
            schema,
            max_tokens=max_tokens,
            chunk_char_target=chunk_char_target,
            overlap_chars=overlap_chars,
            prompt_char_limit=prompt_char_limit,
            job_timeout=job_timeout,
            poll_request_timeout=poll_request_timeout,
            poll_interval=poll_interval,
            checkpoint_dir=checkpoint_dir,
            on_progress=on_progress,
        )

    def suggest_tools(self, query: str, agent_description: str,
                      tools: Sequence[Mapping[str, Any]], *, timeout: float = 300.0) -> JsonObject:
        if not isinstance(query, str) or not query.strip():
            raise TypeError("query is required")
        if not isinstance(agent_description, str) or not agent_description.strip():
            raise TypeError("agent_description is required")
        if not isinstance(tools, Sequence) or isinstance(tools, (str, bytes)) or not 1 <= len(tools) <= 32:
            raise TypeError("tools must contain 1 to 32 function definitions")
        request_id = str(uuid.uuid4())
        payload = {
            "type": "suggest",
            "requestId": request_id,
            "query": query,
            "agentDescription": agent_description,
            "tools": list(tools),
        }
        message = self._agent_request(payload, "suggest", request_id, timeout)
        return {
            "requestId": request_id,
            "suggestions": message.get("suggestions", []),
            "output": message.get("output", ""),
        }

    def _agent_request(self, payload: JsonObject, response_prefix: str,
                       request_id: str, timeout: float) -> JsonObject:
        url = _websocket_url(self.base_url, "/v1/agent")
        connection = None
        try:
            connection = websocket.create_connection(
                url,
                header=["Authorization: Bearer {}".format(self.token)],
                timeout=timeout,
            )
            connection.send(json.dumps(payload, separators=(",", ":")))
            while True:
                raw = connection.recv()
                message = json.loads(raw)
                if message.get("requestId") and message["requestId"] != request_id:
                    continue
                if message.get("type") == response_prefix + ".error":
                    raise EvueditAPIError(message.get("error", "{} request failed".format(response_prefix)),
                                          code=response_prefix + "_error", body=message)
                if message.get("type") == response_prefix + ".result":
                    return message
        except websocket.WebSocketBadStatusException as error:
            raise _ws_error(error) from error
        except websocket.WebSocketTimeoutException as error:
            raise TimeoutError("{} request timed out".format(response_prefix)) from error
        finally:
            if connection is not None:
                connection.close()

    def submit_job(self, module: str, options: Optional[Mapping[str, Any]] = None,
                   files: Optional[Mapping[str, FileValue]] = None,
                   timeout: Optional[float] = None) -> "EvueditJob":
        if not module:
            raise TypeError("module is required")
        multipart: List[Any] = [
            ("module", (None, module)),
            ("options", (None, json.dumps(dict(options or {})))),
        ]
        with ExitStack() as stack:
            multipart.extend(_multipart_files(files or {}, stack))
            response = self._request("/v1/jobs", "POST", files=multipart,
                                     timeout=timeout or self.timeout)
        return EvueditJob(self, response.json())

    def submit_workflow(self, steps: Sequence[Mapping[str, Any]],
                        files: Mapping[str, FileValue], *,
                        timeout: Optional[float] = None) -> "EvueditJob":
        if not isinstance(steps, Sequence) or isinstance(steps, (str, bytes)) or not 2 <= len(steps) <= 5:
            raise TypeError("workflow steps must contain two to five steps")
        if "file" not in files:
            raise TypeError("workflow requires files['file'] as its initial image")
        if any(field != "file" for field in files):
            raise TypeError("workflow accepts only the initial files['file'] upload")
        clean_steps = []
        for index, step in enumerate(steps):
            if not isinstance(step, Mapping) or step.get("module") not in _WORKFLOW_AGENTS:
                raise TypeError("workflow step {} has an unsupported module".format(index + 1))
            if step.get("agent") != _WORKFLOW_AGENTS[step["module"]]:
                raise TypeError("workflow step {} agent does not match its module".format(index + 1))
            expected_input = "input" if index == 0 else "previous"
            if step.get("inputFrom") != expected_input:
                raise TypeError("workflow step {} inputFrom must be {}".format(index + 1, expected_input))
            arguments = step.get("arguments")
            if not isinstance(arguments, Mapping):
                raise TypeError("workflow step {} arguments must be an object".format(index + 1))
            clean_steps.append(dict(step))
        return self.submit_job("workflow", {"steps": clean_steps}, files, timeout=timeout)

    def get_response(self, job_id: str, *, timeout: Optional[float] = None) -> JsonObject:
        """Retrieve the job's one-time JSON response (available for one minute)."""
        response = self._request("/v1/jobs/{}/response".format(quote(job_id, safe="")),
                                 timeout=timeout or self.timeout)
        return response.json()

    def _download_result(self, job_id: str, output_path: Optional[Union[str, os.PathLike]] = None,
                         timeout: Optional[float] = None) -> Union[JsonObject, str]:
        result = self.get_response(job_id, timeout=timeout)
        if output_path is None:
            return result
        target = Path(output_path)
        target.parent.mkdir(parents=True, exist_ok=True)
        target.write_text(json.dumps(result, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
        return str(target)

    def download_file(self, job_id: str, file_name: str,
                      output_path: Optional[Union[str, os.PathLike]] = None,
                      timeout: Optional[float] = None) -> Union[bytes, str]:
        if not isinstance(file_name, str) or not file_name.strip():
            raise TypeError("file_name is required")
        response = self._request(
            "/v1/jobs/{}/files/{}".format(quote(job_id, safe=""), quote(file_name, safe="")),
            timeout=timeout or self.timeout,
            stream=True,
        )
        if output_path is None:
            return response.content
        target = Path(output_path)
        target.parent.mkdir(parents=True, exist_ok=True)
        with target.open("wb") as output:
            for chunk in response.iter_content(chunk_size=1024 * 1024):
                if chunk:
                    output.write(chunk)
        return str(target)


def _multipart_files(files: Mapping[str, FileValue], stack: ExitStack) -> List[Any]:
    multipart = []
    for field, value in files.items():
        if isinstance(value, (str, os.PathLike)):
            file_path = Path(value)
            handle = stack.enter_context(file_path.open("rb"))
            multipart.append((field, (file_path.name, handle)))
        elif isinstance(value, Mapping):
            if "path" in value:
                file_path = Path(value["path"])
                handle = stack.enter_context(file_path.open("rb"))
                multipart.append((field, (value.get("filename") or file_path.name, handle)))
            elif "data" in value and "filename" in value:
                multipart.append((field, (value["filename"], bytes(value["data"]))))
            else:
                raise TypeError("file {} must provide path or data and filename".format(field))
        elif isinstance(value, Sequence) and not isinstance(value, (str, bytes, bytearray)) and len(value) == 2:
            file_data, filename = value
            if not isinstance(filename, str):
                raise TypeError("file {} tuple must be (bytes, filename)".format(field))
            multipart.append((field, (filename, bytes(file_data))))
        elif isinstance(value, (bytes, bytearray)):
            raise TypeError("file {} bytes require a (bytes, filename) tuple".format(field))
        else:
            raise TypeError("file {} must be a path, path mapping, or (bytes, filename) tuple".format(field))
    return multipart


class EvueditJob:
    """Handle returned by ``submit_job`` and ``submit_workflow``."""

    def __init__(self, client: EvueditClient, snapshot: JsonObject):
        self.client = client
        self.snapshot = snapshot
        self.id = snapshot["id"]
        self.module = snapshot.get("module")

    def refresh(self, *, request_timeout: Optional[float] = None) -> JsonObject:
        self.snapshot = self.client._request(
            "/v1/jobs/{}".format(quote(self.id, safe="")), timeout=request_timeout
        ).json()
        return self.snapshot

    def cancel(self) -> JsonObject:
        self.snapshot = self.client._request(
            "/v1/jobs/{}".format(quote(self.id, safe="")), "DELETE"
        ).json()
        return self.snapshot

    def wait(self, *, poll_interval: float = 1.0,
             timeout: Optional[float] = None,
             request_timeout: Optional[float] = None) -> JsonObject:
        started = time.monotonic()
        while True:
            current_request_timeout = request_timeout
            if timeout is not None:
                remaining = timeout - (time.monotonic() - started)
                if remaining <= 0:
                    raise TimeoutError("timed out waiting for job {}".format(self.id))
                if current_request_timeout is None or current_request_timeout > remaining:
                    current_request_timeout = remaining
            try:
                snapshot = self.refresh(request_timeout=current_request_timeout)
            except (requests.exceptions.Timeout, requests.exceptions.ConnectionError) as error:
                if timeout is not None and time.monotonic() - started >= timeout:
                    raise TimeoutError(
                        "timed out waiting for job {} after status polling errors: {}".format(self.id, error)
                    ) from error
                time.sleep(max(0.5, poll_interval))
                continue
            if snapshot.get("state") in _TERMINAL_STATES:
                return snapshot
            if timeout is not None and time.monotonic() - started >= timeout:
                raise TimeoutError("timed out waiting for job {}".format(self.id))
            time.sleep(max(0, poll_interval))

    def watch(self, *, after: int = 0, reconnect: bool = True,
              max_reconnect_delay: float = 30.0) -> "EvueditEventStream":
        return EvueditEventStream(self.client, self.id, after=after,
                                  reconnect=reconnect, max_reconnect_delay=max_reconnect_delay)

    def download_result(self, output_path: Optional[Union[str, os.PathLike]] = None,
                        timeout: Optional[float] = None) -> Union[JsonObject, str]:
        return self.client._download_result(self.id, output_path, timeout)

    def get_response(self, *, timeout: Optional[float] = None) -> JsonObject:
        return self.client.get_response(self.id, timeout=timeout)

    def download_file(self, file_name: str,
                      output_path: Optional[Union[str, os.PathLike]] = None,
                      timeout: Optional[float] = None) -> Union[bytes, str]:
        return self.client.download_file(self.id, file_name, output_path, timeout)


class EvueditEventStream(Iterator[JsonObject]):
    """Reconnectable iterator over job event WebSocket messages."""

    def __init__(self, client: EvueditClient, job_id: str, *, after: int = 0,
                 reconnect: bool = True, max_reconnect_delay: float = 30.0):
        self.client = client
        self.job_id = job_id
        self.last_event_id = after
        self.reconnect = reconnect
        self.max_reconnect_delay = max_reconnect_delay
        self.closed = False
        self._connection: Any = None
        self._delay = 0.5

    def __iter__(self) -> "EvueditEventStream":
        return self

    def __next__(self) -> JsonObject:
        while not self.closed:
            try:
                if self._connection is None:
                    self._connect()
                raw = self._connection.recv()
                event = json.loads(raw)
                event_id = event.get("id")
                if isinstance(event_id, int) and event_id > self.last_event_id:
                    self.last_event_id = event_id
                if event.get("type") in _TERMINAL_STATES:
                    self.close()
                return event
            except (websocket.WebSocketTimeoutException, websocket.WebSocketConnectionClosedException,
                    OSError, TypeError, ValueError) as error:
                self._disconnect()
                if self.closed:
                    break
                if not self.reconnect:
                    raise error
                time.sleep(self._delay)
                self._delay = min(self._delay * 2, self.max_reconnect_delay)
        raise StopIteration

    def _connect(self) -> None:
        url = _websocket_url(
            self.client.base_url,
            "/v1/jobs/{}/events".format(quote(self.job_id, safe="")),
            {"after": self.last_event_id} if self.last_event_id > 0 else None,
        )
        try:
            self._connection = websocket.create_connection(
                url,
                header=["Authorization: Bearer {}".format(self.client.token)],
                timeout=30,
            )
            self._delay = 0.5
        except websocket.WebSocketBadStatusException as error:
            raise _ws_error(error) from error

    def _disconnect(self) -> None:
        if self._connection is not None:
            try:
                self._connection.close()
            finally:
                self._connection = None

    def close(self) -> None:
        self.closed = True
        self._disconnect()

    def __enter__(self) -> "EvueditEventStream":
        return self

    def __exit__(self, *_: Any) -> None:
        self.close()
