import { EventEmitter } from 'node:events';
import { randomUUID } from 'node:crypto';
import { createReadStream } from 'node:fs';
import { writeFile } from 'node:fs/promises';
import { basename } from 'node:path';
import http from 'node:http';
import https from 'node:https';
import FormData from 'form-data';
import WebSocket from 'ws';

export class EvueditAPIError extends Error {
  constructor(message, { status, code, body } = {}) {
    super(message);
    this.name = 'EvueditAPIError';
    this.status = status;
    this.code = code;
    this.body = body;
  }
}

function withCallback(promise, callback) {
  if (typeof callback !== 'function') return promise;
  promise.then((value) => callback(null, value), (error) => callback(error));
  return undefined;
}

function terminalEvent(event) {
  return ['succeeded', 'failed', 'canceled'].includes(event?.type);
}

function terminalState(state) {
  return ['succeeded', 'failed', 'canceled'].includes(state);
}

function toWebSocketURL(baseURL, jobId, after) {
  const url = new URL(`/v1/jobs/${encodeURIComponent(jobId)}/events`, baseURL);
  url.protocol = url.protocol === 'https:' ? 'wss:' : 'ws:';
  if (after > 0) url.searchParams.set('after', String(after));
  return url;
}

function toAgentWebSocketURL(baseURL) {
  const url = new URL('/v1/agent', baseURL);
  url.protocol = url.protocol === 'https:' ? 'wss:' : 'ws:';
  return url;
}

export class EvueditEventStream extends EventEmitter {
  constructor({ baseURL, token, jobId, after = 0, reconnect = true, maxReconnectDelay = 30000 }) {
    super();
    this.baseURL = baseURL;
    this.token = token;
    this.jobId = jobId;
    this.lastEventId = after;
    this.reconnect = reconnect;
    this.maxReconnectDelay = maxReconnectDelay;
    this.delay = 500;
    this.closed = false;
    this.socket = null;
    this.timer = null;
    this.connect();
  }

  connect() {
    if (this.closed) return;
    const url = toWebSocketURL(this.baseURL, this.jobId, this.lastEventId);
    const socket = new WebSocket(url, { headers: { Authorization: `Bearer ${this.token}` } });
    this.socket = socket;
    socket.on('open', () => {
      this.delay = 500;
      this.emit('open');
    });
    socket.on('message', (raw) => {
      let event;
      try {
        event = JSON.parse(raw.toString());
      } catch (error) {
        this.emit('connectionError', error);
        return;
      }
      if (Number.isSafeInteger(event.id) && event.id > this.lastEventId) {
        this.lastEventId = event.id;
      }
      this.emit('event', event);
      if (event.type === 'log') this.emit('progress', event);
      if (event.type === 'succeeded') this.emit('completed', event);
      if (event.type === 'failed') this.emit('failed', event);
      if (event.type === 'canceled') this.emit('canceled', event);
      if (terminalEvent(event)) this.close();
    });
    socket.on('error', (error) => this.emit('connectionError', error));
    socket.on('close', () => {
      this.emit('close');
      if (!this.closed && this.reconnect) this.scheduleReconnect();
    });
  }

  scheduleReconnect() {
    if (this.timer || this.closed) return;
    const wait = this.delay;
    this.delay = Math.min(this.delay * 2, this.maxReconnectDelay);
    this.timer = setTimeout(() => {
      this.timer = null;
      this.connect();
    }, wait);
    this.timer.unref?.();
  }

  close() {
    this.closed = true;
    if (this.timer) clearTimeout(this.timer);
    this.timer = null;
    if (this.socket && this.socket.readyState < WebSocket.CLOSING) this.socket.close();
  }
}

export class EvueditJob {
  constructor(client, snapshot) {
    this.client = client;
    this.snapshot = snapshot;
    this.id = snapshot.id;
    this.module = snapshot.module;
  }

  refresh(callback) {
    return withCallback(this.client._request(`/v1/jobs/${encodeURIComponent(this.id)}`), callback);
  }

