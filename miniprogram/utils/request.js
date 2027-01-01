const { getSettings } = require("./config");
const { t } = require("./i18n");

// 内置“快速问答”智能体 ID。小程序暂无智能体选择入口，固定跟随该智能体，
// 使其模型/引用开关等配置与 Web 端切换到 Quick Answer 时一致。
const DEFAULT_AGENT_ID = "builtin-quick-answer";

function createRequestId() {
  return `mp-${Date.now()}-${Math.random().toString(16).slice(2)}`;
}

function decodeUtf8(arrayBuffer) {
  if (!arrayBuffer) {
    return "";
  }
  if (typeof TextDecoder !== "undefined") {
    try {
      return new TextDecoder("utf-8", { fatal: false }).decode(arrayBuffer);
    } catch (error) {
      // fall through to manual decoder
    }
  }

  const bytes = new Uint8Array(arrayBuffer);
  let result = "";
  let i = 0;
  while (i < bytes.length) {
    const byte = bytes[i];
    let codePoint;
    let length;

    if (byte < 0x80) {
      codePoint = byte;
      length = 1;
    } else if (byte >> 5 === 0x06) {
      codePoint = ((byte & 0x1f) << 6) | (bytes[i + 1] & 0x3f);
      length = 2;
    } else if (byte >> 4 === 0x0e) {
      codePoint =
        ((byte & 0x0f) << 12) |
        ((bytes[i + 1] & 0x3f) << 6) |
        (bytes[i + 2] & 0x3f);
      length = 3;
    } else if (byte >> 3 === 0x1e) {
      codePoint =
        ((byte & 0x07) << 18) |
        ((bytes[i + 1] & 0x3f) << 12) |
        ((bytes[i + 2] & 0x3f) << 6) |
        (bytes[i + 3] & 0x3f);
      length = 4;
    } else {
      i += 1;
      continue;
    }

    if (i + length > bytes.length) {
      break;
    }

    if (codePoint > 0xffff) {
      codePoint -= 0x10000;
      result += String.fromCharCode(
        0xd800 + (codePoint >> 10),
        0xdc00 + (codePoint & 0x3ff)
      );
    } else {
      result += String.fromCharCode(codePoint);
    }
    i += length;
  }
  return result;
}

function rawWxRequest(options) {
  return new Promise((resolve, reject) => {
    const task = wx.request({
      url: options.url,
      method: options.method || "GET",
      data: options.data,
      header: options.header || {},
      timeout: options.timeout || 60000,
      enableChunked: Boolean(options.enableChunked),
      responseType: options.responseType || "text",
      dataType: options.dataType || "json",
      useHighPerformanceMode: false,
      success(response) {
        resolve(response);
      },
      fail(error) {
        reject(new Error(error.errMsg || "Network request failed."));
      }
    });

    if (options.onChunk && task && typeof task.onChunkReceived === "function") {
      task.onChunkReceived((chunk) => {
        try {
          options.onChunk(decodeUtf8(chunk.data));
        } catch (error) {
          console.error("[stream] chunk decode failed", error);
        }
      });
    }

    if (options.taskRef) {
      options.taskRef.task = task;
    }
  });
}

function buildHeaders(settings, extra = {}) {
  return {
    "Content-Type": "application/json",
    "X-API-Key": settings.apiKey,
    "X-Request-ID": createRequestId(),
    ...extra
  };
}

function normalizeError(response) {
  const data = (response && response.data) || {};
  const errorObj = data.error || {};
  const message =
    errorObj.message ||
    data.message ||
    (response && response.statusCode
      ? `HTTP ${response.statusCode}`
      : "Request failed");
  const error = new Error(message);
  error.statusCode = response && response.statusCode;
  error.data = data;
  return error;
}

function assertConfigured(settings) {
  if (!settings.baseUrl) {
    throw new Error(t("missingBaseUrl"));
  }
  if (!settings.apiKey) {
    throw new Error(t("missingApiKey"));
  }
}

