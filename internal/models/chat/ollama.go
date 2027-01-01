package chat

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/models/api"
	"github.com/Tencent/WeKnora/internal/models/utils/ollama"
	"github.com/Tencent/WeKnora/internal/types"
	secutils "github.com/Tencent/WeKnora/internal/utils"
	ollamaapi "github.com/ollama/ollama/api"
)

// OllamaChat 实现了基于 Ollama 的聊天
type OllamaChat struct {
	modelName     string
	modelID       string
	ollamaService *ollama.OllamaService
}

// NewOllamaChat 创建 Ollama 聊天实例
func NewOllamaChat(config *ChatConfig, ollamaService *ollama.OllamaService) (*OllamaChat, error) {
	return &OllamaChat{
		modelName:     config.ModelName,
		modelID:       config.ModelID,
		ollamaService: ollamaService,
	}, nil
}

// convertMessages 转换消息格式为Ollama API格式
func (c *OllamaChat) convertMessages(messages []Message) []ollamaapi.Message {
	ollamaMessages := make([]ollamaapi.Message, 0, len(messages))
	for _, msg := range messages {
		msg = api.NeutralizeMessageSpecialTokens(msg)
		msgOllama := ollamaapi.Message{
			Role:      msg.Role,
			Content:   msg.Content,
			ToolCalls: c.toolCallFrom(msg.ToolCalls),
		}
		if msg.Role == "tool" {
			msgOllama.ToolName = msg.Name
			if _, err := strconv.Atoi(msg.ToolCallID); err != nil {
				msgOllama.ToolCallID = msg.ToolCallID
			}
		}
		// The agent builds multimodal turns as MultiContent parts, the shape
		// every remote protocol prefers, and only the older callers fill
		// Images. Reading just Images dropped both the text and the pictures
		// of such a turn: Ollama answered about nothing, without an error.
		images := msg.Images
		if len(msg.MultiContent) > 0 {
			// Copy first: appending to the caller's slice could write into
			// its spare capacity and leak an image into another message.
			images = append([]string(nil), msg.Images...)
			var text strings.Builder
			for _, part := range msg.MultiContent {
				switch part.Type {
				case "text":
					text.WriteString(part.Text)
				case "image_url":
					if part.ImageURL != nil && part.ImageURL.URL != "" {
						images = append(images, part.ImageURL.URL)
					}
				}
			}
			if msgOllama.Content == "" {
				msgOllama.Content = text.String()
			}
		}
		if len(images) > 0 && msg.Role == "user" {
			for _, imgURL := range images {
				if imgData := resolveImageForOllama(imgURL); imgData != nil {
					msgOllama.Images = append(msgOllama.Images, imgData)
				}
			}
		}
		ollamaMessages = append(ollamaMessages, msgOllama)
	}
	return ollamaMessages
}

// resolveImageForOllama resolves an image URL into raw bytes for Ollama.
// Handles local serving paths (/files/...), data URIs, and remote HTTP URLs.
func resolveImageForOllama(imageURL string) ollamaapi.ImageData {
	if data := api.ResolveImageURLForOllama(imageURL); data != nil {
		return data
	}
	if strings.HasPrefix(imageURL, "http://") || strings.HasPrefix(imageURL, "https://") {
		if err := secutils.ValidateURLForSSRF(imageURL); err != nil {
			return nil
		}
		client := secutils.NewSSRFSafeHTTPClient(secutils.SSRFSafeHTTPClientConfig{
			Timeout:      30 * time.Second,
			MaxRedirects: 5,
		})
		resp, err := client.Get(imageURL)
		if err != nil {
			return nil
		}
		defer resp.Body.Close()
		data, err := io.ReadAll(io.LimitReader(resp.Body, 20*1024*1024))
		if err != nil {
			return nil
		}
		return data
	}
	return nil
}