  cancel(callback) {
    const promise = this.client._request(`/v1/jobs/${encodeURIComponent(this.id)}`, { method: 'DELETE' })
      .then((snapshot) => {
        this.snapshot = snapshot;
        return snapshot;
      });
    return withCallback(promise, callback);
  }

  watch(options = {}) {
    return new EvueditEventStream({
      baseURL: this.client.baseURL,
      token: this.client.token,
      jobId: this.id,
      after: options.after ?? 0,
      reconnect: options.reconnect ?? true,
      maxReconnectDelay: options.maxReconnectDelay ?? 30000
    });
  }

  wait(options = {}, callback) {
    const promise = this._wait(options);
    return withCallback(promise, callback);
  }

  async _wait({ pollInterval = 1000, timeout = 0, signal } = {}) {
    const started = Date.now();
    while (true) {
      if (signal?.aborted) throw signal.reason ?? new Error('Waiting for job was aborted');
      const snapshot = await this.refresh();
      this.snapshot = snapshot;
      if (terminalState(snapshot.state)) return snapshot;
      if (timeout > 0 && Date.now() - started >= timeout) {
        throw new Error(`Timed out waiting for job ${this.id}`);
      }
      await new Promise((resolve, reject) => {
        const onAbort = () => {
          clearTimeout(timer);
          reject(signal.reason ?? new Error('Waiting for job was aborted'));
        };
        const timer = setTimeout(() => {
          signal?.removeEventListener('abort', onAbort);
          resolve();
        }, pollInterval);
        if (signal) {
          if (signal.aborted) onAbort();
          else signal.addEventListener('abort', onAbort, { once: true });
        }
      });
    }
  }

  downloadResult(options = {}, callback) {
    const promise = this.client._downloadResult(this.id, options);
    return withCallback(promise, callback);
  }

  getResponse(options = {}, callback) {
    const promise = this.client._getJobResponse(this.id, options);
    return withCallback(promise, callback);
  }

  downloadFile(fileName, options = {}, callback) {
    const promise = this.client._downloadFile(this.id, fileName, options);
    return withCallback(promise, callback);
  }
}

export class EvueditClient {
  // Lets a caller confirm that submitJob will not silently drop credentials.
  supportsJobCredentials = true;

  constructor({ baseURL, token, adminToken, timeout = 30000, fetchImpl = globalThis.fetch } = {}) {
    if (!baseURL) throw new TypeError('baseURL is required');
    if (!token && !adminToken) throw new TypeError('token or adminToken is required');
    if (typeof fetchImpl !== 'function') throw new TypeError('a Fetch-compatible implementation is required');
    this.baseURL = baseURL.endsWith('/') ? baseURL : `${baseURL}/`;
    this.token = token ?? adminToken;
    this.adminToken = adminToken;
    this.timeout = timeout;
    this.fetch = fetchImpl;
  }

  health(callback) {
    return withCallback(this._request('/v1/health'), callback);
  }

  capabilities(callback) {
    return withCallback(this._request('/v1/capabilities'), callback);
  }

  stats(callback) {
    if (!this.adminToken) throw new TypeError('adminToken is required to read server usage stats');
    return withCallback(this._request('/v1/stats', { authToken: this.adminToken }), callback);
  }

  tokenStats(tokenId, callback) {
    if (!this.adminToken) throw new TypeError('adminToken is required to read client usage stats');
    if (typeof tokenId !== 'string' || !tokenId.trim()) throw new TypeError('tokenId is required');
    return withCallback(this._request(`/v1/admin/tokens/${encodeURIComponent(tokenId)}/stats`, {
      authToken: this.adminToken
    }), callback);
  }

  createToken({ name, expiresIn, expiresAt, inferenceDailyLimit } = {}, callback) {
    if (!this.adminToken) throw new TypeError('adminToken is required to create client tokens');
    const promise = this._request('/v1/admin/tokens', {
      method: 'POST',
      body: { name, ...(expiresIn === undefined ? {} : { expiresIn }), ...(expiresAt === undefined ? {} : { expiresAt }), ...(inferenceDailyLimit === undefined ? {} : { inferenceDailyLimit }) },
      authToken: this.adminToken
    });
    return withCallback(promise, callback);
  }

