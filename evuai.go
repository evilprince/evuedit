package main

import (
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

//go:embed tools/*/tools.json
var plannerSchemas embed.FS

const moduleSelectionInstructions = `Select the evuedit agent or agent combination and module plan that best matches the user's request. Use select_evuedit_module. Choose the inference agent and evuinference for text or data tasks the configured generate_text capability can perform: extracting fields from supplied text, including text copied from PDFs; summarizing, classifying, cleaning, normalizing, translating, rewriting, or transforming text; and converting supplied source text into structured output. Do not choose none for these tasks when the source text is included in the request or available as text input. The text capability accepts text prompts only; it cannot open or OCR a PDF file or read a local path by itself. For a request to generatively edit an input image according to a text instruction, choose evuinference and its image_to_image capability. To remove or cut out the background of a supplied photo, choose evubgrm, which returns a transparent PNG, and not image_to_image. For a question about a supplied photo or image (describing it, checking a vehicle for damage, or reading what it shows), choose evuinference and its read_image capability when that capability is listed. For a request to animate a still image or photo into an AI-generated video, choose evuinference and its image_to_video capability when that capability is listed. For a raw PDF with no extracted text, choose none unless another listed tool can process it. For other image/video tasks, include inference only when text/image generation is also required. If the conversation context says a pending Google Ads asset batch exists, select evumarketing for an explicit request to upload/submit that batch or to reject/discard it. Choose the linkedin agent and evulinkedin for read-only questions about LinkedIn ad accounts, campaigns, campaign groups, creatives, spend, performance analytics, or audience demographics; it cannot create or change ads. Choose the msads agent and evumsads for read-only questions about Microsoft Advertising or Bing Ads accounts, campaigns, ad groups, ads, keywords, spend, or performance reports; it cannot create or change ads. Choose the tiktok agent and evutiktok for read-only questions about TikTok ad accounts, campaigns, ad groups, ads, spend, or performance reports; it cannot create or change ads. Choose the meta agent and evumeta for read-only questions about Facebook or Instagram (Meta) ad accounts, campaigns, ad sets, ads, creatives, spend, or performance insights; it cannot create or change ads. Use evumarketing only for Google Ads. Choose the analytics agent and evuanalytics for questions about website or app traffic, visitors, page views, events or Google Analytics. Choose one module for a single operation. For a necessary multi-agent workflow, set module to the first step and list later compatible workflow modules in additional_modules in execution order. Do not add modules unless each performs a required transformation. Choose "none" only if no listed module can perform the request. Do not create CLI arguments in this step.`
const argumentPlanningInstructions = `You are the evuedit CLI planner. Use the provided module function schemas for a single operation. For AI-generated video from a supplied image, choose image_to_video and use the user's image as file with the motion described in prompt. For generative edits to a supplied image, choose image_to_image and use the user's image as file with the requested edit in prompt. For a question about a supplied photo, choose read_image, put the question and any required answer format in prompt, and use null for file. For text/data extraction or transformation from supplied text, choose generate_text and put the requested operation plus source material in its prompt. Preserve requested schemas and formats; do not omit fields or truncate intentionally. The text capability accepts text, not raw PDF files or local paths. If the request requires multiple sequential image transformations, call create_evuedit_workflow once with steps in execution order. The first step consumes the user's uploaded input; each later step consumes the immediately previous step's output. Put each step's module-specific arguments as a JSON object encoded in the arguments string. Never invent local paths for uploaded inputs. Preserve a file or logo path only when the user explicitly supplied it for a local CLI command, including evumarketing's upload_assets_to_google_ads action. Use null for other uploaded-input fields. If pending Google Ads assets exist, call upload_prepared_google_ads_assets only for an explicit current request to submit/upload them, and call reject_prepared_google_ads_assets only when the user asks to reject/discard them. Never upload pending assets on an ambiguous request. For evumeta, evulinkedin, evutiktok, evumsads and evuanalytics use null for output and output_dir, and never put access tokens in arguments. Do not invent options or execute commands.`

type plannerModule struct {
	Name        string
	Description string
}

var plannerModules = []plannerModule{
	{Name: "preset", Description: "Apply a built-in color look to portrait videos, one file or a folder of videos."},
	{Name: "evufilters", Description: "Apply a named filter to still images, optionally resizing or converting the output; supports one image or a folder."},
	{Name: "evubgrm", Description: "Remove an image background locally and export a transparent PNG cutout, for one image or a folder."},
	{Name: "evuthumb", Description: "Create YouTube, Instagram, or Facebook thumbnails from an image using a built-in template; supports regular headlines or structured JSON content with branding, rich text, and overlay assets. Server deployments can publish generated images to a configured Bunny CDN."},
	{Name: "evumotion", Description: "Create a short animated portrait video from a still image, headline, and motion template."},
	{Name: "evuads", Description: "Generate image assets for Google Ads campaign types, with optional logo assets."},
	{Name: "evumarketing", Description: "Use Google Ads to list accounts, query metrics, explicitly upload requested assets, or reject a pending local asset batch and request a new creative brief."},
	{Name: "evudamage", Description: "Detect visible vehicle body damage (dent, scratch, crack, shattered glass, broken lamp, flat tire) in car photos and write a colour-coded annotated image with numbered boxes plus a JSON report. Takes one vehicle photo per server job (CLI can also scan a folder). Use it for requests to inspect, check, assess or find damage on a car, truck or other vehicle photo; it does not edit the photo or estimate repair cost. Results are assistive and need human review."},
	{Name: "evumeta", Description: "Read-only Meta Ads (Facebook and Instagram): list ad accounts, campaigns, ad sets, ads and creatives, get spend and performance insights with breakdowns, and read change history through the Meta Marketing API. It cannot create or change ads. Use evumarketing for Google Ads."},
	{Name: "evulinkedin", Description: "Read-only LinkedIn Ads: list ad accounts, campaign groups, campaigns and creatives, get performance analytics (impressions, clicks, cost, conversions, leads) pivoted by campaign, creative or member demographics with CTR, CPM and CPC, and compare two periods through the LinkedIn Marketing API. It cannot create or change ads. Use evumeta for Facebook or Instagram and evumarketing for Google Ads."},
	{Name: "evutiktok", Description: "Read-only TikTok Ads: list advertiser accounts, campaigns, ad groups and ads, get performance reports (spend, impressions, clicks, CTR, CPC, CPM, reach, video and conversion metrics) by campaign, ad group or ad, and compare two periods through the TikTok Business API. It cannot create or change ads. Use evumeta for Facebook or Instagram, evulinkedin for LinkedIn and evumarketing for Google Ads."},
	{Name: "evumsads", Description: "Read-only Microsoft Advertising (Bing Ads): list accounts, campaigns, ad groups and ads, run campaign, ad group and keyword performance reports (impressions, clicks, CTR, CPC, spend, conversions), and compare two periods through the Microsoft Advertising API. It cannot create or change ads. Use evumeta for Facebook or Instagram, evulinkedin for LinkedIn, evutiktok for TikTok and evumarketing for Google Ads."},
	{Name: "evuanalytics", Description: "Read-only Google Analytics 4: list properties, run reports on website and app users, sessions, page views, events and traffic sources, and realtime activity. It cannot change anything."},
	{Name: "evuinference", Description: "Use enabled inference capabilities for text-to-image generation, image editing from an input image and prompt, and text/data extraction or transformation from supplied text: extract structured fields, summarize, classify, clean, normalize, translate, rewrite, or generate text. Text-only capabilities cannot read or OCR raw PDF files or local paths. Task/input contracts and limits are server-configured; provider, model, endpoints, and credentials stay server-side."},
}

type plannerAgent struct {
	Name        string
	Description string
	Modules     []string
}

var plannerAgents = []plannerAgent{
	{Name: "image", Description: "Edit, compose, resize, and prepare image assets.", Modules: []string{"evufilters", "evubgrm", "evuthumb", "evuads"}},
	{Name: "video", Description: "Create animated videos and apply video color presets.", Modules: []string{"preset", "evumotion"}},
	{Name: "inference", Description: "Generate images or extract/transform text and structured data from supplied text using enabled server-configured inference capabilities. It can also answer questions about a supplied photo, such as vehicle damage. It can also remove the background from a supplied photo. It can augment image/video tasks, but cannot open or OCR raw PDFs or local files.", Modules: []string{"evubgrm", "evuinference"}},
	{Name: "damage", Description: "Inspect a vehicle photo for visible body damage (dent, scratch, crack, shattered glass, broken lamp, flat tire) and return a numbered, colour-coded annotated image and a JSON report. Choose it when the user asks to check, detect or assess damage on a vehicle photo, not to edit or resize the photo.", Modules: []string{"evudamage"}},
	{Name: "meta", Description: "Answer questions about Facebook and Instagram (Meta) ad accounts, campaigns, ad sets, ads, creatives, spend and performance insights through the Meta Marketing API. Read-only: it never creates or changes ads.", Modules: []string{"evumeta"}},
	{Name: "linkedin", Description: "Answer questions about LinkedIn ad accounts, campaigns, campaign groups, creatives, spend, performance analytics and audience demographics through the LinkedIn Marketing API. Read-only: it never creates or changes ads.", Modules: []string{"evulinkedin"}},
	{Name: "tiktok", Description: "Answer questions about TikTok ad accounts, campaigns, ad groups, ads, spend and performance reports through the TikTok Business API. Read-only: it never creates or changes ads.", Modules: []string{"evutiktok"}},
	{Name: "msads", Description: "Answer questions about Microsoft Advertising (Bing Ads) accounts, campaigns, ad groups, ads, keywords, spend and performance reports through the Microsoft Advertising API. Read-only: it never creates or changes ads.", Modules: []string{"evumsads"}},
	{Name: "analytics", Description: "Answer questions about website and app traffic, visitors, page views, events and traffic sources from Google Analytics 4. Read-only.", Modules: []string{"evuanalytics"}},
	{Name: "evumarketing", Description: "Manage Google Ads accounts and reporting through Google's API, with validation and approval before asset mutations.", Modules: []string{"evumarketing"}},
}

type plannerTool struct {
	Type        string          `json:"type"`
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parameters"`
	Strict      bool            `json:"strict"`
}

type plannerResponse struct {
	Output     []plannerOutput `json:"output"`
	OutputText string          `json:"output_text"`
	Usage      struct {
		InputTokens  int64 `json:"input_tokens"`
		OutputTokens int64 `json:"output_tokens"`
	} `json:"usage"`
}

type plannerOutput struct {
	Type      string `json:"type"`
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
	Content   []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
}

type externalToolSuggestion struct {
	Name      string         `json:"name"`
	Arguments map[string]any `json:"arguments"`
}

func loadExternalSuggestionTools(file string) ([]plannerTool, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, fmt.Errorf("read tools file: %w", err)
	}
	var tools []plannerTool
	if err := json.Unmarshal(data, &tools); err != nil {
		return nil, fmt.Errorf("parse tools file: %w", err)
	}
	if err := validateExternalSuggestionTools(tools); err != nil {
		return nil, err
	}
	return tools, nil
}