// buildChatRequest 构建聊天请求参数
func (c *OllamaChat) buildChatRequest(messages []Message, opts *ChatOptions, isStream bool) *ollamaapi.ChatRequest {
	// 设置流式标志
	streamFlag := isStream

	// 构建请求参数
	chatReq := &ollamaapi.ChatRequest{
		Model:    c.modelName,
		Messages: c.convertMessages(messages),
		Stream:   &streamFlag,
		Options:  make(map[string]interface{}),
	}

	// Keep request-scoped notices out of the system prefix and stored history.
	if opts != nil && opts.RuntimeNotice != "" {
		chatReq.Messages = append(chatReq.Messages, ollamaapi.Message{Role: "user", Content: opts.RuntimeNotice})
	}

	// 添加可选参数
	if opts != nil {
		chatReq.Options["temperature"] = opts.Temperature
		if opts.TopP > 0 {
			chatReq.Options["top_p"] = opts.TopP
		}
		if budget := opts.CompletionBudget(); budget > 0 {
			chatReq.Options["num_predict"] = budget
		}
		if level, requested := opts.Reasoning(); requested {
			// Ollama accepts a boolean switch; graded levels only exist for a
			// few models, so they collapse to on/off here.
			chatReq.Think = &ollamaapi.ThinkValue{Value: level.Enabled()}
		}
		if len(opts.Format) > 0 {
			chatReq.Format = opts.Format
		}
		if len(opts.Tools) > 0 {
			chatReq.Tools = c.toolFrom(opts.Tools)
		}
	}

	return chatReq
}