  listTokens(callback) {
    if (!this.adminToken) throw new TypeError('adminToken is required to list client tokens');
    return withCallback(this._request('/v1/admin/tokens', { authToken: this.adminToken }), callback);
  }

  revokeToken(tokenId, callback) {
    if (!this.adminToken) throw new TypeError('adminToken is required to revoke client tokens');
    if (typeof tokenId !== 'string' || !tokenId.trim()) throw new TypeError('tokenId is required');
    const promise = this._request(`/v1/admin/tokens/${encodeURIComponent(tokenId)}`, {
      method: 'DELETE',
      authToken: this.adminToken
    });
    return withCallback(promise, callback);
  }

  setTokenInferenceLimit(tokenId, inferenceDailyLimit, callback) {
    if (!this.adminToken) throw new TypeError('adminToken is required to update client token limits');
    if (typeof tokenId !== 'string' || !tokenId.trim()) throw new TypeError('tokenId is required');
    if (!Number.isInteger(inferenceDailyLimit) || inferenceDailyLimit < 100 || inferenceDailyLimit > 1_000_000) {
      throw new TypeError('inferenceDailyLimit must be an integer from 100 to 1000000');
    }
    const promise = this._request(`/v1/admin/tokens/${encodeURIComponent(tokenId)}`, {
      method: 'PATCH',
      body: { inferenceDailyLimit },
      authToken: this.adminToken
    });
    return withCallback(promise, callback);
  }

  plan({ query, userToken, session, modules, agent, agents, model, signal, timeout = 300000 } = {}, callback) {
    const promise = this._plan({ query, userToken, session, modules, agent, agents, model, signal, timeout });
    return withCallback(promise, callback);
  }

  async _plan({ query, userToken, session, modules, agent, agents, model, signal, timeout }) {
    if (typeof query !== 'string' || !query.trim()) throw new TypeError('query is required');
    if (userToken !== undefined && (typeof userToken !== 'string' || !userToken.trim())) throw new TypeError('userToken must be a non-empty string when provided');
    if (userToken !== undefined && (!this.adminToken || this.token !== this.adminToken)) throw new TypeError('userToken delegation requires a client configured with adminToken');
    if (session !== undefined && (typeof session !== 'string' || !session.trim())) throw new TypeError('session must be a non-empty string when provided');
    if (agent !== undefined && !['image', 'video', 'inference', 'damage', 'meta', 'linkedin', 'tiktok', 'msads'].includes(agent)) throw new TypeError('agent must be image, video, inference, damage, meta, linkedin, tiktok, or msads when provided');
    if (agent !== undefined && agents !== undefined) throw new TypeError('provide either agent or agents, not both');
    let agentList;
    if (typeof agents === 'string') {
      agentList = agents.split(',').map((value) => value.trim());
      if (agentList.some((value) => !value)) throw new TypeError('agents contains an empty agent');
    }
    else if (agents !== undefined) {
      if (!Array.isArray(agents)) throw new TypeError('agents must be a comma-separated string or an array');
      agentList = agents;
    }
    if (agentList && (agentList.length === 0 || agentList.some((name) => !['image', 'video', 'inference', 'damage', 'meta', 'linkedin', 'tiktok', 'msads'].includes(name)))) {
      throw new TypeError('agents must contain image, video, inference, damage, meta, linkedin, tiktok, and/or msads');
    }
    if (signal?.aborted) throw signal.reason ?? new Error('Planning request was aborted');
    const requestId = randomUUID();
    const url = toAgentWebSocketURL(this.baseURL);
    return new Promise((resolve, reject) => {
      const socket = new WebSocket(url, { headers: { Authorization: `Bearer ${this.token}` } });
      let settled = false;
      const timer = timeout > 0 ? setTimeout(() => finish(new Error('Planning request timed out')), timeout) : null;
      const onAbort = () => finish(signal.reason ?? new Error('Planning request was aborted'));
      const cleanup = () => {
        if (timer) clearTimeout(timer);
        signal?.removeEventListener('abort', onAbort);
      };
      const finish = (error, value) => {
        if (settled) return;
        settled = true;
        cleanup();
        if (error) {
          if (socket.readyState < WebSocket.CLOSING) socket.close();
          reject(error);
        } else {
          socket.close();
          resolve(value);
        }
      };
      signal?.addEventListener('abort', onAbort, { once: true });
      socket.on('open', () => {
        socket.send(JSON.stringify({ type: 'plan', requestId, query, userToken, session, modules, agent, agents: agentList, model }));
      });
      socket.on('message', (raw) => {
        let message;
        try { message = JSON.parse(raw.toString()); } catch {
          finish(new Error('Server returned an invalid planner response'));
          return;
        }
        if (message.requestId && message.requestId !== requestId) return;
        if (message.type === 'plan.error') {
          finish(new EvueditAPIError(message.error ?? 'Planner request failed', { code: 'plan_error', body: message }));
        } else if (message.type === 'plan.result') {
          finish(null, {
            requestId,
            output: message.output ?? '',
            ...(Array.isArray(message.agents) ? { agents: message.agents } : {}),
            ...(Array.isArray(message.steps) ? { steps: message.steps } : {})
          });
        }
      });
      socket.on('unexpected-response', (_request, response) => {
        const chunks = [];
        response.on('data', (chunk) => chunks.push(chunk));
        response.on('end', () => {
          const text = Buffer.concat(chunks).toString('utf8');
          let body;
          try { body = text ? JSON.parse(text) : {}; } catch { body = { message: text }; }
          finish(new EvueditAPIError(body?.error?.message ?? `WebSocket handshake failed with HTTP ${response.statusCode}`, {
            status: response.statusCode,
            code: body?.error?.code,
            body
          }));
        });
      });
      socket.on('error', (error) => finish(error));
      socket.on('close', (code, reason) => {
        if (!settled) finish(new Error(`Planner connection closed before a result (${code}: ${reason.toString()})`));
      });
    });
  }