func validateExternalSuggestionTools(tools []plannerTool) error {
	if len(tools) == 0 || len(tools) > 32 {
		return errors.New("provide between 1 and 32 function tools")
	}
	seen := map[string]bool{}
	for _, tool := range tools {
		if tool.Type != "function" || !validFunctionName(tool.Name) || len(tool.Description) == 0 || len(tool.Description) > 1024 || !tool.Strict {
			return fmt.Errorf("tool %q must be a strict function with a valid name and description", tool.Name)
		}
		if seen[tool.Name] {
			return fmt.Errorf("duplicate function name %q", tool.Name)
		}
		seen[tool.Name] = true
		var schema map[string]json.RawMessage
		if len(tool.Parameters) == 0 || json.Unmarshal(tool.Parameters, &schema) != nil {
			return fmt.Errorf("tool %q parameters must be a JSON object schema", tool.Name)
		}
		var rootType string
		if json.Unmarshal(schema["type"], &rootType) != nil || rootType != "object" || len(schema["properties"]) == 0 {
			return fmt.Errorf("tool %q parameters must define an object with properties", tool.Name)
		}
	}
	return nil
}

func validFunctionName(name string) bool {
	if len(name) == 0 || len(name) > 64 {
		return false
	}
	for _, r := range name {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-') {
			return false
		}
	}
	return true
}

func suggestExternalTools(query, agentDescription string, tools []plannerTool, usage *plannerUsageRecorder) ([]externalToolSuggestion, string, error) {
	if strings.TrimSpace(query) == "" || strings.TrimSpace(agentDescription) == "" {
		return nil, "", errors.New("query and agent description are required")
	}
	if len(query) > 16000 || len(agentDescription) > 8000 {
		return nil, "", errors.New("query or agent description exceeds the allowed size")
	}
	if err := validateExternalSuggestionTools(tools); err != nil {
		return nil, "", err
	}
	totalSchemaSize := 0
	for _, tool := range tools {
		totalSchemaSize += len(tool.Description) + len(tool.Parameters)
	}
	if totalSchemaSize > 512*1024 {
		return nil, "", errors.New("function tool schemas exceed the allowed size")
	}
	input, err := json.Marshal(map[string]string{"agent_description": agentDescription, "query": query})
	if err != nil {
		return nil, "", err
	}
	response, err := callInferencePlannerWithUsage(context.Background(), "Suggest which supplied function to call and its arguments. Use only the provided tools and the supplied agent description and query. Do not execute tools, invent undeclared arguments, or use outside context.", string(input), tools, usage)
	if err != nil {
		return nil, "", fmt.Errorf("suggest external tool call: %w", err)
	}
	allowed := make(map[string]bool, len(tools))
	for _, tool := range tools {
		allowed[tool.Name] = true
	}
	var suggestions []externalToolSuggestion
	for _, item := range response.Output {
		if item.Type != "function_call" {
			continue
		}
		if !allowed[item.Name] {
			return nil, "", fmt.Errorf("inference router returned undeclared function %q", item.Name)
		}
		var args map[string]any
		if err := json.Unmarshal([]byte(item.Arguments), &args); err != nil || args == nil {
			return nil, "", fmt.Errorf("inference router returned invalid arguments for %q", item.Name)
		}
		suggestions = append(suggestions, externalToolSuggestion{Name: item.Name, Arguments: args})
	}
	return suggestions, responseText(response), nil
}

func runEvuai(args []string, stdout, stderr io.Writer) error {
	return runEvuaiWithExecution(args, stdout, stderr, nil, true)
}

type plannerUsageRecorder struct {
	huggingFace        func(inputTokens, outputTokens int64)
	huggingFacePlanner func(inputTokens, outputTokens int64)
	workflowSteps      *[]workflowStepSpec
	selectedAgents     *[]string
}

func (u *plannerUsageRecorder) recordHuggingFace(inputTokens, outputTokens int64) {
	if u != nil && u.huggingFace != nil {
		u.huggingFace(inputTokens, outputTokens)
	}
}

func (u *plannerUsageRecorder) recordHuggingFacePlanner(inputTokens, outputTokens int64) {
	if u != nil && u.huggingFacePlanner != nil {
		u.huggingFacePlanner(inputTokens, outputTokens)
	}
}

func runEvuaiWithUsage(args []string, stdout, stderr io.Writer, usage *plannerUsageRecorder) error {
	return runEvuaiWithExecution(args, stdout, stderr, usage, false)
}