async function request(path, options = {}) {
  const settings = getSettings();
  assertConfigured(settings);

  const response = await rawWxRequest({
    url: `${settings.baseUrl}${path}`,
    method: options.method || "GET",
    data: options.data,
    header: buildHeaders(settings, options.header),
    timeout: options.timeout
  });

  if (response.statusCode >= 200 && response.statusCode < 300) {
    return response.data;
  }
  throw normalizeError(response);
}

function requestStream(path, options = {}) {
  const taskRef = {};
  let chunkCount = 0;
  let rejectAbort;

  const promise = new Promise((resolve, reject) => {
    rejectAbort = reject;
    (async () => {
      const settings = getSettings();
      try {
        assertConfigured(settings);

        const streamHeaders = {
          Accept: "text/event-stream",
          "Cache-Control": "no-cache",
          Connection: "keep-alive"
        };

        const response = await rawWxRequest({
          url: `${settings.baseUrl}${path}`,
          method: options.method || "POST",
          data: options.data,
          header: buildHeaders(settings, { ...options.header, ...streamHeaders }),
          timeout: options.timeout || 300000,
          enableChunked: true,
          dataType: "text",
          onChunk(chunk) {
            chunkCount += 1;
            if (chunkCount === 1) {
              console.log("[stream] first chunk received, len=", (chunk || "").length);
            }
            options.onChunk && options.onChunk(chunk);
          },
          taskRef
        });

        console.log("[stream] total chunks=", chunkCount);

        if (response.statusCode < 200 || response.statusCode >= 300) {
          reject(normalizeError(response));
          return;
        }
        resolve(response.data);
      } catch (error) {
        reject(error);
      }
    })();
  });

  return {
    promise,
    abort() {
      if (taskRef.task && typeof taskRef.task.abort === "function") {
        taskRef.task.abort();
      }
      rejectAbort(new Error("aborted"));
    }
  };
}

function listKnowledgeBases() {
  return request("/api/v1/knowledge-bases");
}

function createKnowledgeFromURL(knowledgeBaseId, url, enableMultimodel) {
  return request(`/api/v1/knowledge-bases/${knowledgeBaseId}/knowledge/url`, {
    method: "POST",
    data: {
      url,
      ...(enableMultimodel == null ? {} : { enable_multimodel: enableMultimodel })
    }
  });
}

function createSession(knowledgeBaseId) {
  return request("/api/v1/sessions", {
    method: "POST",
    data: knowledgeBaseId ? { knowledge_base_id: knowledgeBaseId } : {}
  });
}

function listSessions(page = 1, pageSize = 20) {
  const query = `page=${page}&page_size=${pageSize}`;
  return request(`/api/v1/sessions?${query}`);
}

function loadMessages(sessionId, limit = 50, beforeTime = "") {
  const before = beforeTime ? `&before_time=${encodeURIComponent(beforeTime)}` : "";
  return request(`/api/v1/messages/${sessionId}/load?limit=${limit}${before}`);
}

function deleteSession(sessionId) {
  return request(`/api/v1/sessions/${sessionId}`, { method: "DELETE" });
}

function renameSession(sessionId, title) {
  return request(`/api/v1/sessions/${sessionId}`, {
    method: "PUT",
    data: { title }
  });
}

function pinSession(sessionId) {
  return request(`/api/v1/sessions/${sessionId}/pin`, { method: "POST" });
}

function unpinSession(sessionId) {
  return request(`/api/v1/sessions/${sessionId}/pin`, { method: "DELETE" });
}

function clearSessionMessages(sessionId) {
  return request(`/api/v1/sessions/${sessionId}/messages`, { method: "DELETE" });
}

function batchDeleteSessions(ids) {
  return request("/api/v1/sessions/batch", {
    method: "DELETE",
    data: { ids }
  });
}

function knowledgeChat(sessionId, query, knowledgeBaseId) {
  const data = { query };
  if (knowledgeBaseId) {
    data.knowledge_base_ids = [knowledgeBaseId];
  }
  return request(`/api/v1/knowledge-chat/${sessionId}`, {
    method: "POST",
    data
  });
}

function stopSession(sessionId, messageId) {
  return request(`/api/v1/sessions/${sessionId}/stop`, {
    method: "POST",
    data: { message_id: messageId }
  });
}

