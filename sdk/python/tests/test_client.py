import json
import threading
import unittest
import urllib.error
from http.server import BaseHTTPRequestHandler, HTTPServer

from kenya_notify import (
    PREDEFINED_ROUTES,
    KenyaNotifyClient,
    normalize_kenyan_phone,
    redact_kenya_pii,
)


class _Handler(BaseHTTPRequestHandler):
    def do_GET(self):
        if self.headers.get("Authorization") != "Bearer test-token":
            self._send(401, {"error": "authentication required"})
            return
        p = self.path.split("?", 1)[0]
        if p == PREDEFINED_ROUTES["system.health"]:
            self._send(200, {"status": "ok"})
        elif p == PREDEFINED_ROUTES["system.routes"]:
            self._send(200, {"routes": [{"id": "system.health"}]})
        elif p == PREDEFINED_ROUTES["optouts.check"]:
            self._send(200, {"opted_out": False})
        elif p == PREDEFINED_ROUTES["audit.verify"]:
            self._send(200, {"valid": True})
        else:
            self._send(404, {"error": "not found"})

    def do_POST(self):
        if self.headers.get("Authorization") != "Bearer test-token":
            self._send(401, {"error": "authentication required"})
            return
        p = self.path.split("?", 1)[0]
        if p == PREDEFINED_ROUTES["phone.normalize"]:
            self._send(200, {"e164": "+254712345678", "carrier": "safaricom"})
        elif p == PREDEFINED_ROUTES["system.verify"]:
            self._send(200, {"passed": True})
        elif p == PREDEFINED_ROUTES["messages.batch"]:
            self._send(200, {"succeeded": 1, "failed": 0})
        elif p == PREDEFINED_ROUTES["templates.render"]:
            self._send(200, {"body": "Habari Jane"})
        else:
            self._send(201, {"id": "msg_py_1", "status": "sent"})

    def log_message(self, format, *args):
        return

    def _send(self, code, obj):
        raw = json.dumps(obj).encode("utf-8")
        self.send_response(code)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(raw)))
        self.end_headers()
        self.wfile.write(raw)


class TestKenyaNotifyPythonSDK(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.srv = HTTPServer(("127.0.0.1", 0), _Handler)
        cls.th = threading.Thread(target=cls.srv.serve_forever, daemon=True)
        cls.th.start()
        cls.url = f"http://127.0.0.1:{cls.srv.server_port}"

    @classmethod
    def tearDownClass(cls):
        cls.srv.shutdown()
        cls.srv.server_close()

    def test_phone_and_redaction(self):
        self.assertEqual(normalize_kenyan_phone("0712 345 678"), "+254712345678")
        with self.assertRaises(ValueError):
            normalize_kenyan_phone("+447911123456")
        red = redact_kenya_pii({"otp": "123456", "note": "Call 0712345678 ID 29384756"})
        self.assertEqual(red["otp"], "[REDACTED]")
        self.assertIn("[REDACTED_PHONE]", red["note"])
        self.assertIn("[REDACTED_ID]", red["note"])

    def test_http_client(self):
        with self.assertRaises(urllib.error.HTTPError) as exc:
            KenyaNotifyClient(self.url).health()
        self.assertEqual(exc.exception.code, 401)
        c = KenyaNotifyClient(self.url, api_token="test-token")
        self.assertEqual(c.health()["status"], "ok")
        self.assertEqual(c.normalize_phone("0712345678")["carrier"], "safaricom")
        self.assertEqual(c.send({"recipient": "0712345678", "body": "Hi"})["status"], "sent")
        self.assertEqual(c.send_batch([{"recipient": "0712345678", "body": "Hi"}])["succeeded"], 1)
        self.assertIn("Habari", c.render_template("gck", "otp_verify", "sw")["body"])
        self.assertFalse(c.check_opt_out("gck", "+254712345678")["opted_out"])
        self.assertTrue(c.verify_audit_chain("gck")["valid"])
        self.assertTrue(c.run_verification("gck")["passed"])


if __name__ == "__main__":
    unittest.main()
