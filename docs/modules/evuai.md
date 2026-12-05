# `evuai` planner and Hugging Face fallback

`evuai` sends a natural-language request to OpenAI to select the best matching `evuedit` module and prepare its CLI arguments. It prints the proposed command but never executes it.

## OpenAI setup and usage

Set an OpenAI API key in the environment:

```sh
export OPENAI_API_KEY="your-openai-api-key"
evuai "make a warm thumbnail from ./dish.jpg with the headline FRESH OFF THE GRILL"
```

By default, the planner first sends the query with a compact list of module descriptions. If a module matches, it then sends the query with only that module's function schema. Use `--module evuthumb,evufilters` to restrict the available module choices or `--model <model-id>` to select an OpenAI model. The default model is `OPENAI_MODEL` or `gpt-6.1-terra`.

Agent selection is optional. Without `--agent` or `--agents`, OpenAI can choose the agent set and module. To constrain planning, pass one agent with `--agent`, or several with comma-separated `--agents`; this skips the module-routing request and sends the selected agents' tool schemas to OpenAI. The image agent includes `evufilters`, `evubgrm`, `evuthumb`, and `evuads`; the video agent includes `preset` and `evumotion`; the separate inference agent exposes enabled capabilities such as `generate_image` and `generate_text`. Inference capability metadata is provided to OpenAI, while provider/model identifiers and credentials remain server-controlled. You can further narrow the module selection with `--module`:

```sh
evuai --agent image "make a thumbnail from ./dish.jpg with headline FRESH OFF THE GRILL"
evuai --agents image,video "remove the background, animate the image, then apply a color preset"
evuai --agents image,inference "generate a product image and prepare a thumbnail from it"
evuai --agent video --module evumotion "animate ./dish.jpg with a short headline"
```

The planner returns the selected module's proposed CLI arguments, or a structured ordered workflow plan when multiple modules are needed. It does not execute the command. The server Node client returns workflow steps with an `agent` field on every step and can submit them with `submitWorkflow()`; see the [multi-agent workflow guide](workflows.md).

Background-removal requests can select `evubgrm` and prepare a command such as `evuedit --module evubgrm --file ./product.jpg --output product-cutout.png`. See the [evubgrm guide](evubgrm.md) for its local runtime and model setup. As with all planner suggestions, `evuai` prints the command for review and does not execute it.

## Check module routing

From the repository root, build `evuai`, set `OPENAI_API_KEY` in your shell, and run the routing smoke suite:

```sh
go build -o evuai .
export OPENAI_API_KEY='your-api-key'
./scripts/test-evuai-modules.sh ./evuai
```

The script sends six representative prompts through the unrestricted module-selection flow, then checks whether each selected module matches the expected one. Each prompt uses two API requests, so a full run makes 12 requests and may incur charges. It prints suggestions but never runs the generated commands. API errors, rate limits, and mismatched module selections are reported as failures; rerun after resolving the cause. Set `EVUAI_TEST_DELAY=10` to wait longer between prompts.

## Continue a conversation

Pass `--session <name>` to keep a short local history for follow-up requests:

```sh
evuai --session campaign "make a warm YouTube thumbnail from ./dish.jpg with headline FRESH OFF THE GRILL"
evuai --session campaign "make that one square and reduce the saturation"
```

The session keeps up to five recent requests and suggested results. Its JSON file is stored with owner-only permissions in `~/.evuedit/sessions/`. Session data is sent to OpenAI as context on later runs; the planner treats prior commands as suggestions and does not assume they were executed. Without `--session`, each request is stateless. Remove the matching JSON file from that folder to delete a session.

## Hugging Face last-resort inference

If OpenAI selects `none` or returns no module function call, `evuai` falls back to the local `processByHuggingFace` handler. It sends the original request to Hugging Face Inference Providers and prints the model's answer. This route does not receive or return an `evuedit` CLI command.

Enable the fallback by setting `HF_TOKEN` to a Hugging Face token with Inference Providers permission:

```sh
export HF_TOKEN="hf_your-token"
evuai --hf-model "openai/gpt-oss-120b:cheapest" "suggest another way to handle this request"
```

The fallback only runs after module routing finds no matching tool. Its schema is not included in normal OpenAI module-selection requests, keeping routine OpenAI token use unchanged. The default Hugging Face model is `openai/gpt-oss-120b:cheapest`; override it with `--hf-model` or `HF_MODEL`. The request caps output at 512 tokens. Hugging Face usage and billing depend on the selected model and provider.

When `HF_TOKEN` is unset, a no-match result explains how to enable the fallback and exits without a Hugging Face request. Invalid tokens or tokens without inference permission produce an actionable error.
