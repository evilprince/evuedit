import assert from 'node:assert/strict';
import { createServer } from 'node:http';
import { once } from 'node:events';
import test from 'node:test';
import { WebSocketServer } from 'ws';
import { EvueditAPIError, EvueditClient } from '../src/index.js';

async function startSocketFixture(onConnection) {
  const server = createServer();
  const wss = new WebSocketServer({ noServer: true });
  server.on('upgrade', (request, socket, head) => {
    if (request.headers.authorization !== 'Bearer test-token') {
      socket.end('HTTP/1.1 401 Unauthorized\r\nConnection: close\r\nContent-Length: 0\r\n\r\n');
      return;
    }
    wss.handleUpgrade(request, socket, head, (connection) => {
      wss.emit('connection', connection, request);
      onConnection(connection, request);
    });
  });
  server.listen(0, '127.0.0.1');
  await once(server, 'listening');
  const { port } = server.address();
  return {
    client: new EvueditClient({ baseURL: `http://127.0.0.1:${port}`, token: 'test-token' }),
    close: async () => {
      for (const socket of wss.clients) socket.terminate();
      await new Promise((resolve) => wss.close(resolve));
      await new Promise((resolve) => server.close(resolve));
    }
  };
}

test('plan connects with bearer auth and sends the caller session', async (t) => {
  let received;
  const requested = new Promise((resolve) => {
    received = resolve;
  });
  const fixture = await startSocketFixture((socket, request) => {
    socket.once('message', (raw) => {
      const message = JSON.parse(raw.toString());
      received({ message, authorization: request.headers.authorization });
      socket.send(JSON.stringify({
        type: 'plan.result',
        requestId: message.requestId,
        output: 'Suggested module: evuthumb'
      }));
    });
  });
  t.after(fixture.close);

  const result = await fixture.client.plan({
    query: 'make this thumbnail square',
    session: 'campaign-42',
    agent: 'image'
  });
  const { message, authorization } = await requested;
  assert.equal(authorization, 'Bearer test-token');
  assert.equal(message.type, 'plan');
  assert.equal(message.query, 'make this thumbnail square');
  assert.equal(message.session, 'campaign-42');
  assert.equal(message.agent, 'image');
  assert.equal(result.requestId, message.requestId);
  assert.equal(result.output, 'Suggested module: evuthumb');
});

test('admin creates a client token and delegates a planner request to it', async (t) => {
  let received;
  const requested = new Promise((resolve) => { received = resolve; });
  let tokenRequest;
  const fixture = await startSocketFixture((socket, request) => {
    socket.once('message', (raw) => {
      const message = JSON.parse(raw.toString());
      received({ message, authorization: request.headers.authorization });
      socket.send(JSON.stringify({ type: 'plan.result', requestId: message.requestId, output: 'ok' }));
    });
  });
  t.after(fixture.close);
  const admin = new EvueditClient({
    baseURL: fixture.client.baseURL,
    adminToken: 'test-token',
    fetchImpl: async (url, options) => {
      tokenRequest = { url: String(url), ...options };
      return new Response(JSON.stringify({ id: 'customer-1', token: 'evu-created-user-token' }), {
        status: 201,
        headers: { 'Content-Type': 'application/json' }
      });
    }
  });

  const issued = await admin.createToken({ name: 'customer-1', expiresIn: 3600 });
  assert.equal(tokenRequest.url.endsWith('/v1/admin/tokens'), true);
  assert.equal(tokenRequest.method, 'POST');
  assert.equal(tokenRequest.headers.Authorization, 'Bearer test-token');
  assert.deepEqual(JSON.parse(tokenRequest.body), { name: 'customer-1', expiresIn: 3600 });

  await admin.plan({ query: 'create a thumbnail', userToken: issued.token });
  const { message, authorization } = await requested;
  assert.equal(authorization, 'Bearer test-token');
  assert.equal(message.userToken, issued.token);
});

test('client-token plan cannot request delegated user attribution', async () => {
  const client = new EvueditClient({ baseURL: 'http://127.0.0.1:1', token: 'test-token' });
  await assert.rejects(
    client.plan({ query: 'create a thumbnail', userToken: 'evu-other-token' }),
    /userToken delegation requires a client configured with adminToken/
  );
});

