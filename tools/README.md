# OpenAI function tools for `evuedit`

Each module directory contains one or more OpenAI function tool definitions in strict JSON format:

- `preset/tools.json`
- `evufilters/tools.json`
- `evubgrm/tools.json`
- `evuthumb/tools.json`
- `evumotion/tools.json`
- `evuads/tools.json`
- `evuinference/tools.json`

The `evubgrm` schema describes local background removal with transparent PNG output. It documents single-file and folder modes, BiRefNet model selection, legacy U²-Net alternatives, and edge-refinement options so `evuai` can produce valid module arguments and CLI commands.

The `evuinference` schema exposes enabled inference capabilities such as `generate_image` and `generate_text`. It contains task arguments only: provider/model selection and credentials remain in the server-side registry and environment.

Load the JSON array from the module you want to offer to the model and pass its object as a function tool. These definitions help the model produce CLI parameters; they do not execute the CLI.

The `evuai` planner uses a two-step flow. It first sends a short description of each available module with the request so the model can select the best fit. It then sends the same request again with only that module's function schema to prepare the arguments and suggested command. Use `--module` to limit the modules considered in the selection step.

To turn a returned argument object into a command:

1. Start with `evuedit --module <module-name>`.
2. Convert each non-null property to a CLI flag by replacing underscores with hyphens, then pass its value. For example, `input_dir` becomes `--input-dir`.
3. Omit properties whose value is `null`.
4. Honor the mutual-exclusion and conditional requirements in each function's descriptions. In particular, use exactly one of `file` and `input_dir` for batch-capable modules, and for `evuthumb` use exactly one of `headline`, `headlines_file`, or `content_file`.

For server jobs, pass `content_file` as a multipart upload field (alongside the source `file`); do not send a client filesystem path as a JSON option. The `evuthumb` schema includes the structured `automotive-offer` layout and 4:5 `instagram-feed` canvas. Bunny CDN publishing is configured on the server through environment variables, so its credentials are intentionally not part of any OpenAI tool schema.

The schemas use `strict: true`, list every property in `required`, and set `additionalProperties` to `false`. Optional CLI flags are represented by nullable properties so the tool schema remains strict. Catalog IDs are copied from the current built-in JSON catalogs; update the corresponding tool schema when those catalogs change.