func runEvuaiWithExecution(args []string, stdout, stderr io.Writer, usage *plannerUsageRecorder, executeByDefault bool) error {
	fs := flag.NewFlagSet("evuai", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		fmt.Fprintln(stderr, "Usage: evuai [options] <natural-language query>")
		fmt.Fprintln(stderr, "       evuai --query <natural-language query>")
		fmt.Fprintln(stderr, "Options:")
		fs.PrintDefaults()
		fmt.Fprintln(stderr, "Hugging Face is used only when no evuedit module matches; set HF_TOKEN to enable this low-priority fallback.")
	}
	query := fs.String("query", "", "Natural-language editing request (or pass it as a positional argument)")
	suggestToolsPath := fs.String("suggest-tools", "", "Suggest a function call using only the caller-supplied tools in this JSON file")
	agentDescription := fs.String("agent-description", "", "Description of the external agent for --suggest-tools")
	modules := fs.String("module", "", "Comma-separated modules to consider (default: all modules)")
	agentName := fs.String("agent", "", "Use one agent directly (image, video, inference, damage, meta, linkedin, tiktok, msads, analytics, or evumarketing), skipping module routing")
	agentsArg := fs.String("agents", "", "Use one or more agents (comma-separated: image,video,inference,damage,meta,linkedin,tiktok,msads,analytics,evumarketing), skipping module routing")
	sessionName := fs.String("session", "", "Continue a named local conversation session")
	model := fs.String("model", "", "Deprecated: evuai uses the configured generate_text inference capability")
	hfModel := fs.String("hf-model", "", "Hugging Face fallback model (default: HF_MODEL or openai/gpt-oss-120b:cheapest)")
	planOnly := fs.Bool("plan-only", false, "Print the suggested command or workflow without executing it")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if *query == "" && fs.NArg() > 0 {
		*query = strings.Join(fs.Args(), " ")
	} else if fs.NArg() > 0 {
		return errors.New("provide the query either positionally or with --query, not both")
	}
	if strings.TrimSpace(*query) == "" {
		return errors.New("a natural-language query is required")
	}
	execute := executeByDefault && !*planOnly
	if strings.TrimSpace(*suggestToolsPath) != "" {
		if strings.TrimSpace(*agentDescription) == "" {
			return errors.New("--agent-description is required with --suggest-tools")
		}
		if strings.TrimSpace(*sessionName) != "" || strings.TrimSpace(*modules) != "" || strings.TrimSpace(*agentName) != "" || strings.TrimSpace(*agentsArg) != "" {
			return errors.New("--suggest-tools cannot be combined with --session, --module, --agent, or --agents")
		}
		if _, err := plannerTextCapability(); err != nil {
			return err
		}
		tools, err := loadExternalSuggestionTools(*suggestToolsPath)
		if err != nil {
			return err
		}
		suggestions, output, err := suggestExternalTools(*query, *agentDescription, tools, usage)
		if err != nil {
			return err
		}
		return json.NewEncoder(stdout).Encode(map[string]any{"suggestions": suggestions, "output": output})
	}
	var session *plannerSession
	if strings.TrimSpace(*sessionName) != "" {
		var err error
		session, err = loadPlannerSession(*sessionName)
		if err != nil {
			return err
		}
	}
	if _, err := plannerTextCapability(); err != nil {
		return err
	}
	availableModules, err := selectPlannerModules(*modules)
	if err != nil {
		return err
	}
	allowedModules := availableModules // before any agent narrows the list
	if strings.TrimSpace(*agentName) != "" && strings.TrimSpace(*agentsArg) != "" {
		return errors.New("provide either --agent or --agents, not both")
	}
	var selectedAgents []string
	if strings.TrimSpace(*agentName) != "" {
		selectedAgents = []string{strings.TrimSpace(*agentName)}
	}
	if strings.TrimSpace(*agentsArg) != "" {
		for _, agent := range strings.Split(*agentsArg, ",") {
			if strings.TrimSpace(agent) == "" {
				return errors.New("--agents contains an empty agent")
			}
			selectedAgents = append(selectedAgents, strings.TrimSpace(agent))
		}
	}
	if len(selectedAgents) > 0 {
		availableModules, err = modulesForPlannerAgents(selectedAgents, availableModules)
		if err != nil {
			return err
		}
	}
	if strings.TrimSpace(*model) != "" {
		fmt.Fprintln(stderr, "Note: --model is ignored; evuai uses the configured generate_text inference capability.")
	}
	chosenHFModel := strings.TrimSpace(*hfModel)
	if chosenHFModel == "" {
		chosenHFModel = strings.TrimSpace(os.Getenv("HF_MODEL"))
	}
	if chosenHFModel == "" {
		chosenHFModel = defaultHuggingFaceModel
	}

	var moduleList []string
	var moduleDescriptions strings.Builder
	for _, module := range availableModules {
		moduleList = append(moduleList, module.Name)
		fmt.Fprintf(&moduleDescriptions, "- %s (agent: %s): %s\n", module.Name, plannerAgentForModule(module.Name), module.Description)
	}
	moduleDescriptions.WriteString("\nAvailable agents and inference capabilities:\n")
	moduleDescriptions.WriteString(plannerAgentDescriptions(availableModules))
	if len(selectedAgents) > 0 {
		selectedTools, err := loadPlannerTools(plannerModuleNames(availableModules))
		if err != nil {
			return err
		}
		if len(workflowPlannerModules(availableModules)) > 1 {
			selectedTools = append(selectedTools, workflowPlannerTool(workflowPlannerModules(availableModules), selectedTools))
		}
		// Added after the workflow tool, so workflows cannot use it.
		selectedTools, adsHint, err := withInferenceReporting(selectedTools, selectedAgents, allowedModules)
		if err != nil {
			return err
		}
		selectedTools = filterPendingGoogleAdsTools(selectedTools, session, executeByDefault)
		agentLabel := strings.Join(selectedAgents, ",")
		input := formatSessionInput(session, fmt.Sprintf("The user selected these agents: %s. Agent descriptions and enabled inference capabilities:\n%s\nChoose the most suitable module function for a single task, or create an ordered workflow across compatible image/video modules when multiple transformations are required. When a configured inference capability complements a selected image or video task, return tool calls for both required capabilities. Every workflow step must identify its agent.%s Current user request:\n%s", agentLabel, plannerAgentDescriptions(availableModules), adsHint, *query))
		response, err := callInferencePlannerWithUsage(context.Background(), argumentPlanningInstructions, input, selectedTools, usage)
		if err != nil {
			return fmt.Errorf("plan %s agent arguments: %w", agentLabel, err)
		}
		if !hasPlannerFunctionCall(response) {
			return processHuggingFaceWithSessionAndUsage(session, *query, chosenHFModel, strings.TrimSpace(os.Getenv("HF_TOKEN")), responseText(response), stdout, usage)
		}
		if steps, found, planErr := workflowPlanFromResponse(response, workflowPlannerModules(availableModules)); planErr != nil {
			return planErr
		} else if found {
			if usage != nil {
				usage.workflowSteps = &steps
			}
			printReadableEvuaiPlan(stdout, stderr, map[string]any{"request": *query, "agents": selectedAgents, "workflow": steps}, usage)
			fmt.Fprintf(stdout, "Selected agents: %s\n", agentLabel)
			if usage != nil {
				selected := append([]string(nil), selectedAgents...)
				usage.selectedAgents = &selected
			}
			if execute {
				fmt.Fprintln(stderr, "Execution skipped: multi-step workflows must be submitted with a client using submitWorkflow(). Use --plan-only to print the workflow request.")
			}
			if err := printWorkflowPlan(stdout, steps); err != nil {
				return err
			}
			return savePlannerSessionTurn(session, *query, "workflow", summarizeWorkflow(steps))
		}
		fmt.Fprintf(stdout, "Selected agents: %s\n", agentLabel)
		if usage != nil {
			selected := append([]string(nil), selectedAgents...)
			usage.selectedAgents = &selected
		}
		if !execute {
			printReadableEvuaiPlan(stdout, stderr, map[string]any{"request": *query, "agents": selectedAgents, "suggestedCalls": response.Output}, usage)
		}
		if execute {
			if err := executePlannerCalls(context.Background(), *query, response, stdout, stderr, usage, session); err != nil {
				return err
			}
		} else if err := printPlannerResult(stdout, response, session); err != nil {
			return err
		}
		return savePlannerSessionTurn(session, *query, "agents:"+agentLabel, summarizePlannerResponse(response))
	}
	selectionInput := formatSessionInput(session, "Available evuedit modules:\n"+moduleDescriptions.String()+"\nCurrent user request:\n"+*query)
	selectionResponse, err := callInferencePlannerWithUsage(context.Background(), moduleSelectionInstructions, selectionInput, []plannerTool{moduleSelectorTool(moduleList, availableAgentNames(availableModules))}, usage)
	if err != nil {
		return fmt.Errorf("select module: %w", err)
	}
	selection, ok, err := selectedModule(selectionResponse, availableModules)
	if err != nil {
		return err
	}
	if !ok {
		return processHuggingFaceWithSessionAndUsage(session, *query, chosenHFModel, strings.TrimSpace(os.Getenv("HF_TOKEN")), responseText(selectionResponse), stdout, usage)
	}
	if selection.Module == "none" {
		return processHuggingFaceWithSessionAndUsage(session, *query, chosenHFModel, strings.TrimSpace(os.Getenv("HF_TOKEN")), selection.Reason, stdout, usage)
	}
	if usage != nil {
		selected := append([]string(nil), selection.Agents...)
		usage.selectedAgents = &selected
	}

	selectedNames := append([]string{selection.Module}, selection.AdditionalModules...)
	toolModules := append([]string(nil), selectedNames...)
	for _, agent := range selection.Agents {
		agentModules, agentErr := modulesForPlannerAgents([]string{agent}, availableModules)
		if agentErr != nil {
			return agentErr
		}
		for _, module := range agentModules {
			if !containsString(toolModules, module.Name) {
				toolModules = append(toolModules, module.Name)
			}
		}
	}
	selectedTools, err := loadPlannerTools(strings.Join(toolModules, ","))
	if err != nil {
		return err
	}
	selectedWorkflowModules := workflowPlannerModules(modulesNamedInOrder(selectedNames, availableModules))
	if len(selectedWorkflowModules) > 1 {
		selectedTools = append(selectedTools, workflowPlannerTool(selectedWorkflowModules, selectedTools))
	}
	selectedTools = filterPendingGoogleAdsTools(selectedTools, session, executeByDefault)
	selectedAgentLabel := strings.Join(selection.Agents, ",")
	if selectedAgentLabel == "" {
		selectedAgentLabel = plannerAgentForModule(selection.Module)
	}
	argumentResponse, err := callInferencePlannerWithUsage(context.Background(), argumentPlanningInstructions,
		formatSessionInput(session, "Selected agents: "+selectedAgentLabel+". Selected module: "+selection.Module+". Later workflow modules, if any, are in order: "+strings.Join(selection.AdditionalModules, " → ")+". Use only the selected agents' tools; when complementary non-sequential capabilities are needed, return a tool call for each required capability. Selection reason: "+selection.Reason+".\nCurrent user request:\n"+*query), selectedTools, usage)
	if err != nil {
		return fmt.Errorf("plan %s arguments: %w", selection.Module, err)
	}
	steps, found, planErr := workflowPlanFromResponse(argumentResponse, workflowPlannerModules(modulesNamedInOrder(selectedNames, availableModules)))
	if planErr != nil {
		return planErr
	}
	if len(selection.AdditionalModules) > 0 && !found {
		return errors.New("inference router did not return the requested multi-step workflow plan")
	}
	if found {
		if len(selection.AdditionalModules) > 0 {
			if len(steps) != len(selectedNames) {
				return errors.New("workflow plan does not include every selected module")
			}
			for i := range selectedNames {
				if steps[i].Module != selectedNames[i] {
					return errors.New("workflow plan changed the selected module order")
				}
			}
		}
		if usage != nil {
			usage.workflowSteps = &steps
		}
		if execute {
			fmt.Fprintln(stderr, "Execution skipped: multi-step workflows must be submitted with a client using submitWorkflow(). Use --plan-only to print the workflow request.")
		}
		printReadableEvuaiPlan(stdout, stderr, map[string]any{"request": *query, "agents": selection.Agents, "workflow": steps}, usage)
		fmt.Fprintf(stdout, "Selected agents: %s\nSelected workflow: %s — %s\n", selectedAgentLabel, strings.Join(selectedNames, " → "), selection.Reason)
		if err := printWorkflowPlan(stdout, steps); err != nil {
			return err
		}
		return savePlannerSessionTurn(session, *query, "workflow", summarizeWorkflow(steps))
	}
	fmt.Fprintf(stdout, "Selected agents: %s\nSelected module: %s — %s\n", selectedAgentLabel, selection.Module, selection.Reason)
	if !execute {
		printReadableEvuaiPlan(stdout, stderr, map[string]any{"request": *query, "agents": selection.Agents, "module": selection.Module, "reason": selection.Reason, "suggestedCalls": argumentResponse.Output}, usage)
	}
	if execute {
		if err := executePlannerCalls(context.Background(), *query, argumentResponse, stdout, stderr, usage, session); err != nil {
			return err
		}
	} else if err := printPlannerResult(stdout, argumentResponse, session); err != nil {
		return err
	}
	return savePlannerSessionTurn(session, *query, selection.Module, summarizePlannerResponse(argumentResponse))
}

