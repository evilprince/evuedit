# `evuai` planner and Hugging Face fallback

The `evuai` CLI uses the configured `generate_text` inference capability through Hugging Face Inference Providers to select modules/agents and prepare tool arguments. By default, it logs the exact `evuedit` command to stderr, executes the selected module locally, and sends the module response to the same inference capability for a concise readable summary. The original module output is also printed for exact details. Use `--plan-only` to print a readable plan and command without executing it. If response formatting fails or exceeds the configured prompt limit, the original module output is still printed. These extra inference calls may add provider usage. No OpenAI API key is used for planner requests.

Multi-step image/video workflows are still printed as a `submitWorkflow()` request and are not executed by the standalone CLI; submit them through a client that supports workflow jobs. An explicit Google Ads upload request selects the dedicated upload function, validates with Google Ads, and then uploads. With `--session`, pending local asset batches can be uploaded or rejected in a later request; reject deletes only that batch's recorded local files. The server `/v1/agent` planner endpoint remains suggestion-only.

## Configure inference

Enable the `generate_text` capability in `inference_capabilities.json` (or the file configured by `EVUEDIT_INFERENCE_REGISTRY`) and set a Hugging Face token with Inference Providers access:

```sh
export HF_TOKEN="hf_your-token"
evuai "make a warm thumbnail from ./dish.jpg with the headline FRESH OFF THE GRILL"
```

Provider, model, request limits, and credentials are controlled by the inference registry and server environment. Hugging Face provider usage may be billed according to the selected model/provider. The planner uses the model configured for `generate_text`; `--model` is deprecated and ignored.

## Agent and module selection

Without `--agent` or `--agents`, inference first selects an agent/module plan, then prepares arguments using only the selected modules' tool schemas. To constrain planning, use one agent with `--agent` or multiple agents with comma-separated `--agents`. The image agent includes `evufilters`, `evubgrm`, `evuthumb`, and `evuads`; the video agent includes `preset` and `evumotion`; the inference agent exposes enabled capabilities; the damage agent provides `evudamage` for vehicle-photo damage reports; the meta agent provides read-only Facebook and Instagram ad data through `evumeta`; the linkedin agent provides read-only LinkedIn ad data through `evulinkedin`; `evutiktok` provides read-only TikTok Ads tools; `evumsads` provides read-only Microsoft Advertising tools; and `evumarketing` provides Google Ads account, metrics, and asset mutation tools.

Text/data extraction and transformation requests should select `inference` when their source text is included or available as text. This includes extracting fields from already-extracted PDF text, summarizing, classifying, cleaning, normalizing, translating, and rewriting. The inference capability cannot open a raw PDF or a local file path; extract/OCR the PDF text first. See the [inference guide](evuinference.md).

```sh
evuai --agent image "make a thumbnail from ./dish.jpg with headline FRESH OFF THE GRILL"
evuai --agents image,video "remove the background, animate the image, then apply a color preset"
evuai --agents image,inference "generate a product image and prepare a thumbnail from it"
evuai --agent video --module evumotion "animate ./dish.jpg with a short headline"
evuai --plan-only "make a warm thumbnail from ./dish.jpg"
```

For compatible sequential image/video operations, the planner can return an ordered workflow. Each step identifies its agent. The server Node client can submit these steps with `submitWorkflow()`; see the [multi-agent workflow guide](workflows.md).

Use `--module` to restrict available modules. Use `--session <name>` to include up to five recent requests and proposed results as context for follow-up requests; session files are stored with owner-only permissions in `~/.evuedit/sessions/`.

## External tool suggestions

`--suggest-tools <json-file> --agent-description <description>` routes a request against caller-supplied tool schemas using the same inference capability. The router only suggests function calls and never executes them.

## No matching tool

When no module matches, `evuai` can send the request to the separate Hugging Face text fallback and print its response. The default model is `openai/gpt-oss-120b:cheapest`; override it with `--hf-model` or `HF_MODEL`. This fallback is a separate request and its billing depends on the selected model/provider. If `HF_TOKEN` is unset or the configured `generate_text` capability is unavailable, `evuai` returns an actionable error.

## AI video from a photo

With `EVUEDIT_ENABLE_CAPABILITIES=image_to_video` and `HF_TOKEN` set, `evuai --query "make ./cat.png start dancing"` picks `evuinference` and `image_to_video` and saves an MP4. It is off by default because of the model's license; read [the module guide](evuinference.md) first. Add `--plan-only` to see the command without running a paid job.

## Ads and Analytics reports through the inference agent

A request with the `inference` agent can also answer Google Ads questions, for example `evuai --agent inference --query "share my Google Ads report for today"`. It can only query; uploads still need the `evumarketing` agent. Set `GOOGLE_ADS_CLIENT_ID`, `GOOGLE_ADS_CLIENT_SECRET`, `GOOGLE_ADS_REFRESH_TOKEN` and `GOOGLE_ADS_CUSTOMER_ID` (used when a query names no account). On a shared server every user sees that one account.

It answers Facebook and Instagram (Meta) Ads questions the same way, for example `evuai --agent inference --query "share my Facebook Ads report for today"`. Set `META_ACCESS_TOKEN` (`ads_read`) and `META_AD_ACCOUNT_ID` (used when a query names no account). The same shared-account limit applies. LinkedIn Ads works the same way with `LINKEDIN_ACCESS_TOKEN` (`r_ads`, `r_ads_reporting`) and `LINKEDIN_AD_ACCOUNT_ID`. TikTok Ads works the same way with `TIKTOK_ACCESS_TOKEN` and `TIKTOK_ADVERTISER_IDS` (the first ID is used when a query names none). Microsoft Ads uses `MSADS_ACCESS_TOKEN`, `MSADS_DEVELOPER_TOKEN`, `MSADS_CUSTOMER_ID` and `MSADS_ACCOUNT_IDS` (first ID used by default). Google Analytics questions work the same way; see [evuanalytics](evuanalytics.md).