  suggestTools({ query, agentDescription, tools, signal, timeout = 300000 } = {}, callback) {
    const promise = this._suggestTools({ query, agentDescription, tools, signal, timeout });
    return withCallback(promise, callback);
  }

  async _suggestTools({ query, agentDescription, tools, signal, timeout }) {
    if (typeof query !== 'string' || !query.trim()) throw new TypeError('query is required');
    if (typeof agentDescription !== 'string' || !agentDescription.trim()) throw new TypeError('agentDescription is required');
    if (!Array.isArray(tools) || tools.length < 1 || tools.length > 32) throw new TypeError('tools must be an array with 1 to 32 function definitions');
    if (signal?.aborted) throw signal.reason ?? new Error('Suggestion request was aborted');
    const requestId = randomUUID();
    const url = toAgentWebSocketURL(this.baseURL);
    return new Promise((resolve, reject) => {
      const socket = new WebSocket(url, { headers: { Authorization: `Bearer ${this.token}` } });
      let settled = false;
      const timer = timeout > 0 ? setTimeout(() => finish(new Error('Tool suggestion request timed out')), timeout) : null;
      const onAbort = () => finish(signal.reason ?? new Error('Suggestion request was aborted'));
      const cleanup = () => { if (timer) clearTimeout(timer); signal?.removeEventListener('abort', onAbort); };
      const finish = (error, value) => {
        if (settled) return;
        settled = true;
        cleanup();
        if (error) { if (socket.readyState < WebSocket.CLOSING) socket.close(); reject(error); }
        else { socket.close(); resolve(value); }
      };
      signal?.addEventListener('abort', onAbort, { once: true });
      socket.on('open', () => socket.send(JSON.stringify({ type: 'suggest', requestId, query, agentDescription, tools })));
      socket.on('message', (raw) => {
        let message;
        try { message = JSON.parse(raw.toString()); } catch { finish(new Error('Server returned an invalid suggestion response')); return; }
        if (message.requestId && message.requestId !== requestId) return;
        if (message.type === 'suggest.error') finish(new EvueditAPIError(message.error ?? 'Tool suggestion failed', { code: 'suggest_error', body: message }));
        else if (message.type === 'suggest.result') finish(null, { requestId, suggestions: Array.isArray(message.suggestions) ? message.suggestions : [], output: message.output ?? '' });
      });
      socket.on('unexpected-response', (_request, response) => {
        const chunks = [];
        response.on('data', (chunk) => chunks.push(chunk));
        response.on('end', () => {
          const text = Buffer.concat(chunks).toString('utf8');
          let body;
          try { body = text ? JSON.parse(text) : {}; } catch { body = { message: text }; }
          finish(new EvueditAPIError(body?.error?.message ?? `WebSocket handshake failed with HTTP ${response.statusCode}`, { status: response.statusCode, code: body?.error?.code, body }));
        });
      });
      socket.on('error', (error) => finish(error));
      socket.on('close', (code, reason) => { if (!settled) finish(new Error(`Suggestion connection closed before a result (${code}: ${reason.toString()})`)); });
    });
  }