test('plan rejects an unauthorized WebSocket handshake', async (t) => {
  const fixture = await startSocketFixture(() => {});
  t.after(fixture.close);
  fixture.client.token = 'wrong-token';

  await assert.rejects(
    fixture.client.plan({ query: 'create a thumbnail' }),
    (error) => error instanceof EvueditAPIError && error.status === 401
  );
});

test('plan only accepts supported agent names', async () => {
  const client = new EvueditClient({ baseURL: 'http://127.0.0.1:1', token: 'test-token' });
  await assert.rejects(client.plan({ query: 'make an image', agent: 'social' }), /agent must be image, video, inference, damage, meta, linkedin, tiktok, or msads/);
});

test('plan accepts agent arrays including inference and returns selected agents', async (t) => {
  const messages = [];
  const fixture = await startSocketFixture((socket) => {
    socket.on('message', (raw) => {
      const message = JSON.parse(raw.toString());
      messages.push(message);
      socket.send(JSON.stringify({ type: 'plan.result', requestId: message.requestId, output: 'workflow', agents: ['image', 'inference'] }));
    });
  });
  t.after(fixture.close);

  await fixture.client.plan({ query: 'remove the background and animate', agents: ['image', 'video'] });
  const result = await fixture.client.plan({ query: 'generate an image, then make a thumbnail', agents: 'image, inference' });
  assert.deepEqual(messages.map(({ agents }) => agents), [['image', 'video'], ['image', 'inference']]);
  assert.deepEqual(result.agents, ['image', 'inference']);
});

test('plan accepts the damage agent', async (t) => {
  const messages = [];
  const fixture = await startSocketFixture((socket) => {
    socket.on('message', (raw) => {
      const message = JSON.parse(raw.toString());
      messages.push(message);
      socket.send(JSON.stringify({ type: 'plan.result', requestId: message.requestId, output: 'damage plan', agents: ['damage'] }));
    });
  });
  t.after(fixture.close);

  const single = await fixture.client.plan({ query: 'check this car for damage', agent: 'damage' });
  await fixture.client.plan({ query: 'check this car for damage', agents: 'damage' });
  assert.equal(messages[0].agent, 'damage');
  assert.deepEqual(messages[1].agents, ['damage']);
  assert.deepEqual(single.agents, ['damage']);
});

test('plan accepts the meta agent', async (t) => {
  const messages = [];
  const fixture = await startSocketFixture((socket) => {
    socket.on('message', (raw) => {
      const message = JSON.parse(raw.toString());
      messages.push(message);
      socket.send(JSON.stringify({ type: 'plan.result', requestId: message.requestId, output: 'meta plan', agents: ['meta'] }));
    });
  });
  t.after(fixture.close);

  const result = await fixture.client.plan({ query: 'how much did my Facebook campaigns spend last week', agent: 'meta' });
  assert.equal(messages[0].agent, 'meta');
  assert.deepEqual(result.agents, ['meta']);
});

test('plan accepts the linkedin agent', async (t) => {
  const messages = [];
  const fixture = await startSocketFixture((socket) => {
    socket.on('message', (raw) => {
      const message = JSON.parse(raw.toString());
      messages.push(message);
      socket.send(JSON.stringify({ type: 'plan.result', requestId: message.requestId, output: 'linkedin plan', agents: ['linkedin'] }));
    });
  });
  t.after(fixture.close);

  const result = await fixture.client.plan({ query: 'which LinkedIn campaigns had the lowest CPC last month', agent: 'linkedin' });
  assert.equal(messages[0].agent, 'linkedin');
  assert.deepEqual(result.agents, ['linkedin']);
});

test('plan accepts the tiktok agent', async (t) => {
  const messages = [];
  const fixture = await startSocketFixture((socket) => {
    socket.on('message', (raw) => {
      const message = JSON.parse(raw.toString());
      messages.push(message);
      socket.send(JSON.stringify({ type: 'plan.result', requestId: message.requestId, output: 'tiktok plan', agents: ['tiktok'] }));
    });
  });
  t.after(fixture.close);

  const result = await fixture.client.plan({ query: 'which TikTok campaigns had the lowest CPC last month', agent: 'tiktok' });
  assert.equal(messages[0].agent, 'tiktok');
  assert.deepEqual(result.agents, ['tiktok']);
});

