"""Zero-dependency Python SDK for Kenya Notify."""

from __future__ import annotations

import json
import re
import urllib.parse
import urllib.request
from typing import Any, Dict, List, Optional

PREDEFINED_ROUTES: Dict[str, str] = {
    "system.health": "/health",
    "system.routes": "/v1/routes",
    "system.verify": "/v1/verify/run",
    "phone.normalize": "/v1/phone/normalize",
    "messages": "/v1/messages",
    "messages.batch": "/v1/messages/batch",
    "templates": "/v1/templates",
    "templates.render": "/v1/templates/render",
    "optouts": "/v1/optouts",
    "optouts.check": "/v1/optouts/check",
    "audit.list": "/v1/audit",
    "audit.verify": "/v1/audit/verify",
}

_SENSITIVE_KEYS = {"otp", "pin", "password", "token", "secret", "api_key", "national_id", "phone", "email", "body"}


def normalize_kenyan_phone(raw: str) -> str:
    """Normalize 07xx/01xx/2547xx/7xx into +254XXXXXXXXX."""
    digits = re.sub(r"[\s+\-()]", "", raw.strip())
    if not digits.isascii() or not digits.isdigit():
        raise ValueError("invalid Kenyan phone number")
    if digits.startswith("254") and len(digits) == 12:
        msisdn = digits
    elif digits.startswith("0") and len(digits) == 10:
        msisdn = "254" + digits[1:]
    elif (digits.startswith("7") or digits.startswith("1")) and len(digits) == 9:
        msisdn = "254" + digits
    else:
        raise ValueError("invalid Kenyan phone number")
    if msisdn[3] not in ("7", "1"):
        raise ValueError("expected a 07xx or 01xx prefix")
    return "+" + msisdn


def redact_kenya_pii(payload: Any) -> Any:
    if isinstance(payload, dict):
        return {k: ("[REDACTED]" if str(k).lower() in _SENSITIVE_KEYS else redact_kenya_pii(v)) for k, v in payload.items()}
    if isinstance(payload, list):
        return [redact_kenya_pii(x) for x in payload]
    if isinstance(payload, str):
        s = re.sub(r"[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}", "[REDACTED_EMAIL]", payload)
        s = re.sub(r"(\+?254|0)(7|1)\d{8}\b", "[REDACTED_PHONE]", s)
        s = re.sub(r"\b\d{8}\b", "[REDACTED_ID]", s)
        return s
    return payload


class _NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


class KenyaNotifyClient:
    def __init__(
        self, base_url: str = "http://localhost:8092", *,
        api_token: Optional[str] = None, timeout: float = 15,
    ) -> None:
        self.base_url = base_url.rstrip("/")
        url = urllib.parse.urlsplit(self.base_url)
        if url.scheme not in ("http", "https") or not url.hostname or url.username is not None or url.query or url.fragment:
            raise ValueError("base_url must be an HTTP(S) URL without credentials, query, or fragment")
        if timeout <= 0:
            raise ValueError("timeout must be positive")
        self._token = (api_token or "").strip()
        self._timeout = timeout
        self._opener = urllib.request.build_opener(_NoRedirect())

    def health(self) -> Dict[str, Any]:
        return self._request("GET", PREDEFINED_ROUTES["system.health"])

    def list_routes(self) -> Dict[str, Any]:
        return self._request("GET", PREDEFINED_ROUTES["system.routes"])

    def normalize_phone(self, phone: str) -> Dict[str, Any]:
        return self._request("POST", PREDEFINED_ROUTES["phone.normalize"], {"phone": phone})

    def send(self, payload: Dict[str, Any]) -> Dict[str, Any]:
        return self._request("POST", PREDEFINED_ROUTES["messages"], payload)

    def send_batch(self, messages: List[Dict[str, Any]]) -> Dict[str, Any]:
        return self._request("POST", PREDEFINED_ROUTES["messages.batch"], {"messages": messages})

    def render_template(self, tenant_id: str, code: str, locale: str = "en", vars: Optional[Dict[str, Any]] = None) -> Dict[str, Any]:
        return self._request("POST", PREDEFINED_ROUTES["templates.render"], {
            "tenant_id": tenant_id, "code": code, "locale": locale, "vars": vars or {},
        })

    def record_opt_out(self, tenant_id: str, recipient: str, channel: str = "all", keyword: str = "STOP") -> Dict[str, Any]:
        return self._request("POST", PREDEFINED_ROUTES["optouts"], {
            "tenant_id": tenant_id, "recipient": recipient, "channel": channel, "keyword": keyword,
        })

    def check_opt_out(self, tenant_id: str, recipient: str, channel: str = "sms") -> Dict[str, Any]:
        qs = urllib.parse.urlencode({"tenant_id": tenant_id, "recipient": recipient, "channel": channel})
        return self._request("GET", f"{PREDEFINED_ROUTES['optouts.check']}?{qs}")

    def verify_audit_chain(self, tenant_id: str = "") -> Dict[str, Any]:
        qs = f"?tenant_id={urllib.parse.quote(tenant_id)}" if tenant_id else ""
        return self._request("GET", f"{PREDEFINED_ROUTES['audit.verify']}{qs}")

    def run_verification(self, tenant_id: str = "python-verify") -> Dict[str, Any]:
        return self._request("POST", PREDEFINED_ROUTES["system.verify"], {"tenant_id": tenant_id})

    def _request(self, method: str, path: str, payload: Optional[Dict[str, Any]] = None) -> Dict[str, Any]:
        data = json.dumps(payload).encode("utf-8") if payload is not None else None
        headers = {"Accept": "application/json"}
        if data is not None:
            headers["Content-Type"] = "application/json"
        if self._token:
            headers["Authorization"] = f"Bearer {self._token}"
        req = urllib.request.Request(
            f"{self.base_url}{path}", data=data, headers=headers, method=method,
        )
        with self._opener.open(req, timeout=self._timeout) as resp:
            return json.loads(resp.read().decode("utf-8"))
