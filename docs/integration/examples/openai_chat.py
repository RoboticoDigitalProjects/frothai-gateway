"""Requires the application's reviewed/locked openai Python dependency."""
import json
import os
from openai import OpenAI

client = OpenAI(
    api_key=os.environ["FROTH_API_KEY"],
    base_url=os.environ["FROTH_BASE_URL"],
    timeout=75.0,
    max_retries=0,
)
variables = json.loads(os.environ.get("FROTH_VARIABLES_JSON", "{}"))
if not isinstance(variables, dict):
    raise ValueError("Variables must be a JSON object.")
answer = client.chat.completions.create(
    model=os.environ["FROTH_MODEL_ALIAS"],
    messages=[{"role": "user", "content": os.environ.get("FROTH_MESSAGE", "Explain a VPN in two sentences.")}],
    max_tokens=150,
    temperature=0.3,
    stream=False,
    extra_body={"variables": variables},
)
print(answer.choices[0].message.content)
receipt = (answer.model_extra or {}).get("frothai", {})
print("Trace:", receipt.get("trace_id"))
