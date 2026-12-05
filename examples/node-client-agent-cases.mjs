import { EvueditClient } from '../packages/node-client/src/index.js';

const baseURL = process.env.EVUEDIT_SERVER_URL;
const token = process.env.EVUEDIT_CLIENT_TOKEN;

if (!baseURL || !token) {
  throw new Error('Set EVUEDIT_SERVER_URL and EVUEDIT_CLIENT_TOKEN before running this example.');
}

const client = new EvueditClient({ baseURL, token });

const cases = [
  {
    name: 'automatic image routing',
    query: 'Create a warm Instagram food thumbnail from ./samples/dish.jpg with the headline FRESH FROM THE GRILL.',
    expectedAgents: ['image']
  },
  {
    name: 'image agent only',
    agent: 'image',
    query: 'Remove the background from ./samples/product.png and save a transparent PNG cutout.',
    expectedAgents: ['image']
  },
  {
    name: 'video agent only',
    agent: 'video',
    query: 'Create a short vertical Instagram promo video from ./samples/dish.jpg using the food-promo template and headline FRESH FROM THE GRILL.',
    expectedAgents: ['video']
  },
  {
    name: 'inference agent only',
    agent: 'inference',
    query: 'Generate a square editorial photo of a ceramic cup of cappuccino on a cafe table, soft morning window light, no text.',
    expectedAgents: ['inference']
  },
  {
    name: 'inference long-form text generation',
    agent: 'inference',
    query: 'Write a detailed 12-section guide for first-time urban gardeners, including a planting calendar, container choices, watering schedule, pest prevention, and a month-by-month maintenance checklist.',
    expectedAgents: ['inference']
  },
  {
    name: 'image plus inference agents',
    agents: ['image', 'inference'],
    query: 'Generate a square studio image of a reusable water bottle on a clean pastel background, then prepare it for an Instagram product thumbnail with the headline HYDRATE BETTER.',
    expectedAgents: ['image', 'inference']
  },
  {
    name: 'image plus video workflow',
    agents: 'image,video',
    query: 'Remove the background from the uploaded product image, animate the cutout into a short vertical Instagram promo, and apply a Rec.709 color look.',
    expectedAgents: ['image', 'video'],
    expectsWorkflow: true
  }
];

for (const testCase of cases) {
  const { name, expectedAgents, expectsWorkflow, ...request } = testCase;
  process.stdout.write(`\n=== ${name} ===\n`);
  process.stdout.write(`Expected agents: ${expectedAgents.join(', ')}\n`);
  try {
    const result = await client.plan(request);
    process.stdout.write(`Selected agents: ${(result.agents ?? []).join(', ') || '(not returned)'}\n`);
    process.stdout.write(`Workflow steps: ${result.steps?.length ?? 0}${expectsWorkflow ? ' (expected)' : ''}\n`);
    process.stdout.write(`${result.output}\n`);
  } catch (error) {
    process.stderr.write(`Planning failed: ${error.message}\n`);
    process.exitCode = 1;
  }
}
