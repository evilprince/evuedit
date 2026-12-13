# Evuedit Python client

Synchronous Python client for the Evuedit processing server. It supports authenticated job submission, planner and suggestion WebSockets, status and progress tracking, cancellation, JSON job responses and file downloads, capabilities, and admin token/statistics APIs.

Created by **evaevilp** ( [shubham.iit17@gmail.com](mailto:shubham.iit17@gmail.com) ).

Requires Python 3.9 or later.

## Run tests

Install the package dependencies, then run the admin-token delegation and client validation tests:

```sh
python3 -m pip install -e ./packages/python-client
python3 -m unittest discover -s packages/python-client/tests -v
```

## Install from this repository

```sh
python -m pip install -e ./packages/python-client
```

The client uses HTTP for job and admin APIs and WebSockets for planning, tool suggestions, and job events, matching the server and Node client.

## Connect and inspect available modules

```python
import os
from evuedit_client import EvueditClient

client = EvueditClient(
    base_url=os.environ.get("EVUEDIT_SERVER_URL", "http://127.0.0.1:8080"),
    token=os.environ["EVUEDIT_CLIENT_TOKEN"],
)

print(client.health())
for module in client.capabilities()["modules"]:
    print(module["name"], module["description"])
    for tool in module["tools"]:
        print("  ", tool["name"], tool["description"])
```

## Plan a prompt

`plan()` sends an authenticated WebSocket request to `/v1/agent`. Planning returns suggestions and does not start a job. Its default timeout is five minutes; override `timeout` in seconds when needed.

```python
plan = client.plan(
    "Create a warm Instagram food thumbnail with the headline FRESH FROM THE GRILL",
    agents=["image", "inference"],
    session="campaign-42",
)
print(plan["output"])
print(plan.get("steps", []))
```

Use `agent="image"` for one agent or `agents=["image", "inference"]` for several. Omit both to let the configured Hugging Face `generate_text` inference capability select agents and tools. The server must have `HF_TOKEN` set and `generate_text` enabled in its inference registry. Planner requests do not execute suggested tools.

### Attribute a planner request to a client token

A trusted backend can use its admin-configured client to submit a plan on behalf of a user:

```python
admin = EvueditClient(
    base_url=os.environ["EVUEDIT_SERVER_URL"],
    admin_token=os.environ["EVUEDIT_SERVER_TOKEN"],
)
plan = admin.plan(
    "Create an image for my coffee launch",
    user_token=customer_token,
    session="campaign-42",
)
```

The server accepts `user_token` only over an admin-authenticated connection, validates that it is an active client token, and attributes planner usage and session history to that client. Send it only from your trusted backend over HTTPS/WSS. Planner calls produce suggestions and do not consume the inference job allowance.

## Suggest caller-defined tools

`suggest_tools()` sends only the provided query, description, and function schemas. It returns suggestions as data; it does not execute them, add Evuedit tools, use session history, or fall back to another provider.

```python
suggestion = client.suggest_tools(
    "Create an Instagram post for our coffee launch",
    "Prepares and publishes branded social media content.",
    [{
        "type": "function",
        "name": "prepare_instagram_post",
        "description": "Prepare an image post for Instagram.",
        "parameters": {
            "type": "object",
            "properties": {
                "prompt": {"type": "string", "description": "Image prompt"},
                "aspect_ratio": {"type": "string", "enum": ["1:1", "4:5"], "description": "Image ratio"},
            },
            "required": ["prompt", "aspect_ratio"],
            "additionalProperties": False,
        },
        "strict": True,
    }],
)
print(suggestion["suggestions"])
```

The server needs `HF_TOKEN` and an enabled `generate_text` capability for tool suggestions. Keep provider credentials on the server.

## Extract structured data from long documents

After your PDF/OCR layer has extracted text by page, `extract_structured_pages()` sends the complete JSON Schema with every chunk, preserves page citations, and combines the partial results. It sizes each chunk after accounting for the schema and instructions, so the full prompt stays under the server's character limit. Each chunk runs as a separate `evuinference` job.

```python
schema = {
    "type": "object",
    "properties": {
        "case_number": {"type": ["string", "null"]},
        "date": {"type": ["string", "null"]},
        "parties": {"type": "array", "items": {"type": "string"}},
    },
    "required": ["case_number", "date", "parties"],
    "additionalProperties": False,
}

result = client.extract_structured_pages(
    [{"page": page_number, "text": page_text}
     for page_number, page_text in enumerate(extracted_pages, start=1)],
    schema,
    max_tokens=8000,
    checkpoint_dir="./private-extraction-checkpoints/document-123",
    on_progress=lambda event: print(event),
)

print(result["data"])
print(result["evidence"])
if result["needsReview"]:
    print("Conflicting values need review:", result["conflicts"])
```

