export const PREDEFINED_ROUTES = {
  'system.health': '/health',
  'system.routes': '/v1/routes',
  'system.verify': '/v1/verify/run',
  'phone.normalize': '/v1/phone/normalize',
  'messages': '/v1/messages',
  'messages.batch': '/v1/messages/batch',
  'templates': '/v1/templates',
  'templates.render': '/v1/templates/render',
  'optouts': '/v1/optouts',
  'optouts.check': '/v1/optouts/check',
  'audit.list': '/v1/audit',
  'audit.verify': '/v1/audit/verify',
} as const;

export function normalizeKenyanPhone(raw: string): string {
  const digits = raw.trim().replace(/[\s+\-()]/g, '');
  if (!/^\d+$/.test(digits)) throw new Error('Invalid Kenyan phone number');
  let msisdn = '';
  if (digits.startsWith('254') && digits.length === 12) msisdn = digits;
  else if (digits.startsWith('0') && digits.length === 10) msisdn = '254' + digits.slice(1);
  else if ((digits.startsWith('7') || digits.startsWith('1')) && digits.length === 9) msisdn = '254' + digits;
  else throw new Error('Invalid Kenyan phone number');
  if (msisdn[3] !== '7' && msisdn[3] !== '1') throw new Error('Expected a 07xx or 01xx prefix');
  return '+' + msisdn;
}

export interface ClientOptions {
  apiToken?: string;
  timeoutMs?: number;
}

export class KenyaNotifyClient {
  private readonly baseUrl: string;
  private readonly apiToken: string;
  private readonly timeoutMs: number;

  constructor(baseUrl: string = 'http://localhost:8092', options: ClientOptions = {}) {
    const url = new URL(baseUrl);
    if (!['http:', 'https:'].includes(url.protocol) || url.username || url.password || url.search || url.hash) {
      throw new Error('baseUrl must be an HTTP(S) URL without credentials, query, or fragment');
    }
    this.baseUrl = url.href.replace(/\/+$/, '');
    this.apiToken = options.apiToken?.trim() ?? '';
    this.timeoutMs = options.timeoutMs ?? 15_000;
    if (!Number.isInteger(this.timeoutMs) || this.timeoutMs <= 0 || this.timeoutMs > 2_147_483_647) {
      throw new Error('timeoutMs must be a positive 32-bit integer');
    }
  }

  async health(): Promise<Record<string, unknown>> {
    return this.request('GET', PREDEFINED_ROUTES['system.health']);
  }

  async listRoutes(): Promise<{ routes: Array<Record<string, unknown>> }> {
    return this.request('GET', PREDEFINED_ROUTES['system.routes']);
  }

  async normalizePhone(phone: string): Promise<Record<string, unknown>> {
    return this.request('POST', PREDEFINED_ROUTES['phone.normalize'], { phone });
  }

  async send(payload: Record<string, unknown>): Promise<Record<string, unknown>> {
    return this.request('POST', PREDEFINED_ROUTES['messages'], payload);
  }

  async renderTemplate(tenantId: string, code: string, locale: string = 'en', vars: Record<string, unknown> = {}): Promise<Record<string, unknown>> {
    return this.request('POST', PREDEFINED_ROUTES['templates.render'], { tenant_id: tenantId, code, locale, vars });
  }

  async verifyAuditChain(tenantId: string = ''): Promise<Record<string, unknown>> {
    const qs = tenantId ? `?tenant_id=${encodeURIComponent(tenantId)}` : '';
    return this.request('GET', `${PREDEFINED_ROUTES['audit.verify']}${qs}`);
  }

  async runVerification(tenantId: string = 'ts-verify'): Promise<Record<string, unknown>> {
    return this.request('POST', PREDEFINED_ROUTES['system.verify'], { tenant_id: tenantId });
  }

  private async request<T>(method: string, path: string, payload?: unknown): Promise<T> {
    const headers = new Headers({ Accept: 'application/json' });
    if (payload !== undefined) headers.set('Content-Type', 'application/json');
    if (this.apiToken) headers.set('Authorization', `Bearer ${this.apiToken}`);
    const res = await fetch(`${this.baseUrl}${path}`, {
      method,
      headers,
      body: payload === undefined ? undefined : JSON.stringify(payload),
      redirect: 'error',
      signal: AbortSignal.timeout(this.timeoutMs),
    });
    if (!res.ok) {
      const error = await res.json().catch(() => undefined);
      const detail = typeof error?.error === 'string' ? `: ${error.error}` : '';
      throw new Error(`HTTP ${res.status}${detail}`);
    }
    return await res.json() as T;
  }
}