func printReadableEvuaiPlan(w, stderr io.Writer, plan any, usage *plannerUsageRecorder) {
	text, err := explainEvuaiPlanWithInference(context.Background(), plan, usage)
	if err != nil {
		fmt.Fprintf(stderr, "Note: readable plan summary unavailable; showing the original plan (%v).\n", err)
		return
	}
	fmt.Fprintf(w, "Readable summary:\n%s\n\n", text)
}

func filterPendingGoogleAdsTools(tools []plannerTool, session *plannerSession, enabled bool) []plannerTool {
	hasPending := enabled && session != nil && session.state.PendingGoogleAssets != nil
	filtered := make([]plannerTool, 0, len(tools))
	for _, tool := range tools {
		if hasPending && tool.Name == "upload_assets_to_google_ads" || !hasPending && (tool.Name == "upload_prepared_google_ads_assets" || tool.Name == "reject_prepared_google_ads_assets") {
			continue
		}
		filtered = append(filtered, tool)
	}
	return filtered
}

// inferenceReporting lists the ad and analytics sources the inference agent can
// report on.
var inferenceReporting = []struct{ module, function, hint string }{
	{"evumarketing", "run_google_marketing", " For a question about Google Ads accounts, campaigns, spend or performance, call run_google_marketing instead of generating text."},
	{"evumeta", "run_meta_ads", " For a question about Facebook or Instagram (Meta) ad accounts, campaigns, spend or performance, call run_meta_ads instead of generating text."},
	{"evulinkedin", "run_linkedin_ads", " For a question about LinkedIn ad accounts, campaigns, spend or performance, call run_linkedin_ads instead of generating text."},
	{"evutiktok", "run_tiktok_ads", " For a question about TikTok ad accounts, campaigns, spend or performance, call run_tiktok_ads instead of generating text."},
	{"evumsads", "run_msads", " For a question about Microsoft Advertising or Bing Ads accounts, campaigns, keywords, spend or performance, call run_msads instead of generating text."},
	{"evuanalytics", "run_google_analytics", " For a question about website or app traffic, visitors, page views, events or Google Analytics, call run_google_analytics instead of generating text."},
}

// withInferenceReporting lets the inference agent answer ads and analytics
// questions. It adds only the query functions, never the upload functions, and
// respects a --module restriction. The returned hint is added to the prompt.
func withInferenceReporting(tools []plannerTool, agents []string, allowed []plannerModule) ([]plannerTool, string, error) {
	inference := false
	for _, agent := range agents {
		inference = inference || strings.EqualFold(strings.TrimSpace(agent), "inference")
	}
	if !inference {
		return tools, "", nil
	}
	permitted := map[string]bool{}
	for _, module := range allowed {
		permitted[module.Name] = true
	}
	present := map[string]bool{}
	for _, tool := range tools {
		present[tool.Name] = true
	}
	hints := ""
	for _, ads := range inferenceReporting {
		if !permitted[ads.module] || present[ads.function] {
			continue // not allowed, or its own agent was selected too
		}
		loaded, err := loadPlannerTools(ads.module)
		if err != nil {
			return nil, "", err
		}
		for _, tool := range loaded {
			if tool.Name == ads.function {
				tools = append(tools, tool)
				hints += ads.hint
			}
		}
	}
	return tools, hints, nil
}

