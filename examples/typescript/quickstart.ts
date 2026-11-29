import { KenyaNotifyClient } from '../../sdk/typescript/index.ts';

async function main(): Promise<void> {
  const client = new KenyaNotifyClient(process.env.KN_URL || 'http://localhost:8092', {
    apiToken: process.env.KENYA_NOTIFY_API_TOKEN,
  });
  const health = await client.health();
  console.log('Health:', health);
  const report = await client.runVerification('ts-kn');
  console.log('Verification passed:', report.passed);
}

main().catch((err) => {
  console.error(err);
  process.exit(1);
});