function transcribeVoice(filePath, locale) {
  return new Promise((resolve, reject) => {
    const settings = getSettings();
    try {
      assertConfigured(settings);
    } catch (error) {
      reject(error);
      return;
    }
    const header = buildHeaders(settings);
    const formData = { agent_id: DEFAULT_AGENT_ID };
    if (locale) {
      formData.locale = locale;
    }
    wx.uploadFile({
      url: `${settings.baseUrl}/api/v1/sessions/transcriptions`,
      filePath,
      name: "file",
      header,
      formData,
      success(response) {
        let body = response.data;
        try {
          body = typeof body === "string" ? JSON.parse(body) : body;
        } catch (error) {
          body = {};
        }
        if (response.statusCode < 200 || response.statusCode >= 300) {
          reject(
            normalizeError({
              statusCode: response.statusCode,
              data: body || {}
            })
          );
          return;
        }
        if (!body || !body.success) {
          reject(
            normalizeError({
              statusCode: response.statusCode,
              data: body || {}
            })
          );
          return;
        }
        resolve(body.data || {});
      },
      fail(error) {
        reject(new Error(error.errMsg || "voice upload failed"));
      }
    });
  });
}

function extFromContentType(contentType) {
  const type = (contentType || "").toLowerCase();
  if (type.includes("png")) return "png";
  if (type.includes("gif")) return "gif";
  if (type.includes("webp")) return "webp";
  return "jpg";
}

const messageImageCache = {};

function fetchMessageImage(sessionId, messageId, handle) {
  const ref = (handle || "").trim();
  if (!sessionId || !messageId || !ref) {
    return Promise.resolve("");
  }
  if (messageImageCache[ref]) {
    return Promise.resolve(messageImageCache[ref]);
  }

  const settings = getSettings();
  const filePath = encodeURIComponent(ref);
  const url = `${settings.baseUrl}/api/v1/sessions/${sessionId}/messages/${messageId}/files?file_path=${filePath}`;
  return rawWxRequest({
    url,
    method: "GET",
    header: buildHeaders(settings),
    responseType: "arraybuffer",
    timeout: 30000
  })
    .then((response) => {
      if (response.statusCode < 200 || response.statusCode >= 300 || !response.data) {
        console.warn("[msg-img] http error", response.statusCode, url);
        return "";
      }
      const ext = extFromContentType(
        response.header &&
          (response.header["Content-Type"] || response.header["content-type"])
      );
      const safe = ref.replace(/[^a-zA-Z0-9]/g, "").slice(-24) || "img";
      const targetPath = `${wx.env.USER_DATA_PATH}/msg_${safe}.${ext}`;
      return new Promise((resolve) => {
        wx.getFileSystemManager().writeFile({
          filePath: targetPath,
          data: response.data,
          success: () => {
            messageImageCache[ref] = targetPath;
            resolve(targetPath);
          },
          fail: (err) => {
            console.warn("[msg-img] writeFile fail", targetPath, err && err.errMsg);
            resolve("");
          }
        });
      });
    })
    .catch((err) => {
      console.warn("[msg-img] request fail", url, err && err.errMsg);
      return "";
    });
}

function streamKnowledgeChat(sessionId, query, knowledgeBaseId, handlers = {}, images = []) {
  const data = { query, agent_id: DEFAULT_AGENT_ID };
  if (knowledgeBaseId) {
    data.knowledge_base_ids = [knowledgeBaseId];
  }
  if (images && images.length) {
    data.images = images.map((img) => ({ data: img.data || img }));
  }

  return requestStream(`/api/v1/knowledge-chat/${sessionId}`, {
    method: "POST",
    data,
    onChunk: handlers.onChunk
  });
}

module.exports = {
  request,
  requestStream,
  listKnowledgeBases,
  createKnowledgeFromURL,
  createSession,
  listSessions,
  loadMessages,
  deleteSession,
  renameSession,
  pinSession,
  unpinSession,
  clearSessionMessages,
  batchDeleteSessions,
  knowledgeChat,
  streamKnowledgeChat,
  stopSession,
  transcribeVoice,
  fetchMessageImage
};
