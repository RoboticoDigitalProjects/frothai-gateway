"""Offline contract tests; no provider calls, database or gateway required."""
import importlib.util
import json
import os
from pathlib import Path
import tempfile
import unittest
from unittest.mock import MagicMock, patch

spec = importlib.util.spec_from_file_location("rag", Path(__file__).resolve().parents[1] / "ytl_rag_client.py")
rag = importlib.util.module_from_spec(spec)
spec.loader.exec_module(rag)


class RAGTests(unittest.TestCase):
    def test_history_and_order(self):
        messages = rag.build_messages("KB", "Q", [{"user": "U", "assistant": "A"}])
        self.assertEqual(messages, [{"role": "system", "content": "KB Relevant context:\nKB"},
                                   {"role": "user", "content": "U"},
                                   {"role": "assistant", "content": "A"},
                                   {"role": "user", "content": "Q"}])
        history = [{"role": "user", "content": str(i)} for i in range(8)]
        self.assertEqual(rag.build_messages("", "Q", history)[1]["content"], "2")

    def test_pydantic_formats(self):
        class V2:
            def model_dump(self): return {"role": "user", "content": "v2"}
        class V1:
            def dict(self): return {"role": "assistant", "content": "v1"}
        self.assertEqual(len(rag.build_messages("", "Q", [V2(), V1()])), 4)

    def test_invalid_inputs(self):
        for history in [[{"role": "system", "content": "override"}], [{"bad": "shape"}], [4], "bad"]:
            with self.assertRaises(ValueError): rag.build_messages("", "Q", history)
        with self.assertRaises(ValueError): rag.build_messages("", None)

    def test_duplicate(self):
        self.assertEqual(rag.build_messages("", "Q", is_duplicate_check=True, account_id="42")[-1]["content"],
                         "Detect duplicate ticket for account_id 42\nUser description: Q")
        self.assertEqual(rag.build_messages("", "Q", is_duplicate_check=True)[-1]["content"], "Q")

    def test_exact_mapping(self):
        with tempfile.TemporaryDirectory() as folder:
            path = Path(folder) / "routes.json"
            path.write_text(json.dumps({"routes": [{"portkey_config_id": "old", "prompt_id": None, "froth_alias": "plain"}]}))
            with patch.dict(os.environ, {"FROTH_ROUTE_MAP_FILE": str(path)}):
                self.assertEqual(rag.resolve_alias("old", None), "plain")
                with self.assertRaises(ValueError): rag.resolve_alias("old", "different-prompt")

    def response(self, status=200, body=None):
        response = MagicMock()
        response.__enter__.return_value = response
        response.status_code = status
        response.headers = {}
        response.json.return_value = body if body is not None else {"choices": [], "usage": {"total_tokens": 4}, "frothai": {"trace_id": "abc123"}}
        return response

    @patch.dict(os.environ, {"FROTH_BASE_URL": "https://example.invalid/v1", "FROTH_API_KEY": "dummy-test-key"})
    def test_request_contract(self):
        with patch.object(rag.requests, "post", return_value=self.response()) as post:
            with self.assertLogs(rag.logger, level="INFO") as logs:
                result = rag.call_froth_llm("private-KB", "private-Q", "approved-alias", prompt_variables={"topic": "vpn"})
            self.assertIn("usage", result)
            post.assert_called_once()
            args, kwargs = post.call_args
            self.assertEqual(args[0], "https://example.invalid/v1/chat/completions")
            self.assertEqual(kwargs["headers"], {"Authorization": "Bearer dummy-test-key", "Content-Type": "application/json"})
            self.assertEqual(kwargs["timeout"], (5, 75))
            self.assertFalse(kwargs["allow_redirects"])
            self.assertEqual(kwargs["json"]["model"], "approved-alias")
            self.assertNotIn("prompt_id", kwargs["json"])
            self.assertNotIn("max_tokens", kwargs["json"])
            for sensitive in ("private-KB", "private-Q", "dummy-test-key"):
                self.assertNotIn(sensitive, str(logs.output))

    @patch.dict(os.environ, {"FROTH_BASE_URL": "https://example.invalid/v1", "FROTH_API_KEY": "dummy-test-key"})
    def test_failures_are_safe_no_retry(self):
        for status in (302, 403, 429, 502):
            with patch.object(rag.requests, "post", return_value=self.response(status, {"error": "secret-provider-body"})) as post:
                with self.assertRaises(rag.FrothGatewayError) as error:
                    rag.call_froth_llm("KB", "Q", "alias")
                self.assertEqual(error.exception.status_code, status)
                self.assertNotIn("secret", str(error.exception))
                post.assert_called_once()
        for exc in (rag.requests.Timeout("secret"), rag.requests.ConnectionError("secret")):
            with patch.object(rag.requests, "post", side_effect=exc) as post:
                with self.assertRaises(rag.FrothGatewayError) as error:
                    rag.call_froth_llm("KB", "Q", "alias")
                self.assertNotIn("secret", str(error.exception))
                post.assert_called_once()
        response = self.response()
        response.json.side_effect = ValueError("secret-html")
        with patch.object(rag.requests, "post", return_value=response):
            with self.assertRaises(rag.FrothGatewayError): rag.call_froth_llm("", "Q", "alias")


if __name__ == "__main__":
    unittest.main()