  submitJob({ module, options = {}, files = {}, credentials, signal } = {}, callback) {
    const promise = this._submitJob({ module, options, files, credentials, signal }).then((snapshot) => new EvueditJob(this, snapshot));
    return withCallback(promise, callback);
  }

  submitWorkflow({ steps, files = {}, signal } = {}, callback) {
    if (!Array.isArray(steps) || steps.length < 2 || steps.length > 5) throw new TypeError('workflow steps must contain two to five steps');
    if (!files.file) throw new TypeError('workflow requires files.file as its initial image');
    if (Object.keys(files).some((field) => field !== 'file')) throw new TypeError('workflow accepts only the initial files.file upload');
    const expectedAgent = new Map([['evubgrm', 'image'], ['evufilters', 'image'], ['evuthumb', 'image'], ['evumotion', 'video'], ['preset', 'video']]);
    for (const [index, step] of steps.entries()) {
      if (!step || !expectedAgent.has(step.module)) throw new TypeError(`workflow step ${index + 1} has an unsupported module`);
      if (step.agent !== expectedAgent.get(step.module)) throw new TypeError(`workflow step ${index + 1} agent does not match its module`);
      const inputFrom = index === 0 ? 'input' : 'previous';
      if (step.inputFrom !== inputFrom) throw new TypeError(`workflow step ${index + 1} inputFrom must be ${inputFrom}`);
      if (!step.arguments || typeof step.arguments !== 'object' || Array.isArray(step.arguments)) {
        throw new TypeError(`workflow step ${index + 1} arguments must be an object`);
      }
    }
    return this.submitJob({ module: 'workflow', options: { steps }, files, signal }, callback);
  }

  getResponse(jobId, options = {}, callback) {
    if (typeof jobId !== 'string' || !jobId.trim()) throw new TypeError('jobId is required');
    return withCallback(this._getJobResponse(jobId, options), callback);
  }

  downloadFile(jobId, fileName, options = {}, callback) {
    if (typeof jobId !== 'string' || !jobId.trim()) throw new TypeError('jobId is required');
    return withCallback(this._downloadFile(jobId, fileName, options), callback);
  }

  async _submitJob({ module, options, files, credentials, signal }) {
    if (!module) throw new TypeError('module is required');
    const form = new FormData();
    form.append('module', module);
    form.append('options', JSON.stringify(options));
    // One end user's ad account, for a trusted backend. Needs the admin token.
    if (credentials !== undefined) form.append('credentials', JSON.stringify(credentials));
    for (const [field, file] of Object.entries(files ?? {})) {
      if (typeof file === 'string') {
        const stream = createReadStream(file);
        stream.on('error', (error) => form.emit('error', error));
        form.append(field, stream, { filename: basename(file) });
      } else if (file && typeof file === 'object' && typeof file.path === 'string') {
        const stream = createReadStream(file.path);
        stream.on('error', (error) => form.emit('error', error));
        form.append(field, stream, { filename: file.filename ?? basename(file.path) });
      } else if (file && typeof file === 'object' && (Buffer.isBuffer(file.data) || file.data instanceof Uint8Array) && typeof file.filename === 'string') {
        form.append(field, Buffer.from(file.data), { filename: file.filename });
      } else {
        throw new TypeError(`file ${field} must be a path, { path, filename }, or { data: Buffer|Uint8Array, filename }`);
      }
    }
    return this._multipart('/v1/jobs', form, signal);
  }

