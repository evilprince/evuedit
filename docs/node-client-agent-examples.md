# Node client agent planning examples

Run these cases against a live Evuedit server to check how its planner routes prompts to image, video, and inference agents. The script calls `client.plan()` only. It does not submit jobs, upload local files, or run image/video inference.

## Prerequisites

- A running Evuedit server with the Node client token.
- `OPENAI_API_KEY` set in the server environment.
- For inference cases, the inference capability must be enabled and `HF_TOKEN` set on the server.
- Node.js 20 or later.

From the repository root:

```sh
cd packages/node-client && npm install && cd ../..
export EVUEDIT_SERVER_URL="http://127.0.0.1:7007"
export EVUEDIT_CLIENT_TOKEN="your-client-token"
node examples/node-client-agent-cases.mjs
```

The client converts the server URL for the WebSocket planner endpoint. The script runs cases sequentially and prints each case's expected agent set, selected agents, workflow step count, and planner output. Model routing can vary; review the output instead of treating the expected set as a strict assertion.

## Cases covered

| Case | Client option | Prompt target |
| --- | --- | --- |
| Automatic routing | No `agent` field | Thumbnail creation should select image |
| Image only | `agent: 'image'` | Background removal |
| Video only | `agent: 'video'` | Animated video and color preset |
| Inference only | `agent: 'inference'` | Text-to-image, image editing, and long-form text generation |
| Image plus inference | `agents: ['image', 'inference']` | Generate an image, then request image preparation tools |
| Image plus video | `agents: 'image,video'` | Plan compatible sequential image/video steps |

Inference cases verify planner selection and tool suggestions only. They do not call the configured inference provider. To verify actual job execution, submit a job separately using the returned suggestion or workflow plan and a real input file.

For additional workflow submission details, see [multi-agent workflows](modules/workflows.md).