func modulesForPlannerAgent(agentName string, allowed []plannerModule) ([]plannerModule, error) {
	return modulesForPlannerAgents([]string{agentName}, allowed)
}

func modulesForPlannerAgents(agentNames []string, allowed []plannerModule) ([]plannerModule, error) {
	allowedSet := make(map[string]bool, len(allowed))
	for _, module := range allowed {
		allowedSet[module.Name] = true
	}
	agentSet := make(map[string]bool)
	seenAgents := make(map[string]bool)
	for _, agentName := range agentNames {
		name := strings.ToLower(strings.TrimSpace(agentName))
		if seenAgents[name] {
			continue
		}
		seenAgents[name] = true
		var selected *plannerAgent
		for i := range plannerAgents {
			if plannerAgents[i].Name == name {
				selected = &plannerAgents[i]
				break
			}
		}
		if selected == nil {
			return nil, fmt.Errorf("unknown agent %q; available agents: image, video, inference, damage, meta, linkedin, tiktok, msads, analytics, evumarketing", agentName)
		}
		for _, module := range selected.Modules {
			agentSet[module] = true
		}
	}
	var result []plannerModule
	for _, module := range plannerModules {
		if agentSet[module.Name] && allowedSet[module.Name] {
			result = append(result, module)
		}
	}
	if len(result) == 0 {
		return nil, fmt.Errorf("selected agents have no modules after applying --module")
	}
	return result, nil
}

func availableAgentNames(modules []plannerModule) []string {
	available := make(map[string]bool)
	for _, module := range modules {
		available[plannerAgentForModule(module.Name)] = true
	}
	var names []string
	for _, agent := range plannerAgents {
		if available[agent.Name] {
			names = append(names, agent.Name)
		}
	}
	return names
}

func plannerAgentDescriptions(modules []plannerModule) string {
	available := make(map[string]bool)
	for _, module := range modules {
		available[plannerAgentForModule(module.Name)] = true
	}
	var description strings.Builder
	for _, agent := range plannerAgents {
		if !available[agent.Name] {
			continue
		}
		fmt.Fprintf(&description, "- %s: %s\n", agent.Name, agent.Description)
		if agent.Name != "inference" {
			continue
		}
		registry, err := loadInferenceRegistry()
		if err != nil {
			fmt.Fprintf(&description, "  Capability registry unavailable: %v\n", err)
			continue
		}
		for _, capability := range registry.Capabilities {
			active, capabilityErr := inferenceCapabilityEnabled(capability.Name)
			if capabilityErr != nil || !active {
				continue
			}
			fmt.Fprintf(&description, "  Capability %s (task: %s): %s Inputs: %s. Settings: %s. ", capability.Name, capability.Task, capability.Description, strings.Join(capability.Inputs, ", "), strings.Join(capability.Settings, ", "))
			if isTextTask(capability.Task) {
				fmt.Fprintf(&description, "Limits: prompt=%d characters, max_tokens=%d. ", capability.Limits.PromptCharacters, capability.Limits.MaxTokens)
			} else if capability.Task == imageToVideoTask {
				fmt.Fprintf(&description, "Limits: prompt=%d characters, input image=%d bytes maximum, duration=%d-%d seconds. ", capability.Limits.PromptCharacters, capability.Limits.MaxInputBytes, minVideoDuration, maxVideoDuration)
			} else if capability.Task == "image-to-image" {
				fmt.Fprintf(&description, "Limits: prompt=%d characters, input image=%d bytes maximum. ", capability.Limits.PromptCharacters, capability.Limits.MaxInputBytes)
			} else {
				fmt.Fprintf(&description, "Limits: prompt=%d characters, dimensions=%d-%d in multiples of %d, max pixels=%d. ", capability.Limits.PromptCharacters, capability.Limits.MinDimension, capability.Limits.MaxDimension, capability.Limits.DimensionMultiple, capability.Limits.MaxPixels)
			}
			fmt.Fprintf(&description, "License notes: %s\n", capability.LicenseNotes)
		}
	}
	return description.String()
}

