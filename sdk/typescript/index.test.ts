import test from 'node:test';
import assert from 'node:assert/strict';
import http from 'node:http';
import { KenyaNotifyClient, normalizeKenyanPhone, PREDEFINED_ROUTES } from './index.ts';

test('normalizeKenyanPhone handles 07xx/01xx/+254xx formats', () => {
  assert.equal(normalizeKenyanPhone('0712 345 678'), '+254712345678');
  assert.equal(normalizeKenyanPhone('0112345678'), '+254112345678');
  assert.throws(() => normalizeKenyanPhone('+447911123456'));
  assert.equal(PREDEFINED_ROUTES['messages'], '/v1/messages');
});

test('KenyaNotifyClient interacts over HTTP', async () => {
  const srv = http.createServer((req, res) => {
    if (req.headers.authorization !== 'Bearer test-token') {
      res.writeHead(401, { 'Content-Type': 'application/json' });
      res.end(JSON.stringify({ error: 'authentication required' }));
      return;
    }
    res.writeHead(200, { 'Content-Type': 'application/json' });
    if (req.url?.startsWith('/health')) res.end(JSON.stringify({ status: 'ok' }));
    else if (req.url?.startsWith('/v1/phone/normalize')) res.end(JSON.stringify({ e164: '+254712345678' }));
    else res.end(JSON.stringify({ id: 'msg_1', passed: true, valid: true }));
  });
  await new Promise<void>((r) => srv.listen(0, '127.0.0.1', r));
  const addr = srv.address();
  if (!addr || typeof addr === 'string') throw new Error('bad addr');
  const url = `http://127.0.0.1:${addr.port}`;
  const client = new KenyaNotifyClient(url, { apiToken: 'test-token' });
  try {
    await assert.rejects(new KenyaNotifyClient(url).health(), /HTTP 401/);
    assert.equal((await client.health()).status, 'ok');
    assert.equal((await client.normalizePhone('0712345678')).e164, '+254712345678');
    assert.equal((await client.send({ recipient: '0712345678', body: 'Hello' })).id, 'msg_1');
    assert.equal((await client.verifyAuditChain('gck')).valid, true);
    assert.equal((await client.runVerification('gck')).passed, true);
  } finally {
    await new Promise<void>((r) => srv.close(() => r()));
  }
});
