import { EventEmitter } from 'node:events';

export interface ClientOptions {
  baseURL: string;
  /** Client token for normal API calls. Use adminToken for token-management calls. */
  token?: string;
  /** Server admin credential. Keep this on your backend; never expose it in browser code. */
  adminToken?: string;
  /** Planner wait timeout in milliseconds; defaults to five minutes. */
  timeout?: number;
  fetchImpl?: typeof fetch;
}

export interface CreateTokenOptions {
  name: string;
  /** Token lifetime in seconds (60 seconds through 10 years). */
  expiresIn?: number;
  /** Absolute expiry timestamp in RFC3339/ISO 8601 format. */
  expiresAt?: string | Date;
  /** Maximum inference jobs for this client token per UTC day (100–1,000,000). Defaults to the server setting. */
  inferenceDailyLimit?: number;
}

export interface ClientToken {
  id: string;
  name: string;
  inferenceDailyLimit: number;
  createdAt: string;
  expiresAt: string;
  revokedAt?: string;
  /** Only returned once, by createToken(). */
  token?: string;
}

export interface CreatedClientToken extends ClientToken {
  token: string;
}

export interface ProviderTokenStats {
  queries: number;
  requests: number;
  inputTokens: number;
  outputTokens: number;
}

export interface HuggingFaceTokenStats {
  fallbackQueries: number;
  fallbackRequests: number;
  inputTokens: number;
  outputTokens: number;
  imageInferenceRequests: number;
  textGenerationRequests: number;
}

export interface TokenUsageStats {
  queries: number;
  openai: ProviderTokenStats;
  huggingFace: HuggingFaceTokenStats;
}

export interface TokenStatsResponse {
  scope: 'since_server_start';
  principalId: string;
  startedAt: string;
  stats: TokenUsageStats;
}

export interface SubmitJobOptions {
  /** One end user's Google or Meta account. Server admin token only; never stored. */
  credentials?:
    | { googleAds: { accessToken: string; customerId: string } }
    | { googleAnalytics: { accessToken: string; propertyId?: string } }
    | { metaAds: { accessToken: string; accountId?: string } };
  module: string;
  options?: Record<string, unknown>;
  files?: Record<string, string | { path: string; filename?: string } | { data: Buffer | Uint8Array; filename: string }>;
  signal?: AbortSignal;
}

export interface WorkflowStep {
  agent: 'image' | 'video';
  module: 'evubgrm' | 'evufilters' | 'evuthumb' | 'evumotion' | 'preset';
  /** First step uses input; subsequent steps consume the immediately previous step's output. */
  inputFrom: 'input' | 'previous';
  arguments: Record<string, unknown>;
}

export interface SubmitWorkflowOptions {
  steps: WorkflowStep[];
  files: Record<string, string | { path: string; filename?: string } | { data: Buffer | Uint8Array; filename: string }>;
  signal?: AbortSignal;
}

export interface PlanOptions {
  query: string;
  /** Active client token to attribute planner usage to. Accepted only when this client uses adminToken. */
  userToken?: string;
  /** Optional caller-chosen conversation key, for example "campaign-42". */
  session?: string;
  /** Restrict planning to one agent. Omit to let OpenAI identify the agent. */
  agent?: 'image' | 'video' | 'inference' | 'damage' | 'meta' | 'linkedin' | 'tiktok' | 'msads';
  /** Optional set of agents to consider. Accepts an array or comma-separated string; omit to let OpenAI choose. */
  agents?: Array<'image' | 'video' | 'inference' | 'damage' | 'meta' | 'linkedin' | 'tiktok' | 'msads'> | string;
  modules?: string;
  model?: string;
  timeout?: number;
  signal?: AbortSignal;
}

export interface PlanResult {
  requestId: string;
  output: string;
  /** Agents OpenAI selected for the request, including inference when needed. */
  agents?: Array<'image' | 'video' | 'inference' | 'damage' | 'meta' | 'linkedin' | 'tiktok' | 'msads'>;
  /** Ordered image/video workflow plan when the request needs multiple modules. */
  steps?: WorkflowStep[];
}

export interface SuggestionTool {
  type: 'function';
  name: string;
  description: string;
  parameters: Record<string, unknown>;
  strict: true;
}

export interface ToolSuggestion {
  name: string;
  arguments: Record<string, unknown>;
}

export interface SuggestToolsOptions {
  query: string;
  agentDescription: string;
  tools: SuggestionTool[];
  timeout?: number;
  signal?: AbortSignal;
}

export interface SuggestToolsResult {
  requestId: string;
  suggestions: ToolSuggestion[];
  output: string;
}

export interface JobSnapshot {
  id: string;
  module: string;
  state: 'queued' | 'running' | 'succeeded' | 'failed' | 'canceled';
  createdAt: string;
  startedAt?: string;
  finishedAt?: string;
  cancelRequested?: boolean;
  error?: string;
  resultFiles?: string[];
  /** Generated image file name to its public Bunny CDN URL, when CDN publishing is configured. */
  resultUrls?: Record<string, string>;
}