func plannerAgentForModule(module string) string {
	if module == "evuinference" {
		return "inference"
	}
	if module == "evudamage" {
		return "damage"
	}
	if module == "evumeta" {
		return "meta"
	}
	if module == "evulinkedin" {
		return "linkedin"
	}
	if module == "evutiktok" {
		return "tiktok"
	}
	if module == "evumsads" {
		return "msads"
	}
	if module == "evuanalytics" {
		return "analytics"
	}
	return agentForWorkflowModule(module)
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func plannerModuleNames(modules []plannerModule) string {
	names := make([]string, 0, len(modules))
	for _, module := range modules {
		names = append(names, module.Name)
	}
	return strings.Join(names, ",")
}

func hasPlannerFunctionCall(response plannerResponse) bool {
	for _, item := range response.Output {
		if item.Type == "function_call" {
			return true
		}
	}
	return false
}

func processHuggingFaceWithSession(session *plannerSession, query, model, token, routerNote string, stdout io.Writer) error {
	return processHuggingFaceWithSessionAndUsage(session, query, model, token, routerNote, stdout, nil)
}

func processHuggingFaceWithSessionAndUsage(session *plannerSession, query, model, token, routerNote string, stdout io.Writer, usage *plannerUsageRecorder) error {
	var captured bytes.Buffer
	if err := processByHuggingFaceWithUsage(query, model, token, routerNote, io.MultiWriter(stdout, &captured), usage); err != nil {
		return err
	}
	return savePlannerSessionTurn(session, query, "none", captured.String())
}

type moduleSelection struct {
	Module            string   `json:"module"`
	AdditionalModules []string `json:"additional_modules"`
	Agents            []string `json:"agents"`
	Reason            string   `json:"reason"`
}

func workflowPlannerModules(modules []plannerModule) []plannerModule {
	var result []plannerModule
	for _, module := range modules {
		if workflowModules[module.Name] {
			result = append(result, module)
		}
	}
	return result
}

func modulesNamedInOrder(names []string, available []plannerModule) []plannerModule {
	byName := make(map[string]plannerModule, len(available))
	for _, module := range available {
		byName[module.Name] = module
	}
	result := make([]plannerModule, 0, len(names))
	for _, name := range names {
		if module, ok := byName[name]; ok {
			result = append(result, module)
		}
	}
	return result
}

func selectPlannerModules(moduleList string) ([]plannerModule, error) {
	wanted := map[string]bool{}
	if strings.TrimSpace(moduleList) != "" {
		for _, name := range strings.Split(moduleList, ",") {
			name = strings.TrimSpace(name)
			if name == "" {
				return nil, errors.New("--module contains an empty module name")
			}
			wanted[name] = true
		}
	}
	var selected []plannerModule
	for _, module := range plannerModules {
		if module.Name == "evuinference" {
			enabled, err := anyInferenceCapabilityEnabled()
			if err != nil {
				return nil, err
			}
			if !enabled {
				continue
			}
		}
		if len(wanted) == 0 || wanted[module.Name] {
			selected = append(selected, module)
			delete(wanted, module.Name)
		}
	}
	for name := range wanted {
		return nil, fmt.Errorf("unknown module %q", name)
	}
	if len(selected) == 0 {
		return nil, errors.New("no modules are available")
	}
	return selected, nil
}

func moduleSelectorTool(moduleNames, agentNames []string) plannerTool {
	moduleEnums := append(append([]string(nil), moduleNames...), "none")
	workflowEnums := make([]string, 0, len(moduleNames))
	for _, name := range moduleNames {
		if workflowModules[name] {
			workflowEnums = append(workflowEnums, name)
		}
	}
	workflowItemSchema := map[string]any{"type": "string"}
	if len(workflowEnums) > 0 {
		workflowItemSchema["enum"] = workflowEnums
	}
	parameters, _ := json.Marshal(map[string]any{
		"type": "object",
		"properties": map[string]any{
			"module": map[string]any{"type": "string", "enum": moduleEnums},
			"agents": map[string]any{"type": "array", "items": map[string]any{"type": "string", "enum": agentNames}, "description": "All agents required for the request. Include inference when one of its listed capabilities is needed alongside image or video work."},
			"additional_modules": map[string]any{
				"type": "array", "items": workflowItemSchema,
				"description": "Later compatible workflow modules in execution order. Empty for a single-module task.",
			},
			"reason": map[string]any{"type": "string"},
		},
		"required":             []string{"module", "agents", "additional_modules", "reason"},
		"additionalProperties": false,
	})
	return plannerTool{
		Type: "function", Name: "select_evuedit_module",
		Description: "Select all agents required, including inference as an optional capability agent, then select one module or a compatible sequential image/video workflow. Choose none if no module fits.",
		Parameters:  parameters, Strict: true,
	}
}

func selectedModule(response plannerResponse, available []plannerModule) (moduleSelection, bool, error) {
	for _, item := range response.Output {
		if item.Type != "function_call" || item.Name != "select_evuedit_module" {
			continue
		}
		var selection moduleSelection
		if err := json.Unmarshal([]byte(item.Arguments), &selection); err != nil {
			return moduleSelection{}, false, fmt.Errorf("decode module selection: %w", err)
		}
		if selection.Module != "none" {
			valid := false
			for _, module := range available {
				if module.Name == selection.Module {
					valid = true
					break
				}
			}
			if !valid {
				return moduleSelection{}, false, fmt.Errorf("model selected invalid module %q", selection.Module)
			}
		} else if len(selection.AdditionalModules) != 0 {
			return moduleSelection{}, false, errors.New("model selected additional modules without a first module")
		}
		if selection.Module != "none" && len(selection.Agents) == 0 {
			return moduleSelection{}, false, errors.New("model selected a module without identifying its agent")
		}
		seenAgents := make(map[string]bool, len(selection.Agents))
		for _, name := range selection.Agents {
			if seenAgents[name] {
				return moduleSelection{}, false, fmt.Errorf("model selected duplicate agent %q", name)
			}
			if !containsString(availableAgentNames(available), name) {
				return moduleSelection{}, false, fmt.Errorf("model selected unavailable agent %q", name)
			}
			seenAgents[name] = true
		}
		if selection.Module != "none" && !seenAgents[plannerAgentForModule(selection.Module)] {
			return moduleSelection{}, false, fmt.Errorf("selected agents do not include owner %q of module %q", plannerAgentForModule(selection.Module), selection.Module)
		}
		if len(selection.AdditionalModules) >= maxWorkflowSteps {
			return moduleSelection{}, false, fmt.Errorf("module selection exceeds the %d-step workflow limit", maxWorkflowSteps)
		}
		seen := map[string]bool{selection.Module: true}
		for _, name := range selection.AdditionalModules {
			if !workflowModules[name] {
				return moduleSelection{}, false, fmt.Errorf("model selected unsupported workflow module %q", name)
			}
			if seen[name] {
				return moduleSelection{}, false, fmt.Errorf("model selected duplicate workflow module %q", name)
			}
			valid := false
			for _, module := range available {
				if module.Name == name {
					valid = true
					break
				}
			}
			if !valid {
				return moduleSelection{}, false, fmt.Errorf("model selected unavailable workflow module %q", name)
			}
			if len(selection.Agents) > 0 && !seenAgents[plannerAgentForModule(name)] {
				return moduleSelection{}, false, fmt.Errorf("selected agents do not include owner %q of module %q", plannerAgentForModule(name), name)
			}
			seen[name] = true
		}
		if len(selection.AdditionalModules) > 0 && !workflowModules[selection.Module] {
			return moduleSelection{}, false, fmt.Errorf("module %q cannot start a workflow", selection.Module)
		}
		return selection, true, nil
	}
	return moduleSelection{}, false, nil
}

func workflowPlannerTool(modules []plannerModule, moduleTools []plannerTool) plannerTool {
	moduleNames := make([]string, 0, len(modules))
	var description strings.Builder
	description.WriteString("Create an ordered multi-agent workflow. Each step identifies its agent and module, consumes the uploaded input or the previous step's output, and uses the module's complete arguments object as JSON text. Use only these modules and only connect compatible image/video outputs. Server-managed file and output fields must be null. Auxiliary upload fields such as foreground, logo, content_file, and profile_lut must be null. For preset applied to evumotion output, set input_profile to rec709 because workflow jobs cannot upload a Samsung Log LUT.")
	for _, module := range modules {
		moduleNames = append(moduleNames, module.Name)
		fmt.Fprintf(&description, "\nAgent %s, module %s: %s", agentForWorkflowModule(module.Name), module.Name, module.Description)
		for _, definition := range moduleTools {
			if strings.HasPrefix(definition.Name, workflowToolPrefix(module.Name)) {
				encoded, _ := json.Marshal(definition.Parameters)
				fmt.Fprintf(&description, "\nTool %s: %s Schema: %s", definition.Name, definition.Description, encoded)
			}
		}
	}
	parameters, _ := json.Marshal(map[string]any{
		"type": "object",
		"properties": map[string]any{
			"steps": map[string]any{
				"type": "array",
				"items": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"agent":     map[string]any{"type": "string", "enum": []string{"image", "video"}},
						"module":    map[string]any{"type": "string", "enum": moduleNames},
						"inputFrom": map[string]any{"type": "string", "enum": []string{"input", "previous"}},
						"arguments": map[string]any{"type": "string", "description": "A JSON object satisfying this module's function schema."},
					},
					"required":             []string{"agent", "module", "inputFrom", "arguments"},
					"additionalProperties": false,
				},
			},
		},
		"required":             []string{"steps"},
		"additionalProperties": false,
	})
	return plannerTool{
		Type: "function", Name: "create_evuedit_workflow", Description: description.String(),
		Parameters: parameters, Strict: true,
	}
}

func workflowToolPrefix(module string) string {
	prefixes := map[string]string{
		"evubgrm":      "remove_image_background",
		"evufilters":   "run_image_filters",
		"evuthumb":     "run_thumbnail",
		"evuads":       "run_google_ads_assets",
		"evumarketing": "run_google_marketing",
		"evumotion":    "run_motion_video",
		"preset":       "run_video_preset",
	}
	return prefixes[module]
}

