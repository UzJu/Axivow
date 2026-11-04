// Minimal DeepSeek Messages-compatible mock for CI only.
//
// It forces one `bash` tool call on the first request and returns a final text
// after the tool result. It makes no model decision and stores no content.

import { createServer } from "node:http";

const port = Number(process.env.MOCK_PORT || 18765);
let requestCount = 0;
let toolRequests = 0;
let finalRequests = 0;

function sse(res, events) {
  res.writeHead(200, {
    "content-type": "text/event-stream",
    "cache-control": "no-cache",
    connection: "keep-alive",
  });
  for (const [event, data] of events) {
    res.write(`event: ${event}\ndata: ${JSON.stringify(data)}\n\n`);
  }
  res.end();
}

function hasToolResult(body) {
  const messages = Array.isArray(body?.messages) ? body.messages : [];
  for (const message of messages) {
    const content = Array.isArray(message?.content) ? message.content : [];
    if (content.some((block) => block?.type === "tool_result")) return true;
  }
  return false;
}

function messageStart() {
  return [
    "message_start",
    {
      type: "message_start",
      message: {
        id: `msg_${requestCount}`,
        type: "message",
        role: "assistant",
        model: "deepseek-flash",
        content: [],
        stop_reason: null,
        stop_sequence: null,
        usage: { input_tokens: 10, output_tokens: 1 },
      },
    },
  ];
}

function toolCallEvents(toolName, input) {
  return [
    messageStart(),
    [
      "content_block_start",
      {
        type: "content_block_start",
        index: 0,
        content_block: { type: "tool_use", id: "toolu_ci_1", name: toolName, input: {} },
      },
    ],
    [
      "content_block_delta",
      {
        type: "content_block_delta",
        index: 0,
        delta: {
          type: "input_json_delta",
          partial_json: JSON.stringify(input),
        },
      },
    ],
    ["content_block_stop", { type: "content_block_stop", index: 0 }],
    [
      "message_delta",
      {
        type: "message_delta",
        delta: { stop_reason: "tool_use", stop_sequence: null },
        usage: { output_tokens: 20 },
      },
    ],
    ["message_stop", { type: "message_stop" }],
  ];
}

function textEvents(text) {
  return [
    messageStart(),
    [
      "content_block_start",
      {
        type: "content_block_start",
        index: 0,
        content_block: { type: "text", text: "" },
      },
    ],
    [
      "content_block_delta",
      {
        type: "content_block_delta",
        index: 0,
        delta: { type: "text_delta", text },
      },
    ],
    ["content_block_stop", { type: "content_block_stop", index: 0 }],
    [
      "message_delta",
      {
        type: "message_delta",
        delta: { stop_reason: "end_turn", stop_sequence: null },
        usage: { output_tokens: 5 },
      },
    ],
    ["message_stop", { type: "message_stop" }],
  ];
}

const server = createServer((req, res) => {
  if (req.method === "POST" && req.url?.endsWith("/v1/messages")) {
    let raw = "";
    req.on("data", (chunk) => {
      raw += chunk;
    });
    req.on("end", () => {
      requestCount += 1;
      let body = {};
      try {
        body = JSON.parse(raw);
      } catch {
        res.writeHead(400).end("bad json");
        return;
      }
      if (hasToolResult(body)) {
        finalRequests += 1;
        sse(res, textEvents("CI mock finished"));
        return;
      }
      toolRequests += 1;
      // Use the cross-platform `write` tool by default: bash is disabled on
      // Windows and pwsh is disabled elsewhere. MOCK_TOOL_JSON overrides the
      // input for the tamper phase.
      const toolName = process.env.MOCK_TOOL_NAME || "write";
      let input = { file_path: "dsh-marker.txt", content: "axivow" };
      if (process.env.MOCK_TOOL_JSON) {
        try {
          input = JSON.parse(process.env.MOCK_TOOL_JSON);
        } catch {
          // Keep the default input when the override is malformed.
        }
      }
      sse(res, toolCallEvents(toolName, input));
    });
    return;
  }
  if (req.method === "GET" && req.url === "/stats") {
    res.writeHead(200, { "content-type": "application/json" });
    res.end(JSON.stringify({ requestCount, toolRequests, finalRequests }));
    return;
  }
  res.writeHead(404).end();
});

server.listen(port, "127.0.0.1", () => {
  console.log(`mock-deepseek listening on ${port}`);
});
