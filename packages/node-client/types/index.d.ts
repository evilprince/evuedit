import { EventEmitter } from 'node:events';

export interface ClientOptions {
  baseURL: string;
  token: string;
  timeout?: number;
  fetchImpl?: typeof fetch;
}

export interface SubmitJobOptions {
  module: string;
  options?: Record<string, unknown>;
  files: Record<string, string | { path: string; filename?: string } | { data: Buffer | Uint8Array; filename: string }>;
  signal?: AbortSignal;
}

export interface PlanOptions {
  query: string;
  /** Optional caller-chosen conversation key, for example "campaign-42". */
  session?: string;
  modules?: string;
  model?: string;
  timeout?: number;
  signal?: AbortSignal;
}

export interface PlanResult {
  requestId: string;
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
}

export interface JobEvent {
  id: number;
  jobId: string;
  type: string;
  at: string;
  state?: string;
  message?: string;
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
  downloadResult(options?: DownloadOptions, callback?: NodeCallback<Buffer | string>): Promise<Buffer | string> | void;
}

export class EvueditClient {
  constructor(options: ClientOptions);
  health(callback?: NodeCallback<Record<string, unknown>>): Promise<Record<string, unknown>> | void;
  capabilities(callback?: NodeCallback<Record<string, unknown>>): Promise<Record<string, unknown>> | void;
  plan(options: PlanOptions, callback?: NodeCallback<PlanResult>): Promise<PlanResult> | void;
  submitJob(options: SubmitJobOptions, callback?: NodeCallback<EvueditJob>): Promise<EvueditJob> | void;
}