func workflowPlanFromResponse(response plannerResponse, allowed []plannerModule) ([]workflowStepSpec, bool, error) {
	allowedModules := make(map[string]bool, len(allowed))
	for _, module := range allowed {
		allowedModules[module.Name] = true
	}
	for _, item := range response.Output {
		if item.Type != "function_call" || item.Name != "create_evuedit_workflow" {
			continue
		}
		var arguments struct {
			Steps []struct {
				Agent     string `json:"agent"`
				Module    string `json:"module"`
				InputFrom string `json:"inputFrom"`
				Arguments string `json:"arguments"`
			} `json:"steps"`
		}
		if err := json.Unmarshal([]byte(item.Arguments), &arguments); err != nil {
			return nil, true, fmt.Errorf("decode workflow plan: %w", err)
		}
		if len(arguments.Steps) < 2 || len(arguments.Steps) > maxWorkflowSteps {
			return nil, true, fmt.Errorf("workflow plan must contain between 2 and %d steps", maxWorkflowSteps)
		}
		steps := make([]workflowStepSpec, 0, len(arguments.Steps))
		previousOutputKind := ""
		for index, step := range arguments.Steps {
			if !allowedModules[step.Module] || !workflowModules[step.Module] {
				return nil, true, fmt.Errorf("workflow plan contains unavailable module %q", step.Module)
			}
			if expectedAgent := agentForWorkflowModule(step.Module); step.Agent != expectedAgent {
				return nil, true, fmt.Errorf("workflow step %d module %q must use the %q agent", index+1, step.Module, expectedAgent)
			}
			if index > 0 && workflowModuleInputKind(step.Module) != previousOutputKind {
				return nil, true, fmt.Errorf("workflow step %d module %q cannot consume the previous %s output", index+1, step.Module, previousOutputKind)
			}
			wantInput := "previous"
			if index == 0 {
				wantInput = "input"
			}
			if step.InputFrom != wantInput {
				return nil, true, fmt.Errorf("workflow step %d inputFrom must be %q", index+1, wantInput)
			}
			var values map[string]json.RawMessage
			if err := json.Unmarshal([]byte(step.Arguments), &values); err != nil || values == nil {
				return nil, true, fmt.Errorf("workflow step %d arguments must be a JSON object", index+1)
			}
			definitions, err := loadPlannerTools(step.Module)
			if err != nil {
				return nil, true, err
			}
			definitionFound := false
			for _, definition := range definitions {
				if strings.HasPrefix(definition.Name, workflowToolPrefix(step.Module)) {
					if err := validateWorkflowArguments(definition, values, index+1); err != nil {
						return nil, true, err
					}
					definitionFound = true
					break
				}
			}
			if !definitionFound {
				return nil, true, fmt.Errorf("workflow step %d has no tool schema for module %q", index+1, step.Module)
			}
			if step.Module == "evufilters" {
				var filter string
				_ = json.Unmarshal(values["filter"], &filter)
				if filter == "all" {
					return nil, true, errors.New("filter=all cannot be used in a workflow because it creates multiple outputs")
				}
			}
			steps = append(steps, workflowStepSpec{Agent: step.Agent, Module: step.Module, InputFrom: step.InputFrom, Arguments: values})
			previousOutputKind = workflowModuleOutputKind(step.Module)
		}
		return steps, true, nil
	}
	return nil, false, nil
}

func printWorkflowPlan(w io.Writer, steps []workflowStepSpec) error {
	encoded, err := json.MarshalIndent(map[string]any{"module": workflowModuleName, "steps": steps}, "", "  ")
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "Workflow request body for client.submitWorkflow():\n%s\n", encoded)
	return err
}

func summarizeWorkflow(steps []workflowStepSpec) string {
	modules := make([]string, 0, len(steps))
	for _, step := range steps {
		modules = append(modules, step.Module)
	}
	return strings.Join(modules, " -> ")
}

func printPlannerResult(w io.Writer, result plannerResponse, sessions ...*plannerSession) error {
	var session *plannerSession
	if len(sessions) > 0 {
		session = sessions[0]
	}
	printed := false
	for _, item := range result.Output {
		if item.Type != "function_call" {
			continue
		}
		if err := printSuggestion(w, item, session); err != nil {
			return err
		}
		printed = true
	}
	if !printed {
		message := responseText(result)
		if message == "" {
			message = "The selected module could not prepare a command from this request."
		}
		fmt.Fprintln(w, message)
	}
	return nil
}

func responseText(result plannerResponse) string {
	message := strings.TrimSpace(result.OutputText)
	if message != "" {
		return message
	}
	var parts []string
	for _, item := range result.Output {
		for _, content := range item.Content {
			if content.Type == "output_text" || content.Type == "text" {
				parts = append(parts, content.Text)
			}
		}
	}
	return strings.TrimSpace(strings.Join(parts, "\n"))
}

func loadPlannerTools(moduleList string) ([]plannerTool, error) {
	entries, err := plannerSchemas.ReadDir("tools")
	if err != nil {
		return nil, fmt.Errorf("list embedded module schemas: %w", err)
	}
	wanted := map[string]bool{}
	if strings.TrimSpace(moduleList) != "" {
		for _, name := range strings.Split(moduleList, ",") {
			name = strings.TrimSpace(name)
			if name == "" {
				return nil, errors.New("--module contains an empty module name")
			}
			wanted[name] = true
		}
	}
	var tools []plannerTool
	found := map[string]bool{}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		module := entry.Name()
		if len(wanted) > 0 && !wanted[module] {
			continue
		}
		if module == "evuinference" {
			enabled, err := anyInferenceCapabilityEnabled()
			if err != nil {
				return nil, err
			}
			if !enabled {
				continue
			}
		}
		data, err := plannerSchemas.ReadFile(path.Join("tools", module, "tools.json"))
		if err != nil {
			return nil, fmt.Errorf("read %s schema: %w", module, err)
		}
		var definitions []plannerTool
		if err := json.Unmarshal(data, &definitions); err != nil {
			return nil, fmt.Errorf("parse %s schema: %w", module, err)
		}
		moduleToolCount := 0
		for _, definition := range definitions {
			if module == "evuinference" {
				enabled, err := inferenceCapabilityEnabled(definition.Name)
				if err != nil {
					return nil, err
				}
				if !enabled {
					continue
				}
			}
			tools = append(tools, definition)
			moduleToolCount++
		}
		if module != "evuinference" || moduleToolCount > 0 {
			found[module] = true
		}
	}
	for module := range wanted {
		if !found[module] {
			if module == "evuinference" {
				return nil, errors.New("no enabled inference capabilities are available")
			}
			return nil, fmt.Errorf("unknown module %q", module)
		}
	}
	if len(tools) == 0 {
		return nil, errors.New("no module schemas are available")
	}
	return tools, nil
}

func printSuggestion(w io.Writer, call plannerOutput, sessions ...*plannerSession) error {
	module, _, command, pretty, err := plannerCommand(call)
	if err != nil {
		return err
	}
	if len(sessions) > 0 && sessions[0] != nil && sessions[0].state.PendingGoogleAssets != nil && (call.Name == "upload_prepared_google_ads_assets" || call.Name == "reject_prepared_google_ads_assets") {
		command += " --session " + shellQuote(sessions[0].name)
	}
	fmt.Fprintf(w, "Suggested agent: %s\nSuggested module: %s\nArguments:\n%s\nSuggested command:\n%s\n", plannerAgentForModule(module), module, pretty, command)
	return nil
}