export interface JobResponseFile {
  name: string;
  /** Bunny CDN URL when configured; otherwise an authenticated server download URL. */
  url: string;
  mediaType: string;
  size: number;
}

export interface JobResponse {
  jobId: string;
  /** Human-readable answer or generated-file links. */
  answer: string;
  /** Parsed JSON when the output is JSON, raw text otherwise, or file metadata for media outputs. */
  rawData: unknown;
  files: JobResponseFile[];
  /** The response is one-time and expires at this time, at most one minute after job completion. */
  expiresAt: string;
}

export interface JobEvent {
  id: number;
  jobId: string;
  type: string;
  at: string;
  state?: string;
  message?: string;
  stepIndex?: number;
  stepId?: string;
  agent?: 'image' | 'video';
  module?: string;
}

export interface WatchOptions {
  after?: number;
  reconnect?: boolean;
  maxReconnectDelay?: number;
}

export interface WaitOptions {
  pollInterval?: number;
  timeout?: number;
  signal?: AbortSignal;
}

export interface DownloadOptions {
  outputPath?: string;
  signal?: AbortSignal;
}

export interface ResponseOptions {
  signal?: AbortSignal;
}

export type NodeCallback<T> = (error: Error | null, value?: T) => void;

export class EvueditAPIError extends Error {
  status?: number;
  code?: string;
  body?: unknown;
}

export class EvueditEventStream extends EventEmitter {
  lastEventId: number;
  close(): void;
  on(event: 'open' | 'close', listener: () => void): this;
  on(event: 'event' | 'progress' | 'completed' | 'failed' | 'canceled', listener: (event: JobEvent) => void): this;
  on(event: 'connectionError', listener: (error: Error) => void): this;
}

export class EvueditJob {
  id: string;
  module: string;
  snapshot: JobSnapshot;
  refresh(callback?: NodeCallback<JobSnapshot>): Promise<JobSnapshot> | void;
  cancel(callback?: NodeCallback<JobSnapshot>): Promise<JobSnapshot> | void;
  watch(options?: WatchOptions): EvueditEventStream;
  wait(options?: WaitOptions, callback?: NodeCallback<JobSnapshot>): Promise<JobSnapshot> | void;
  getResponse(options?: ResponseOptions, callback?: NodeCallback<JobResponse>): Promise<JobResponse> | void;
  downloadResult(options?: DownloadOptions, callback?: NodeCallback<JobResponse | string>): Promise<JobResponse | string> | void;
  downloadFile(fileName: string, options?: DownloadOptions, callback?: NodeCallback<Buffer | string>): Promise<Buffer | string> | void;
}

export class EvueditClient {
  constructor(options: ClientOptions);
  health(callback?: NodeCallback<Record<string, unknown>>): Promise<Record<string, unknown>> | void;
  capabilities(callback?: NodeCallback<Record<string, unknown>>): Promise<Record<string, unknown>> | void;
  stats(callback?: NodeCallback<TokenStatsResponse>): Promise<TokenStatsResponse> | void;
  tokenStats(tokenId: string, callback?: NodeCallback<TokenStatsResponse>): Promise<TokenStatsResponse> | void;
  createToken(options: CreateTokenOptions, callback?: NodeCallback<CreatedClientToken>): Promise<CreatedClientToken> | void;
  listTokens(callback?: NodeCallback<{ tokens: ClientToken[] }>): Promise<{ tokens: ClientToken[] }> | void;
  revokeToken(tokenId: string, callback?: NodeCallback<ClientToken>): Promise<ClientToken> | void;
  setTokenInferenceLimit(tokenId: string, inferenceDailyLimit: number, callback?: NodeCallback<ClientToken>): Promise<ClientToken> | void;
  plan(options: PlanOptions, callback?: NodeCallback<PlanResult>): Promise<PlanResult> | void;
  /** Suggests caller-defined function calls through OpenAI only; never executes them. */
  suggestTools(options: SuggestToolsOptions, callback?: NodeCallback<SuggestToolsResult>): Promise<SuggestToolsResult> | void;
  readonly supportsJobCredentials: boolean;
  submitJob(options: SubmitJobOptions, callback?: NodeCallback<EvueditJob>): Promise<EvueditJob> | void;
  submitWorkflow(options: SubmitWorkflowOptions, callback?: NodeCallback<EvueditJob>): Promise<EvueditJob> | void;
  getResponse(jobId: string, options?: ResponseOptions, callback?: NodeCallback<JobResponse>): Promise<JobResponse> | void;
  downloadFile(jobId: string, fileName: string, options?: DownloadOptions, callback?: NodeCallback<Buffer | string>): Promise<Buffer | string> | void;
}