  async _multipart(path, form, signal) {
    const url = new URL(path, this.baseURL);
    const transport = url.protocol === 'https:' ? https : http;
    return new Promise((resolve, reject) => {
      const request = transport.request(url, {
        method: 'POST',
        headers: form.getHeaders({ Authorization: `Bearer ${this.token}` })
      }, (response) => {
        const chunks = [];
        response.on('data', (chunk) => chunks.push(chunk));
        response.on('error', reject);
        response.on('end', () => {
          const text = Buffer.concat(chunks).toString('utf8');
          let body;
          try { body = text ? JSON.parse(text) : {}; } catch { body = { message: text }; }
          if (response.statusCode < 200 || response.statusCode >= 300) {
            reject(new EvueditAPIError(body?.error?.message ?? `Request failed with HTTP ${response.statusCode}`, {
              status: response.statusCode,
              code: body?.error?.code,
              body
            }));
            return;
          }
          resolve(body);
        });
      });
      request.setTimeout(this.timeout, () => request.destroy(new Error('Request timed out')));
      request.on('error', reject);
      if (signal) {
        if (signal.aborted) {
          request.destroy(signal.reason ?? new Error('Request aborted'));
          return;
        }
        signal.addEventListener('abort', () => request.destroy(signal.reason ?? new Error('Request aborted')), { once: true });
      }
      form.on('error', (error) => request.destroy(error));
      form.pipe(request);
    });
  }

  async _request(path, { method = 'GET', body, signal, headers = {}, authToken = this.token } = {}) {
    const response = await this.fetch(new URL(path, this.baseURL), {
      method,
      body: body === undefined ? undefined : JSON.stringify(body),
      headers: { Authorization: `Bearer ${authToken}`, ...(body === undefined ? {} : { 'Content-Type': 'application/json' }), ...headers },
      signal
    });
    const text = await response.text();
    let data;
    try { data = text ? JSON.parse(text) : {}; } catch { data = { message: text }; }
    if (!response.ok) {
      throw new EvueditAPIError(data?.error?.message ?? `Request failed with HTTP ${response.status}`, {
        status: response.status,
        code: data?.error?.code,
        body: data
      });
    }
    return data;
  }

  async _getJobResponse(jobId, { signal } = {}) {
    return this._request(`/v1/jobs/${encodeURIComponent(jobId)}/response`, { signal });
  }

  async _downloadResult(jobId, { outputPath, signal } = {}) {
    const result = await this._getJobResponse(jobId, { signal });
    if (outputPath) {
      await writeFile(outputPath, `${JSON.stringify(result, null, 2)}\n`);
      return outputPath;
    }
    return result;
  }

  async _downloadFile(jobId, fileName, { outputPath, signal } = {}) {
    if (typeof fileName !== 'string' || !fileName.trim()) throw new TypeError('fileName is required');
    const response = await this.fetch(new URL(`/v1/jobs/${encodeURIComponent(jobId)}/files/${encodeURIComponent(fileName)}`, this.baseURL), {
      headers: { Authorization: `Bearer ${this.token}` },
      signal
    });
    if (!response.ok) {
      const text = await response.text();
      let body;
      try { body = text ? JSON.parse(text) : {}; } catch { body = { message: text }; }
      throw new EvueditAPIError(body?.error?.message ?? `Request failed with HTTP ${response.status}`, {
        status: response.status,
        code: body?.error?.code,
        body
      });
    }
    const buffer = Buffer.from(await response.arrayBuffer());
    if (outputPath) {
      await writeFile(outputPath, buffer);
      return outputPath;
    }
    return buffer;
  }
}

export { basename };