func plannerCommand(call plannerOutput) (string, []string, string, string, error) {
	var args map[string]any
	if err := json.Unmarshal([]byte(call.Arguments), &args); err != nil {
		return "", nil, "", "", fmt.Errorf("decode arguments for %s: %w", call.Name, err)
	}
	module := ""
	for _, candidate := range []string{"preset", "evufilters", "evubgrm", "evuthumb", "evumotion", "evuads", "evumarketing", "evudamage", "evumeta", "evulinkedin", "evutiktok", "evumsads", "evuanalytics", "evuinference"} {
		isInferenceTool := candidate == "evuinference" && (strings.Contains(call.Name, "generate_image") || strings.Contains(call.Name, "generate_text") || strings.Contains(call.Name, "image_to_image") || strings.Contains(call.Name, "image_to_video") || strings.Contains(call.Name, "analyze_text") || strings.Contains(call.Name, "read_image"))
		isGoogleAdsTool := candidate == "evumarketing" && (call.Name == "upload_assets_to_google_ads" || call.Name == "upload_prepared_google_ads_assets" || call.Name == "reject_prepared_google_ads_assets")
		if isInferenceTool || isGoogleAdsTool || candidate != "evuinference" && strings.Contains(call.Name, map[string]string{"preset": "preset", "evufilters": "image_filters", "evubgrm": "remove_image_background", "evuthumb": "thumbnail", "evumotion": "motion_video", "evuads": "google_ads", "evumarketing": "google_marketing", "evudamage": "detect_vehicle_damage", "evumeta": "meta_ads", "evulinkedin": "linkedin_ads", "evutiktok": "tiktok_ads", "evumsads": "msads", "evuanalytics": "google_analytics"}[candidate]) {
			module = candidate
			break
		}
	}
	if module == "" {
		return "", nil, "", "", fmt.Errorf("API returned an unknown module tool %q", call.Name)
	}
	pretty, err := json.MarshalIndent(args, "", "  ")
	if err != nil {
		return "", nil, "", "", fmt.Errorf("format tool arguments: %w", err)
	}
	keys := make([]string, 0, len(args))
	for key := range args {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	commandArgs := []string{"--module", module}
	commandParts := []string{"evuedit", "--module", module}
	forcedAction := map[string]string{
		"upload_assets_to_google_ads":       "generate_and_upload_assets",
		"upload_prepared_google_ads_assets": "upload_prepared_assets",
		"reject_prepared_google_ads_assets": "reject_prepared_assets",
	}[call.Name]
	if forcedAction != "" {
		commandArgs = append(commandArgs, "--action", forcedAction)
		commandParts = append(commandParts, "--action", forcedAction)
	}
	for _, key := range keys {
		value := args[key]
		if value == nil {
			continue
		}
		flag := "--" + strings.ReplaceAll(key, "_", "-")
		switch typed := value.(type) {
		case bool:
			commandArgs = append(commandArgs, flag+"="+fmt.Sprint(typed))
			commandParts = append(commandParts, flag+"="+fmt.Sprint(typed))
		case string:
			commandArgs = append(commandArgs, flag, typed)
			commandParts = append(commandParts, flag, shellQuote(typed))
		default:
			encoded, err := json.Marshal(typed)
			if err != nil {
				return "", nil, "", "", fmt.Errorf("format %s argument: %w", key, err)
			}
			commandArgs = append(commandArgs, flag, string(encoded))
			commandParts = append(commandParts, flag, shellQuote(string(encoded)))
		}
	}
	return module, commandArgs, strings.Join(commandParts, " "), string(pretty), nil
}

func executePlannerCalls(ctx context.Context, query string, response plannerResponse, stdout, stderr io.Writer, usage *plannerUsageRecorder, session *plannerSession) error {
	executed := false
	for _, call := range response.Output {
		if call.Type != "function_call" {
			continue
		}
		executed = true
		module, args, command, _, err := plannerCommand(call)
		if err != nil {
			return err
		}
		if module == "evuads" && session != nil && session.state.PendingGoogleAssets != nil {
			return errors.New("a Google Ads asset batch is already pending in this session; upload it or reject it before generating another batch")
		}
		if call.Name == "upload_prepared_google_ads_assets" || call.Name == "reject_prepared_google_ads_assets" {
			if session == nil || session.state.PendingGoogleAssets == nil {
				return errors.New("this Google Ads action needs a pending asset batch; use the same --session used to prepare the assets")
			}
			args = append(args, "--session", session.name)
			command += " --session " + shellQuote(session.name)
		}
		if _, err := fmt.Fprintf(stderr, "Executing command: %s\n", command); err != nil {
			return err
		}
		var moduleOutput, moduleDiagnostics bytes.Buffer
		executionErr := runContext(ctx, args, &moduleOutput, io.MultiWriter(stderr, &moduleDiagnostics))
		if executionErr == nil && module == "evuads" && session != nil {
			batch, batchErr := pendingGoogleAdsBatchFromExecution(call, moduleOutput.String())
			if batchErr != nil {
				executionErr = fmt.Errorf("record pending Google Ads assets: %w", batchErr)
			} else {
				session.state.PendingGoogleAssets = batch
			}
		}
		if session != nil && (call.Name == "upload_prepared_google_ads_assets" || call.Name == "reject_prepared_google_ads_assets") {
			if refreshed, refreshErr := loadPlannerSession(session.name); refreshErr == nil {
				session.state = refreshed.state
			}
		}
		if moduleOutput.Len() > 0 || executionErr != nil {
			result := map[string]any{
				"request": query, "module": module, "command": command,
				"output": moduleOutput.String(), "diagnostics": moduleDiagnostics.String(),
			}
			if strings.Contains(call.Name, "generate_text") || strings.Contains(call.Name, "analyze_text") || strings.Contains(call.Name, "read_image") {
				if generatedText, textErr := readGeneratedText(call); textErr == nil {
					result["generatedText"] = generatedText
				} else {
					fmt.Fprintf(stderr, "Note: could not read generated text for the readable response: %v\n", textErr)
				}
			}
			if executionErr != nil {
				result["executionError"] = executionErr.Error()
			}
			readable, formatErr := explainEvuaiExecutionWithInference(ctx, result, usage)
			if formatErr != nil {
				fmt.Fprintf(stderr, "Note: readable execution response unavailable; showing the original module output (%v).\n", formatErr)
			} else if _, err := fmt.Fprintf(stdout, "Readable response:\n%s\n\n", readable); err != nil {
				return err
			}
			if moduleOutput.Len() > 0 {
				if _, err := fmt.Fprintf(stdout, "Module output:\n%s", moduleOutput.String()); err != nil {
					return err
				}
				if !strings.HasSuffix(moduleOutput.String(), "\n") {
					if _, err := fmt.Fprintln(stdout); err != nil {
						return err
					}
				}
			}
		}
		if executionErr == nil && module == "evuads" {
			if session != nil && session.state.PendingGoogleAssets != nil {
				fmt.Fprintf(stdout, "Pending Google Ads batch saved in session %q. Next, ask to upload/submit it, or reject it to delete these local files and request a new brief.\n", session.name)
			} else if session == nil {
				fmt.Fprintln(stdout, "To upload or reject this batch in a later evuai call, prepare it with --session <name>.")
			}
		}
		if executionErr != nil {
			return fmt.Errorf("execute suggested command %q: %w", command, executionErr)
		}
	}
	if !executed {
		return printPlannerResult(stdout, response, session)
	}
	return nil
}

func pendingGoogleAdsBatchFromExecution(call plannerOutput, output string) (*pendingGoogleAdsAssets, error) {
	var args struct {
		File      string `json:"file"`
		Logo      string `json:"logo"`
		AdType    string `json:"adtype"`
		Fit       string `json:"fit"`
		Padding   string `json:"padding"`
		OutputDir string `json:"output_dir"`
	}
	if err := json.Unmarshal([]byte(call.Arguments), &args); err != nil {
		return nil, fmt.Errorf("decode generated asset arguments: %w", err)
	}
	if args.File == "" || args.AdType == "" {
		return nil, errors.New("asset generation omitted its source file or ad type")
	}
	inputFile, err := filepath.Abs(args.File)
	if err != nil {
		return nil, err
	}
	outputDir := args.OutputDir
	if outputDir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, err
		}
		outputDir = filepath.Join(home, "evueditout")
	}
	outputDir, err = filepath.Abs(outputDir)
	if err != nil {
		return nil, err
	}
	files := make([]string, 0)
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "Wrote ") {
			continue
		}
		file, err := filepath.Abs(strings.TrimSpace(strings.TrimPrefix(line, "Wrote ")))
		if err != nil {
			return nil, err
		}
		if filepath.Dir(file) != outputDir {
			return nil, fmt.Errorf("generated asset %q is outside output directory %q", file, outputDir)
		}
		info, err := os.Lstat(file)
		if err != nil || !info.Mode().IsRegular() {
			return nil, fmt.Errorf("generated asset %q is not a regular file", file)
		}
		files = append(files, file)
	}
	if len(files) == 0 {
		return nil, errors.New("module output did not include generated asset filenames")
	}
	logo := ""
	if args.Logo != "" {
		logo, err = filepath.Abs(args.Logo)
		if err != nil {
			return nil, err
		}
	}
	return &pendingGoogleAdsAssets{SourceFile: inputFile, LogoFile: logo, AdType: args.AdType, Fit: args.Fit, Padding: args.Padding, OutputDir: outputDir, Files: files}, nil
}

func readGeneratedText(call plannerOutput) (string, error) {
	var args struct {
		Output string `json:"output"`
	}
	if err := json.Unmarshal([]byte(call.Arguments), &args); err != nil {
		return "", err
	}
	if !safeInferenceFilename(args.Output) || strings.ToLower(filepath.Ext(args.Output)) != ".txt" {
		return "", errors.New("tool call has no safe generated text filename")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	path := filepath.Join(home, "evueditout", args.Output)
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'"
}