// Chat 进行非流式聊天
func (c *OllamaChat) Chat(ctx context.Context, messages []Message, opts *ChatOptions) (*types.ChatResponse, error) {
	// 确保模型可用
	if err := c.ensureModelAvailable(ctx); err != nil {
		return nil, err
	}

	// 构建请求参数
	chatReq := c.buildChatRequest(messages, opts, false)

	// 记录请求日志
	logger.GetLogger(ctx).Infof("发送聊天请求到模型 %s", c.modelName)

	var responseContent string
	var toolCalls []types.LLMToolCall
	var promptTokens, completionTokens int
	var finishReason string

	// 使用 Ollama 客户端发送请求
	err := c.ollamaService.Chat(ctx, chatReq, func(resp ollamaapi.ChatResponse) error {
		responseContent = resp.Message.Content
		// 当 Content 为空但 Thinking 有内容时（如推理模型未正确配置 thinking 参数），使用 Thinking 作为兜底
		if responseContent == "" && resp.Message.Thinking != "" {
			responseContent = resp.Message.Thinking
		}
		toolCalls = c.toolCallTo(resp.Message.ToolCalls)
		// done_reason 是 "stop" / "length" 等；不透传的话调用方分不清拒答和
		// num_predict 打满导致的截断（图谱抽取据此决定跳过还是重试）。
		if resp.DoneReason != "" {
			finishReason = resp.DoneReason
		}

		// 获取token计数。eval_count 本身就是回答的 token 数，不含 prompt
		// (https://github.com/ollama/ollama/blob/main/docs/api.md)，所以不能再
		// 减去 prompt_eval_count —— 流式分支一直是直接采用的，这里对齐它。
		if resp.EvalCount > 0 {
			promptTokens = resp.PromptEvalCount
			completionTokens = resp.EvalCount
		}

		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("聊天请求失败: %w", err)
	}

	usage := types.TokenUsage{
		PromptTokens:     promptTokens,
		CompletionTokens: completionTokens,
		TotalTokens:      promptTokens + completionTokens,
	}
	usage.MarkPromptCacheUnsupported()
	api.LogUsage(ctx, c.modelName, &usage)

	return &types.ChatResponse{
		Content:      responseContent,
		ToolCalls:    toolCalls,
		FinishReason: finishReason,
		Usage:        usage,
	}, nil
}

// ChatStream 进行流式聊天
func (c *OllamaChat) ChatStream(
	ctx context.Context,
	messages []Message,
	opts *ChatOptions,
) (<-chan types.StreamResponse, error) {
	// 确保模型可用
	if err := c.ensureModelAvailable(ctx); err != nil {
		return nil, err
	}

	// 构建请求参数
	chatReq := c.buildChatRequest(messages, opts, true)

	// 记录请求日志
	logger.GetLogger(ctx).Infof("发送流式聊天请求到模型 %s", c.modelName)

	// 创建流式响应通道
	streamChan := make(chan types.StreamResponse)

	// 启动goroutine处理流式响应
	go func() {
		defer close(streamChan)

		c.streamChat(ctx, chatReq, streamChan)
	}()

	return streamChan, nil
}

// streamChat owns the HTTP reader until streaming finishes or the consumer cancels.
func (c *OllamaChat) streamChat(
	ctx context.Context, chatReq *ollamaapi.ChatRequest, streamChan chan<- types.StreamResponse,
) {
	// A canceled consumer no longer drains this unbuffered channel. Every
	// send (including reasoning and errors) must release the HTTP reader.
	emit := func(resp types.StreamResponse) bool {
		if ctx.Err() != nil {
			return false
		}
		select {
		case streamChan <- resp:
			return true
		case <-ctx.Done():
			return false
		}
	}
	thinking := api.NewStreamAssembler(ctx, c.modelName)
	var toolCalls []ollamaapi.ToolCall
	err := c.ollamaService.Chat(ctx, chatReq, func(resp ollamaapi.ChatResponse) error {
		// 发送思考内容（支持 Qwen3、DeepSeek 等推理模型）
		if resp.Message.Thinking != "" {
			thinking.Emit(streamChan, resp.Message.Thinking)
			if thinking.Aborted() {
				return ctx.Err()
			}
		}

		if resp.Message.Content != "" {
			// 思考阶段结束后，发送思考完成事件
			thinking.Finish(streamChan)
			if thinking.Aborted() {
				return ctx.Err()
			}
			if !emit(types.StreamResponse{
				ResponseType: types.ResponseTypeAnswer,
				Content:      resp.Message.Content,
				Done:         false,
			}) {
				return ctx.Err()
			}
		}

		if len(resp.Message.ToolCalls) > 0 {
			toolCalls = append(toolCalls, resp.Message.ToolCalls...)
			if !emit(types.StreamResponse{
				ResponseType: types.ResponseTypeToolCall,
				ToolCalls:    c.toolCallTo(resp.Message.ToolCalls),
				Done:         false,
			}) {
				return ctx.Err()
			}

			// Ollama returns tool calls as complete objects (not incremental deltas).
			// Log this so we can trace non-streaming thought delivery.
			for _, tc := range resp.Message.ToolCalls {
				if tc.Function.Name == "thinking" {
					argsBytes, _ := json.Marshal(tc.Function.Arguments)
					logger.Warnf(ctx, "[Ollama Stream] Tool %q arrived non-incrementally (%d bytes args), "+
						"thought will not be token-streamed to frontend",
						tc.Function.Name, len(argsBytes))
				}
			}

			for _, tc := range resp.Message.ToolCalls {
				argsMap := tc.Function.Arguments.ToMap()
				switch tc.Function.Name {
				case "thinking":
					if thought, ok := argsMap["thought"].(string); ok && thought != "" {
						if !emit(types.StreamResponse{
							ResponseType: types.ResponseTypeThinking,
							Content:      thought,
							Done:         false,
							Data: map[string]interface{}{
								"source":       "thinking_tool",
								"tool_call_id": ollamaToolCallID(tc),
							},
						}) {
							return ctx.Err()
						}
					}
				}
			}
		}

		if resp.Done {
			var usage *types.TokenUsage
			if resp.PromptEvalCount > 0 || resp.EvalCount > 0 {
				usage = &types.TokenUsage{
					PromptTokens:     resp.PromptEvalCount,
					CompletionTokens: resp.EvalCount,
					TotalTokens:      resp.PromptEvalCount + resp.EvalCount,
				}
				usage.MarkPromptCacheUnsupported()
			}
			api.LogUsage(ctx, c.modelName, usage)
			// Ollama sends batches of complete calls. The Agent uses the
			// last nonempty snapshot, so finish with every call in order.
			if !emit(types.StreamResponse{
				ResponseType: types.ResponseTypeAnswer,
				Done:         true,
				Usage:        usage,
				ToolCalls:    c.toolCallTo(toolCalls),
				// 与非流式分支一致：透传 done_reason，否则 num_predict 打满
				// 的截断在流式里看起来像正常结束。
				FinishReason: resp.DoneReason,
			}) {
				return ctx.Err()
			}
		}

		return nil
	})
	if err != nil {
		logger.GetLogger(ctx).Errorf("流式聊天请求失败: %v", err)
		// 发送错误响应
		emit(types.StreamResponse{
			ResponseType: types.ResponseTypeError,
			StreamCause:  err,
			FinishReason: types.FinishReasonIncomplete,
			Content:      err.Error(),
			Done:         true,
		})
	}
}

// 确保模型可用
func (c *OllamaChat) ensureModelAvailable(ctx context.Context) error {
	logger.GetLogger(ctx).Infof("确保模型 %s 可用", c.modelName)
	return c.ollamaService.EnsureModelAvailable(ctx, c.modelName)
}

// GetModelName 获取模型名称
func (c *OllamaChat) GetModelName() string {
	return c.modelName
}

// GetModelID 获取模型ID
func (c *OllamaChat) GetModelID() string {
	return c.modelID
}

// toolFrom 将本模块的 Tool 转换为 Ollama 的 Tool
func (c *OllamaChat) toolFrom(tools []Tool) ollamaapi.Tools {
	if len(tools) == 0 {
		return nil
	}
	ollamaTools := make(ollamaapi.Tools, 0, len(tools))
	for _, tool := range tools {
		function := ollamaapi.ToolFunction{
			Name:        tool.Function.Name,
			Description: tool.Function.Description,
		}
		if len(tool.Function.Parameters) > 0 {
			_ = json.Unmarshal(tool.Function.Parameters, &function.Parameters)
		}

		ollamaTools = append(ollamaTools, ollamaapi.Tool{
			Type:     tool.Type,
			Function: function,
		})
	}
	return ollamaTools
}

// toolCallFrom 将本模块的 ToolCall 转换为 Ollama 的 ToolCall
func (c *OllamaChat) toolCallFrom(toolCalls []ToolCall) []ollamaapi.ToolCall {
	if len(toolCalls) == 0 {
		return nil
	}
	ollamaToolCalls := make([]ollamaapi.ToolCall, 0, len(toolCalls))
	for i, tc := range toolCalls {
		args := ollamaapi.NewToolCallFunctionArguments()
		if tc.Function.Arguments != "" {
			_ = args.UnmarshalJSON([]byte(tc.Function.Arguments))
		}
		// Numeric IDs came from older adapters that used the function index.
		// Native Ollama IDs must instead travel in the wire ID field.
		index, err := strconv.Atoi(tc.ID)
		var id string
		if err != nil {
			index, id = i, tc.ID
		}
		ollamaToolCalls = append(ollamaToolCalls, ollamaapi.ToolCall{
			ID: id,
			Function: ollamaapi.ToolCallFunction{
				Index:     index,
				Name:      tc.Function.Name,
				Arguments: args,
			},
		})
	}
	return ollamaToolCalls
}

// toolCallTo 将 Ollama 的 ToolCall 转换为本模块的 ToolCall
func (c *OllamaChat) toolCallTo(ollamaToolCalls []ollamaapi.ToolCall) []types.LLMToolCall {
	if len(ollamaToolCalls) == 0 {
		return nil
	}
	toolCalls := make([]types.LLMToolCall, 0, len(ollamaToolCalls))
	for _, tc := range ollamaToolCalls {
		argsBytes, _ := json.Marshal(tc.Function.Arguments)
		toolCalls = append(toolCalls, types.LLMToolCall{
			ID:   ollamaToolCallID(tc),
			Type: "function",
			Function: types.FunctionCall{
				Name:      tc.Function.Name,
				Arguments: string(argsBytes),
			},
		})
	}
	return toolCalls
}

func ollamaToolCallID(call ollamaapi.ToolCall) string {
	if call.ID != "" {
		return call.ID
	}
	return strconv.Itoa(call.Function.Index)
}
