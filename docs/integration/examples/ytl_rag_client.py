"""YTL RAG integration. Requires requests. Provider credentials stay in Froth."""
import json
import logging
import os
from urllib.parse import urlsplit

import requests

logger = logging.getLogger(__name__)


class FrothGatewayError(RuntimeError):
    """Safe error for application handling; no provider response or RAG text."""
    def __init__(self, message, status_code=None, trace_id=None):
        super().__init__(message)
        self.status_code = status_code
        self.trace_id = trace_id


def build_messages(context, question, history=None, is_duplicate_check=False, account_id=None):
    if not isinstance(context, str):
        raise ValueError("context must be text")
    if not isinstance(question, str) or not question.strip():
        raise ValueError("question must be nonempty text")
    if history is not None and not isinstance(history, list):
        raise ValueError("history must be a list")
    messages = [{"role": "system", "content": f"KB Relevant context:\n{context}"}]
    # Preserve the original last-six-entry boundary. Six pairs contain 12 messages.
    for turn in (history or [])[-6:]:
        if hasattr(turn, "model_dump"):
            turn = turn.model_dump()
        elif hasattr(turn, "dict"):
            turn = turn.dict()
        if not isinstance(turn, dict):
            raise ValueError("Each history entry must be a message or user/assistant pair")
        if "role" in turn:
            if turn.get("role") not in ("user", "assistant"):
                raise ValueError("History roles must be user or assistant")
            entries = [(turn["role"], turn.get("content"))]
        elif "user" in turn or "assistant" in turn:
            entries = [(role, turn[role]) for role in ("user", "assistant") if role in turn]
        else:
            raise ValueError("Unrecognized history entry")
        for role, content in entries:
            if not isinstance(content, str) or not content.strip():
                raise ValueError("History content must be nonempty text")
            messages.append({"role": role, "content": content})
    text = (f"Detect duplicate ticket for account_id {account_id}\nUser description: {question}"
            if is_duplicate_check and account_id else question)
    messages.append({"role": "user", "content": text})
    return messages


def resolve_alias(config_id, prompt_id):
    """Exact mapping avoids silently choosing a different prompt or config."""
    config_id = config_id or os.environ.get("PORTKEY_CONFIG_ID")
    if not config_id:
        raise ValueError("Supply the legacy config ID or PORTKEY_CONFIG_ID")
    with open(os.environ["FROTH_ROUTE_MAP_FILE"], encoding="utf-8") as source:
        mapping = json.load(source)
    matches = [r for r in mapping["routes"]
               if r["portkey_config_id"] == config_id and r.get("prompt_id") == prompt_id]
    if len(matches) != 1 or not matches[0].get("froth_alias"):
        raise ValueError("Expected exactly one approved config/prompt-to-alias mapping")
    return matches[0]["froth_alias"]


def call_froth_llm(context, question=None, model_alias=None, history=None,
                   is_duplicate_check=False, account_id=None, english_query=None,
                   prompt_variables=None):
    """Return the complete OpenAI-compatible response; raise on failure.

    english_query remains unused, matching the original integration.
    The selected config owns its pinned prompt, guards and model override.
    """
    alias = model_alias or os.environ.get("FROTH_MODEL_ALIAS")
    if not isinstance(alias, str) or not alias.strip():
        raise ValueError("Supply a Froth config alias")
    base = os.environ["FROTH_BASE_URL"].rstrip("/")
    key = os.environ["FROTH_API_KEY"]
    url = urlsplit(base)
    if (url.scheme not in ("http", "https") or not url.hostname or url.username
            or url.password or url.query or url.fragment or not url.path.endswith("/v1")):
        raise ValueError("Use an approved base URL ending in /v1 without credentials/query/fragment")
    if url.scheme != "https" and url.hostname not in ("localhost", "127.0.0.1", "::1"):
        raise ValueError("Use verified HTTPS outside local tests")
    if not key.strip():
        raise ValueError("FROTH_API_KEY is required")
    if prompt_variables is not None and not isinstance(prompt_variables, dict):
        raise ValueError("prompt_variables must be a JSON object")
    payload = {"model": alias, "temperature": 0.2, "stream": False,
               "messages": build_messages(context, question, history,
                                          is_duplicate_check, account_id)}
    if prompt_variables is not None:
        payload["variables"] = prompt_variables
    # One client attempt: retries belong to the gateway. Never forward keys to redirects.
    try:
        response = requests.post(base + "/chat/completions", json=payload,
                                 headers={"Authorization": "Bearer " + key,
                                          "Content-Type": "application/json"},
                                 timeout=(5, 75), allow_redirects=False)
    except requests.Timeout:
        logger.warning("Froth request timed out")
        raise FrothGatewayError("Gateway request timed out") from None
    except requests.RequestException:
        logger.warning("Froth connection failed")
        raise FrothGatewayError("Gateway connection failed") from None
    try:
        with response:
            try:
                data = response.json()
            except ValueError:
                raise FrothGatewayError("Gateway returned non-JSON", response.status_code) from None
            if not isinstance(data, dict):
                raise FrothGatewayError("Unexpected gateway response", response.status_code)
            receipt = data.get("frothai")
            trace = (receipt.get("trace_id") if isinstance(receipt, dict) else None)
            trace = trace or data.get("trace_id") or response.headers.get("X-Froth-Trace-ID") or response.headers.get("X-Plac-Trace-ID")
            # Only validated trace IDs enter logs or application errors.
            if not isinstance(trace, str) or len(trace) > 128 or not all(c.isalnum() or c in "-_" for c in trace):
                trace = None
            logger.info("Froth request completed status=%s trace_id=%s", response.status_code, trace)
            if not 200 <= response.status_code < 300:
                raise FrothGatewayError("Gateway rejected or failed the request", response.status_code, trace)
            if "choices" not in data:
                raise FrothGatewayError("Unexpected chat response", response.status_code, trace)
            return data
    finally:
        response.close()


def call_portkey_llm(context, question=None, PORTKEY_CONFIG_ID=None, history=None,
                     prompt_id=None, is_duplicate_check=False, account_id=None,
                     english_query=None):
    """Migration adapter retaining the old name/arguments, but using only Froth.

    Unlike the original function, errors raise FrothGatewayError/ValueError.
    Translate these at your application's HTTP boundary; see the migration guide.
    """
    return call_froth_llm(context, question, resolve_alias(PORTKEY_CONFIG_ID, prompt_id),
                          history, is_duplicate_check, account_id, english_query)
