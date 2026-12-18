"""Python 3 standard-library example. Use a backend-only Froth inference key."""
import json
import os
import sys
import urllib.error
import urllib.parse
import urllib.request


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *args, **kwargs):
        return None


def main():
    base = os.environ["FROTH_BASE_URL"].rstrip("/")
    key = os.environ["FROTH_API_KEY"]
    alias = os.environ["FROTH_MODEL_ALIAS"]
    if not base.endswith("/v1") or not key or not alias:
        raise ValueError("Set FROTH_BASE_URL ending in /v1, FROTH_API_KEY and FROTH_MODEL_ALIAS.")
    parsed = urllib.parse.urlsplit(base)
    if parsed.username or parsed.password or parsed.query or parsed.fragment or parsed.scheme not in ("http", "https"):
        raise ValueError("Use an approved HTTP(S) base URL without embedded credentials, query or fragment.")
    if parsed.scheme != "https" and parsed.hostname not in ("localhost", "127.0.0.1", "::1"):
        raise ValueError("Use verified HTTPS outside a local test.")
    variables = json.loads(os.environ.get("FROTH_VARIABLES_JSON", "{}"))
    if not isinstance(variables, dict):
        raise ValueError("FROTH_VARIABLES_JSON must be a JSON object.")
    payload = {
        "model": alias,
        "messages": [{"role": "user", "content": os.environ.get("FROTH_MESSAGE", "Explain a VPN in two sentences.")}],
        "max_tokens": 150,
        "temperature": 0.3,
        "stream": False,
        "variables": variables,
    }
    request = urllib.request.Request(
        base + "/chat/completions", data=json.dumps(payload).encode(),
        headers={"Authorization": "Bearer " + key, "Content-Type": "application/json"}, method="POST",
    )
    opener = urllib.request.build_opener(NoRedirect())
    try:
        response = opener.open(request, timeout=75)
    except urllib.error.HTTPError as error:
        response = error
    with response:
        raw = response.read()
        try:
            body = json.loads(raw)
        except ValueError:
            print("Non-JSON gateway/infrastructure response; HTTP", response.code, file=sys.stderr)
            return 1
        receipt = body.get("frothai") or {}
        trace = receipt.get("trace_id") or body.get("trace_id") or response.headers.get("X-Froth-Trace-ID") or response.headers.get("X-Plac-Trace-ID")
        if response.code >= 300:
            safe_error = body.get("error") or {}
            print(json.dumps({"status": response.code, "type": safe_error.get("type"), "message": safe_error.get("message"), "trace_id": trace}), file=sys.stderr)
            return 1
        # Demo output only. Do not log sensitive answers in a production service.
        print(body["choices"][0]["message"]["content"])
        print(json.dumps({"trace_id": trace, "request_id": receipt.get("request_id"), "usage": body.get("usage"), "cache": receipt.get("cache"), "cost_status": receipt.get("cost_status")}))
        return 0


if __name__ == "__main__":
    try:
        sys.exit(main())
    except (KeyError, ValueError, urllib.error.URLError) as error:
        print("Configuration/network error:", type(error).__name__, "— check the approved URL, secret, alias and connectivity.", file=sys.stderr)
        sys.exit(1)
