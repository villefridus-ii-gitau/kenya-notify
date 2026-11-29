const base = new URL('../', window.location.href);
const field = (id) => document.getElementById(id).value;
const output = document.getElementById('out');

async function call(path, payload) {
  const headers = new Headers({ Accept: 'application/json' });
  const token = field('token').trim();
  if (token) headers.set('Authorization', 'Bearer ' + token);
  if (payload !== undefined) headers.set('Content-Type', 'application/json');
  try {
    const response = await fetch(new URL(path, base), {
      method: payload === undefined ? 'GET' : 'POST',
      headers,
      body: JSON.stringify(payload),
      redirect: 'error',
    });
    output.textContent = JSON.stringify(await response.json(), null, 2);
  } catch {
    output.textContent = 'The server did not return a JSON response.';
  }
}

document.getElementById('send').addEventListener('click', () => call('v1/messages', {
  tenant_id: field('tenant'),
  recipient: field('recipient'),
  channel: field('channel'),
  category: field('category'),
  body: field('body'),
}));
document.getElementById('normalize').addEventListener('click', () => {
  call('v1/phone/normalize', { phone: field('rawPhone') });
});
document.getElementById('verify').addEventListener('click', () => {
  call('v1/verify/run', { tenant_id: field('tenant') });
});
document.getElementById('audit').addEventListener('click', () => {
  call('v1/audit/verify?' + new URLSearchParams({ tenant_id: field('tenant') }));
});
