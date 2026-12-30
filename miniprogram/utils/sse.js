function parseSSE(raw) {
  if (!raw || typeof raw !== "string") {
    return [];
  }

  return raw
    .split(/\n\n+/)
    .map((block) => block.trim())
    .filter(Boolean)
    .map((block) => {
      const event = { event: "message", data: "" };
      block.split(/\n/).forEach((line) => {
        if (line.startsWith("event:")) {
          event.event = line.slice(6).trim();
        }
        if (line.startsWith("data:")) {
          event.data += line.slice(5).trim();
        }
      });
      return event;
    })
    .filter((event) => event.data);
}

function collectAnswerFromSSE(raw) {
  return parseSSE(raw).reduce((answer, event) => {
    try {
      const payload = JSON.parse(event.data);
      if (payload.response_type === "answer" && payload.content) {
        return answer + payload.content;
      }
    } catch (error) {
      return answer;
    }
    return answer;
  }, "");
}

function createSSEParser(onEvent) {
  let buffer = "";

  function feed(chunk) {
    buffer += chunk || "";
    let separatorIndex = buffer.search(/\r?\n\r?\n/);

    while (separatorIndex >= 0) {
      const block = buffer.slice(0, separatorIndex).trim();
      buffer = buffer.slice(separatorIndex).replace(/^\r?\n\r?\n/, "");

      if (block) {
        const event = { event: "message", data: "" };
        block.split(/\r?\n/).forEach((line) => {
          if (line.startsWith("event:")) {
            event.event = line.slice(6).trim();
          } else if (line.startsWith("data:")) {
            event.data += line.slice(5).trim();
          }
        });

        if (event.data) {
          onEvent && onEvent(event);
        }
      }

      separatorIndex = buffer.search(/\r?\n\r?\n/);
    }
  }

  function flush() {
    const block = buffer.trim();
    buffer = "";
    if (!block) {
      return;
    }

    const event = { event: "message", data: "" };
    block.split(/\r?\n/).forEach((line) => {
      if (line.startsWith("event:")) {
        event.event = line.slice(6).trim();
      } else if (line.startsWith("data:")) {
        event.data += line.slice(5).trim();
      }
    });
    if (event.data) {
      onEvent && onEvent(event);
    }
  }

  return { feed, flush };
}

function extractAnswerEvent(event) {
  if (!event || !event.data) {
    return null;
  }

  try {
    const payload = JSON.parse(event.data);
    if (payload.response_type === "answer" && payload.content) {
      return payload.content;
    }
    if (payload.response_type === "error" || payload.error) {
      return {
        error:
          payload.content ||
          (payload.error && payload.error.message) ||
          payload.message ||
          "answer failed"
      };
    }
    return null;
  } catch (error) {
    return null;
  }
}

// 结构化解析流事件：区分最终回答、推理思考、错误、工具调用/结果、进度。
function extractStreamEvent(event) {
  if (!event || !event.data) {
    return null;
  }

  let payload;
  try {
    payload = JSON.parse(event.data);
  } catch (error) {
    return null;
  }

  const data = payload.data || {};
  const type = payload.response_type || payload.type;
  const assistantId =
    payload.assistant_message_id || data.assistant_message_id || "";

  if (type === "error" || payload.error) {
    return {
      kind: "error",
      assistantId,
      content:
        payload.content ||
        (payload.error && payload.error.message) ||
        payload.message ||
        "answer failed"
    };
  }
  if (type === "agent_query") {
    return { kind: "agent_query", assistantId };
  }
  if (type === "thinking") {
    return { kind: "thinking", content: payload.content || "" };
  }
  if (type === "tool_call") {
    return {
      kind: "tool_call",
      id: data.tool_call_id || data.call_id || "",
      toolName: data.tool_name || data.name || data.toolName || "",
      arguments: data.arguments || null
    };
  }
  if (type === "tool_result") {
    return {
      kind: "tool_result",
      id: data.tool_call_id || data.call_id || "",
      toolName: data.tool_name || data.name || data.toolName || "",
      success: data.success !== false,
      output: data.output || data.message || "",
      error: data.error || "",
      duration: data.duration_ms
    };
  }
  if (type === "progress") {
    return { kind: "progress", content: payload.content || data.message || "" };
  }
  if (type === "answer" && payload.content) {
    return { kind: "answer", assistantId, content: payload.content };
  }
  return null;
}

module.exports = {
  collectAnswerFromSSE,
  createSSEParser,
  extractAnswerEvent,
  extractStreamEvent,
  parseSSE
};
