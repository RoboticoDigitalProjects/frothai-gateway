// Requires the application's reviewed/locked openai Node dependency; backend only.
import OpenAI from "openai";

const client = new OpenAI({
  apiKey: process.env.FROTH_API_KEY,
  baseURL: process.env.FROTH_BASE_URL,
  timeout: 75000,
  maxRetries: 0,
});
const { data, response } = await client.chat.completions.create({
  model: process.env.FROTH_MODEL_ALIAS,
  messages: [{ role: "user", content: process.env.FROTH_MESSAGE || "Explain a VPN in two sentences." }],
  max_tokens: 150,
  temperature: 0.3,
  stream: false,
}).withResponse();
console.log(data.choices[0].message.content);
console.log("Trace:", response.headers.get("X-Froth-Trace-ID"));
