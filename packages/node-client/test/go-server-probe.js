import assert from 'node:assert/strict';
import { once } from 'node:events';
import { EvueditClient, EvueditJob } from '../src/index.js';

const client = new EvueditClient({
  baseURL: process.env.EVUEDIT_TEST_SERVER_URL,
  token: process.env.EVUEDIT_TEST_TOKEN
});

if (process.env.EVUEDIT_TEST_MODE === 'planner') {
  await assert.rejects(
    client.plan({ query: 'make a thumbnail', session: 'integration-test' }),
    (error) => error.message.includes('HF_TOKEN is required for evuai inference-based tool routing')
  );
} else if (process.env.EVUEDIT_TEST_MODE === 'events') {
  const job = new EvueditJob(client, { id: process.env.EVUEDIT_TEST_JOB_ID, module: 'evuthumb' });
  const stream = job.watch({ reconnect: false });
  let timeout;
  try {
    const eventPromise = once(stream, 'event');
    const timeoutPromise = new Promise((_, reject) => {
      timeout = setTimeout(() => {
        stream.close();
        reject(new Error('timed out waiting for Go server event'));
      }, 5000);
    });
    const [event] = await Promise.race([eventPromise, timeoutPromise]);
    assert.equal(event.type, 'queued');
    assert.equal(event.jobId, process.env.EVUEDIT_TEST_JOB_ID);
  } finally {
    clearTimeout(timeout);
    stream.close();
  }
} else {
  throw new Error('EVUEDIT_TEST_MODE must be planner or events');
}