test('plan rejects invalid or conflicting agent lists', async () => {
  const client = new EvueditClient({ baseURL: 'http://127.0.0.1:1', token: 'test-token' });
  await assert.rejects(client.plan({ query: 'make an image', agents: [] }), /agents must contain image, video, inference, damage, meta, linkedin, tiktok, and\/or msads/);
  await assert.rejects(client.plan({ query: 'make an image', agents: ['image', 'social'] }), /agents must contain image, video, inference, damage, meta, linkedin, tiktok, and\/or msads/);
  await assert.rejects(client.plan({ query: 'make an image', agent: 'image', agents: ['video'] }), /provide either agent or agents/);
});

test('submitWorkflow requires every step to name a matching agent and ordered input', async () => {
  const client = new EvueditClient({ baseURL: 'http://127.0.0.1:1', token: 'test-token' });
  const steps = [
    { agent: 'image', module: 'evubgrm', inputFrom: 'input', arguments: {} },
    { agent: 'video', module: 'evumotion', inputFrom: 'previous', arguments: {} }
  ];
  client.submitJob = async (request) => request;

  const submitted = await client.submitWorkflow({ steps, files: { file: './product.jpg' } });
  assert.equal(submitted.module, 'workflow');
  assert.deepEqual(submitted.options.steps, steps);
  assert.deepEqual(submitted.files, { file: './product.jpg' });
  assert.throws(() => client.submitWorkflow({ steps: [{ ...steps[0], agent: 'video' }, steps[1]], files: { file: './product.jpg' } }), /agent does not match its module/);
  assert.throws(() => client.submitWorkflow({ steps: [steps[0], { ...steps[1], inputFrom: 'input' }], files: { file: './product.jpg' } }), /inputFrom must be previous/);
  assert.throws(() => client.submitWorkflow({ steps, files: { file: './product.jpg', logo: './logo.png' } }), /only the initial files.file upload/);
});

test('job response is JSON and output files download individually with bearer auth', async () => {
  const calls = [];
  const client = new EvueditClient({
    baseURL: 'https://evuedit.example',
    token: 'test-token',
    fetchImpl: async (url, options) => {
      calls.push({ url: String(url), options });
      if (String(url).endsWith('/response')) {
        return new Response(JSON.stringify({
          jobId: 'job-42',
          answer: 'Extraction complete',
          rawData: { data: { case_number: 'CASE-42' } },
          files: [{ name: 'output.txt', url: 'https://evuedit.example/v1/jobs/job-42/files/output.txt', mediaType: 'text/plain', size: 20 }],
          expiresAt: '2026-12-13T12:01:00Z'
        }), { status: 200, headers: { 'Content-Type': 'application/json' } });
      }
      return new Response(Buffer.from('file contents'), { status: 200 });
    }
  });

  const response = await client.getResponse('job-42');
  assert.equal(response.answer, 'Extraction complete');
  assert.deepEqual(response.rawData.data, { case_number: 'CASE-42' });
  assert.equal(calls[0].url, 'https://evuedit.example/v1/jobs/job-42/response');
  assert.equal(calls[0].options.headers.Authorization, 'Bearer test-token');

  const file = await client.downloadFile('job-42', 'output.txt');
  assert.equal(file.toString(), 'file contents');
  assert.equal(calls[1].url, 'https://evuedit.example/v1/jobs/job-42/files/output.txt');
  assert.equal(calls[1].options.headers.Authorization, 'Bearer test-token');
});

test('plan abort closes the WebSocket and rejects the request', async (t) => {
  let received;
  let disconnected;
  const requested = new Promise((resolve) => { received = resolve; });
  const closed = new Promise((resolve) => { disconnected = resolve; });
  const fixture = await startSocketFixture((socket) => {
    socket.once('message', () => received());
    socket.once('close', () => disconnected());
  });
  t.after(fixture.close);
  const controller = new AbortController();
  const promise = fixture.client.plan({ query: 'create a thumbnail', signal: controller.signal });

  await requested;
  controller.abort(new Error('caller canceled'));
  await assert.rejects(promise, /caller canceled/);
  await Promise.race([
    closed,
    new Promise((_, reject) => setTimeout(() => reject(new Error('WebSocket did not close')), 2000))
  ]);
});

test('plan reports a server disconnect before a response', async (t) => {
  let received;
  const requested = new Promise((resolve) => { received = resolve; });
  const fixture = await startSocketFixture((socket) => {
    socket.once('message', () => {
      received();
      socket.close(1011, 'server shutdown');
    });
  });
  t.after(fixture.close);
  const promise = fixture.client.plan({ query: 'create a thumbnail' });
  await requested;
  await assert.rejects(promise, /closed before a result/);
});