Each chunk response must be JSON with partial `data` and `evidence`; the model is asked to omit unknown fields to keep output bounded. Evidence items contain a JSON Pointer path, integer page number, and source quote. Numeric page strings are normalized. Malformed citations are omitted with a warning while extracted data is retained and `needsReview` is set. Invalid or truncated JSON is retried using smaller text subchunks, up to seven split levels, which can add inference jobs. When `checkpoint_dir` is enabled, successful retry subchunks are saved individually so a later retry can reuse them. The client merges non-null values, deduplicates arrays, and records conflicting scalar values; on conflict, the first value remains in `data` for review. Missing required schema paths are returned in `missingRequired` and set `needsReview`. Validate the final `data` against your application schema before storing it. Checkpoint files contain extracted information, so keep the checkpoint directory private. The method waits synchronously; call it from a background worker/task in an HTTP application so a long document does not hold a request open. Each chunk and retry consumes an inference job from the client token's daily allowance. `job_timeout` controls total polling time, while `poll_request_timeout` controls each status request (630 seconds by default). Neither extends the model timeout. Text generation defaults to 300 seconds; configure `timeoutSeconds` up to 600 in the server's inference registry when the provider needs more time.

## Submit a job and wait for the result

```python
job = client.submit_job(
    "evuthumb",
    options={"template": "street-food", "platform": "youtube", "headline": "FRESH FROM THE GRILL"},
    files={"file": "./dish.jpg"},
)
print("job id:", job.id)

result = job.wait(poll_interval=1, timeout=600)
if result["state"] != "succeeded":
    raise RuntimeError(result.get("error") or "job ended as " + result["state"])

response = job.get_response()
print(response["answer"])
print(response["rawData"])
for output in response["files"]:
    print(output["name"], output["url"])
```

The one-time response is available for one minute after completion. Use `job.get_response()` (or `job.download_result()`, which now returns the same JSON object) to read it. `job.download_file(name, output_path)` downloads an output through the authenticated server route. Bunny-enabled image outputs link directly to Bunny; other outputs link to the server host. After fetching the JSON once, the response is consumed, so read `answer` and `rawData` from that object.

Uploads can be filesystem paths, `{"path": ..., "filename": ...}` mappings, `{"data": bytes, "filename": ...}` mappings, or `(bytes, filename)` pairs. Modules without file input, such as `evuinference`, can omit `files`.

## Submit an image/video workflow

```python
workflow = client.submit_workflow(
    steps=[
        {"agent": "image", "module": "evubgrm", "inputFrom": "input", "arguments": {}},
        {"agent": "video", "module": "evumotion", "inputFrom": "previous", "arguments": {"template": "product-promo"}},
    ],
    files={"file": "./product.png"},
)
print(workflow.id)
print(workflow.wait(timeout=600)["state"])
```

Workflows accept two to five ordered steps. Each step's agent/module pairing and input handoff are validated by the client and server.

## Watch live job events

```python
with job.watch() as events:
    for event in events:
        print(event["type"], event.get("message", ""))
        if event["type"] in {"succeeded", "failed", "canceled"}:
            break
```

The event iterator reconnects and resumes from the last event ID by default. Call `job.cancel()` to request server-side cancellation.

## Admin APIs

Use a separate trusted backend client with the admin token to manage client tokens and read usage statistics:

```python
admin = EvueditClient(
    base_url=os.environ["EVUEDIT_SERVER_URL"],
    admin_token=os.environ["EVUEDIT_SERVER_TOKEN"],
)
token = admin.create_token("customer-123", expires_in=86400, inference_daily_limit=250)
print(admin.token_stats(token["id"]))
admin.set_token_inference_limit(token["id"], 500)
```

Client tokens default to 100 inference jobs per UTC day and can be configured from 100 to 1,000,000. The server admin token is unlimited. Do not expose `EVUEDIT_SERVER_TOKEN` to browser or end-user code. Use `client.close()` or a `with EvueditClient(...) as client:` block to close the underlying HTTP session.

## API summary

- `health()`, `capabilities()`, `plan(...)`, `suggest_tools(...)`, `extract_structured_pages(...)`
- `submit_job(...)`, `submit_workflow(...)`
- `job.refresh()`, `job.wait(...)`, `job.watch(...)`, `job.cancel()`, `job.get_response()`, `job.download_result(...)`, `job.download_file(...)`
- `stats()`, `token_stats(...)`, `create_token(...)`, `set_token_inference_limit(...)`, `list_tokens()`, `revoke_token(...)` (admin token required)
- Errors returned by the server raise `EvueditAPIError`, with `status`, `code`, and `body` attributes when available.
