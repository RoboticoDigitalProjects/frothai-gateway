// Server-side Node.js with fetch. Never ship this key to a browser/mobile client.
const base = process.env.FROTH_BASE_URL?.replace(/\/+$/, "");
const key = process.env.FROTH_API_KEY;
const alias = process.env.FROTH_MODEL_ALIAS;
if (!base?.endsWith("/v1") || !key || !alias) {
  throw new Error("Set FROTH_BASE_URL ending in /v1, FROTH_API_KEY and FROTH_MODEL_ALIAS.");
}
const url = new URL(base);
if (url.username || url.password || url.search || url.hash ||
    (url.protocol !== "https:" && !(url.protocol === "http:" && ["localhost", "127.0.0.1", "[::1]"].includes(url.hostname)))) {
  throw new Error("Use an approved verified HTTPS base URL; HTTP is for localhost tests only.");
}
const variables = JSON.parse(process.env.FROTH_VARIABLES_JSON || "{}");
if (!variables || Array.isArray(variables) || typeof variables !== "object") {
  throw new Error("FROTH_VARIABLES_JSON must be a JSON object.");
}
const response = await fetch(`${base}/chat/completions`, {
  method: "POST",
  redirect: "error",
  signal: AbortSignal.timeout(75000),
  headers: { Authorization: `Bearer ${key}`, "Content-Type": "application/json" },
  body: JSON.stringify({
    model: alias,
    messages: [{ role: "user", content: process.env.FROTH_MESSAGE || "Explain a VPN in two sentences." }],
    variables, max_tokens: 150, temperature: 0.3, stream: false,
  }),
});
let body;
try { body = await response.json(); }
catch { throw new Error(`Non-JSON gateway/infrastructure response; HTTP ${response.status}`); }
const receipt = body.frothai || {};
const trace = receipt.trace_id || body.trace_id || response.headers.get("X-Froth-Trace-ID") || response.headers.get("X-Plac-Trace-ID");
if (!response.ok) {
  console.error(JSON.stringify({ status: response.status, type: body.error?.type, message: body.error?.message, trace_id: trace }));
  process.exitCode = 1;
} else {
  // Demo output only. Do not log sensitive answers in a production service.
  console.log(body.choices[0].message.content);
  console.log(JSON.stringify({ trace_id: trace, request_id: receipt.request_id, usage: body.usage, cache: receipt.cache, cost_status: receipt.cost_status }));
}
