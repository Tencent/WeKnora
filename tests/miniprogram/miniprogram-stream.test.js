const assert = require("node:assert/strict");
const test = require("node:test");
const {
  batchDeleteSessions,
  clearSessionMessages,
  deleteSession,
  listSessions,
  loadMessages,
  pinSession,
  renameSession,
  stopSession,
  streamKnowledgeChat,
  transcribeVoice,
  unpinSession
} = require("../../miniprogram/utils/request");
const {
  createSSEParser,
  extractAnswerEvent,
  extractStreamEvent
} = require("../../miniprogram/utils/sse");
const { renderMarkdown } = require("../../miniprogram/utils/markdown");

function mockWx(overrides = {}) {
  return {
    getStorageSync() {
      return { apiKey: "sk-test", baseUrl: "https://weknora.example.com" };
    },
    request(options) {
      options.success({ statusCode: 200, data: {} });
    },
    ...overrides
  };
}

test("createSSEParser handles chunks split across event boundaries", () => {
  const events = [];
  const parser = createSSEParser((event) => events.push(event));
  parser.feed('event: message\ndata: {"response_type":"ans');
  parser.feed('wer","content":"Hel"}\n\n');
  parser.feed('event: message\ndata: {"response_type":"answer","content":"lo"}\n\n');
  parser.flush();

  assert.equal(events.length, 2);
  assert.equal(
    events.map((event) => extractAnswerEvent(event)).join(""),
    "Hello"
  );
});

test("extractStreamEvent classifies thinking, tool calls and errors", () => {
  const thinking = extractStreamEvent({
    event: "message",
    data: JSON.stringify({ response_type: "thinking", content: "let me check" })
  });
  assert.equal(thinking.kind, "thinking");
  assert.equal(thinking.content, "let me check");

  const toolCall = extractStreamEvent({
    event: "message",
    data: JSON.stringify({
      response_type: "tool_call",
      data: { tool_call_id: "c1", tool_name: "search" }
    })
  });
  assert.equal(toolCall.kind, "tool_call");
  assert.equal(toolCall.id, "c1");
  assert.equal(toolCall.toolName, "search");

  const error = extractStreamEvent({
    event: "message",
    data: JSON.stringify({ response_type: "error", message: "failed" })
  });
  assert.equal(error.kind, "error");
  assert.equal(error.content, "failed");
});

test("renderMarkdown converts headings, bold and links", () => {
  const html = renderMarkdown("# Title\n\n**bold** and [link](https://example.com)");
  assert.match(html, /<h1[^>]*>Title<\/h1>/);
  assert.match(html, /<strong>bold<\/strong>/);
  assert.match(html, /href="https:\/\/example.com"/);
});

test("session helpers target the expected WeKnora endpoints", async () => {
  const captured = [];
  global.wx = mockWx({
    request(options) {
      captured.push(options);
      options.success({ statusCode: 200, data: { data: [] } });
    }
  });

  await listSessions(2, 10);
  await loadMessages("s1", 20, "2026-01-01T00:00:00Z");
  await renameSession("s1", "New Title");
  await pinSession("s1");
  await unpinSession("s1");
  await clearSessionMessages("s1");
  await batchDeleteSessions(["s1", "s2"]);
  await stopSession("s1", "m1");
  await deleteSession("s1");

  assert.deepEqual(
    captured.map((item) => `${item.method} ${item.url}`),
    [
      "GET https://weknora.example.com/api/v1/sessions?page=2&page_size=10",
      "GET https://weknora.example.com/api/v1/messages/s1/load?limit=20&before_time=2026-01-01T00%3A00%3A00Z",
      "PUT https://weknora.example.com/api/v1/sessions/s1",
      "POST https://weknora.example.com/api/v1/sessions/s1/pin",
      "DELETE https://weknora.example.com/api/v1/sessions/s1/pin",
      "DELETE https://weknora.example.com/api/v1/sessions/s1/messages",
      "DELETE https://weknora.example.com/api/v1/sessions/batch",
      "POST https://weknora.example.com/api/v1/sessions/s1/stop",
      "DELETE https://weknora.example.com/api/v1/sessions/s1"
    ]
  );
  assert.deepEqual(captured[2].data, { title: "New Title" });
  assert.deepEqual(captured[6].data, { ids: ["s1", "s2"] });
  assert.deepEqual(captured[7].data, { message_id: "m1" });
});

test("streamKnowledgeChat enables chunked SSE and includes agent id", async () => {
  let captured;
  global.wx = mockWx({
    request(options) {
      captured = options;
      options.success({ statusCode: 200, data: "" });
      return { onChunkReceived() {}, abort() {} };
    }
  });

  await streamKnowledgeChat("s1", "hello", "kb-1", {}, [{ data: "base64" }]).promise;

  assert.equal(captured.enableChunked, true);
  assert.equal(captured.header.Accept, "text/event-stream");
  assert.equal(captured.method, "POST");
  assert.equal(captured.url, "https://weknora.example.com/api/v1/knowledge-chat/s1");
  assert.equal(captured.data.agent_id, "builtin-quick-answer");
  assert.deepEqual(captured.data.knowledge_base_ids, ["kb-1"]);
  assert.deepEqual(captured.data.images, [{ data: "base64" }]);
});

test("transcribeVoice uploads with API key header and agent id", async () => {
  let captured;
  global.wx = mockWx({
    uploadFile(options) {
      captured = options;
      options.success({ statusCode: 200, data: JSON.stringify({ success: true, data: { text: "hi" } }) });
    }
  });

  const result = await transcribeVoice("/tmp/audio.silk", "zh");
  assert.equal(captured.url, "https://weknora.example.com/api/v1/sessions/transcriptions");
  assert.equal(captured.header["X-API-Key"], "sk-test");
  assert.equal(captured.formData.agent_id, "builtin-quick-answer");
  assert.equal(captured.formData.locale, "zh");
  assert.deepEqual(result, { text: "hi" });
});
