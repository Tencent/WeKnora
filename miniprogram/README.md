# WeKnora Mini Program

This directory contains a WeChat Mini Program plugin for WeKnora. It gives mobile users a lightweight entry point to:

- configure a WeKnora API endpoint and tenant API key;
- switch UI language between Chinese and English;
- list available knowledge bases;
- import a URL into a selected knowledge base;
- ask a selected knowledge base through WeKnora knowledge chat with streaming Server-Sent Events (SSE);
- browse, rename, pin, clear and delete chat sessions;
- ask with images or voice input, and view images returned in answers;
- render Markdown answers.

All requests use the tenant API key (`X-API-Key`) directly against the WeKnora backend `/api/v1/*` endpoints. There is no login, phone-number, profile, or privacy-agreement flow in this client.

## Getting started

1. Open `miniprogram/` in WeChat DevTools.
2. Copy `project.private.config.json.example` to `project.private.config.json` and set your real Mini Program AppID. `project.private.config.json` is ignored by `.gitignore` and must not be committed.
3. Open the **Settings** tab and fill in:
   - API Base URL, for example `https://weknora.example.com` (do **not** append `/api/v1`);
   - API Key from the WeKnora tenant settings page;
   - Language (`中文` / `English`, default `中文`).
4. Open the **Knowledge** tab, refresh knowledge bases, and select the target knowledge base.
5. Import a URL, or switch to **Chat** to ask questions. Voice transcription requires the WeKnora backend transcription endpoint; image upload uses `wx.chooseMedia`.

## Language

- Locale strings live in `utils/i18n.js`.
- The selected language is stored in local settings as `locale` (`zh` | `en`).
- Changing language in Settings updates page copy, navigation titles, and tab bar labels immediately.

## Local development notes

- WeChat DevTools may block `localhost` requests when URL validation is enabled. For local testing, either disable domain validation in DevTools or expose WeKnora through an HTTPS development domain.
- In production Mini Programs, add the WeKnora API domain to the Mini Program `request` and `uploadFile` domain allowlist.
- The chat endpoint returns Server-Sent Events. The Mini Program client uses `wx.request` with `enableChunked` and `onChunkReceived` to render `answer` chunks incrementally; `utils/sse.js` also exports `parseSSE` and `collectAnswerFromSSE` for non-streaming parsing.
- Third-party attribution: `utils/vendor/markdown-it.min.js` is [markdown-it](https://github.com/markdown-it/markdown-it) 13.0.2, licensed under the MIT license (see `utils/vendor/LICENSE.markdown-it`).

## Backend endpoints used

| Function | Method and path |
| --- | --- |
| `listKnowledgeBases()` | `GET /api/v1/knowledge-bases` |
| `createKnowledgeFromURL(kbId, url, enableMultimodel)` | `POST /api/v1/knowledge-bases/{kbId}/knowledge/url` |
| `createSession(kbId)` | `POST /api/v1/sessions` |
| `listSessions(page, pageSize)` | `GET /api/v1/sessions` |
| `loadMessages(sessionId, limit, beforeTime)` | `GET /api/v1/messages/{sessionId}/load` |
| `knowledgeChat(sessionId, query, kbId)` | `POST /api/v1/knowledge-chat/{sessionId}` |
| `streamKnowledgeChat(...)` | `POST /api/v1/knowledge-chat/{sessionId}` (streaming) |
| `deleteSession`, `renameSession`, `pinSession`, `unpinSession`, `clearSessionMessages`, `batchDeleteSessions`, `stopSession` | `/api/v1/sessions/*` |
| `transcribeVoice` | `POST /api/v1/sessions/transcriptions` |
| `fetchMessageImage` | `GET /api/v1/sessions/{sessionId}/messages/{messageId}/files` |

## Test

```bash
cd miniprogram
npm test
```
