"""Python SDK quickstart for Kenya Notify."""

from __future__ import annotations

import os
from kenya_notify import KenyaNotifyClient, normalize_kenyan_phone


def main() -> None:
    print("1. Normalized local:", normalize_kenyan_phone("0712345678"))
    url = os.environ.get("KN_URL")
    if not url:
        print("2. Set KN_URL=http://localhost:8092 to exercise live calls.")
        return
    c = KenyaNotifyClient(url, api_token=os.getenv("KENYA_NOTIFY_API_TOKEN"))
    print("2. Health:", c.health())
    print("3. Verification:", c.run_verification("python-kn")["passed"])


if __name__ == "__main__":
    main()
