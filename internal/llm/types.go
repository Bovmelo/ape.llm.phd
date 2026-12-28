// Package llm defines the provider-agnostic LLM message and client contract.
package llm

import (
	"context"
	"encoding/json"
	"strings"
)

// Role identifies the speaker of a conversation message.
type Role string

const (
	RoleSystem    Role = "system"
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
	RoleTool      Role = "tool"
)

// BlockKind discriminates the active payload inside a ContentBlock.
type BlockKind string

const (
	KindText       BlockKind = "text"
	KindImage      BlockKind = "image"
	KindToolCall   BlockKind = "tool_call"
	KindToolResult BlockKind = "tool_result"
	KindOpaque     BlockKind = "opaque"
)

// StopReason explains why the model finished generating a response.
type StopReason string

const (
	StopEndTurn   StopReason = "end_turn"
	StopToolUse   StopReason = "tool_use"
	StopMaxTokens StopReason = "max_tokens"
	StopOther     StopReason = "other"
)

// ImageData holds a validated raw image payload.
type ImageData struct {
	MIMEType string `json:"mime_type"`
	Data     []byte `json:"data"`
}

// ToolCall represents a model request to invoke a named tool.
type ToolCall struct {
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

// ToolResult carries the output (text and/or images) returned to the model.
type ToolResult struct {
	CallID  string         `json:"call_id"`
	Name    string         `json:"name"`
	Content []ContentBlock `json:"content"`
	IsError bool           `json:"is_error,omitempty"`
}

// OpaqueData preserves provider-specific state across turns (e.g. thinking
// signatures) without leaking provider types into the core agent loop.
type OpaqueData struct {
	Provider string          `json:"provider"`
	Type     string          `json:"type"`
	Raw      json.RawMessage `json:"raw"`
}

// ContentBlock is a single multimodal or tool element inside a Message.
// Exactly one payload field corresponding to Kind should be populated.
type ContentBlock struct {
	Kind       BlockKind   `json:"kind"`
	Text       string      `json:"text,omitempty"`
	Image      *ImageData  `json:"image,omitempty"`
	ToolCall   *ToolCall   `json:"tool_call,omitempty"`
	ToolResult *ToolResult `json:"tool_result,omitempty"`
	Opaque     *OpaqueData `json:"opaque,omitempty"`
}

func TextBlock(text string) ContentBlock {
	return ContentBlock{Kind: KindText, Text: text}
}

func ImageBlock(mimeType string, data []byte) ContentBlock {
	return ContentBlock{
		Kind:  KindImage,
		Image: &ImageData{MIMEType: mimeType, Data: data},
	}
}

func ToolCallBlock(id, name string, args json.RawMessage) ContentBlock {
	return ContentBlock{
		Kind:     KindToolCall,
		ToolCall: &ToolCall{ID: id, Name: name, Arguments: args},
	}
}

func ToolResultBlock(callID, name string, isError bool, content ...ContentBlock) ContentBlock {
	return ContentBlock{
		Kind: KindToolResult,
		ToolResult: &ToolResult{
			CallID:  callID,
			Name:    name,
			Content: content,
			IsError: isError,
		},
	}
}

// Message is one turn in a model conversation.
type Message struct {
	Role   Role           `json:"role"`
	Blocks []ContentBlock `json:"blocks"`
}

// Text concatenates all text blocks in the message separated by newlines.
func (m Message) Text() string {
	var parts []string
	for _, b := range m.Blocks {
		if b.Kind == KindText && b.Text != "" {
			parts = append(parts, b.Text)
		}
	}
	return strings.Join(parts, "\n")
}

// ToolSpec describes a callable tool exposed to the model.
type ToolSpec struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parameters"` // JSON Schema object
}

// Usage records token accounting for a single model call.
type Usage struct {
	InputTokens  int `json:"input_tokens"`
	OutputTokens int `json:"output_tokens"`
}

// Request is the provider-agnostic input to Client.Complete.
type Request struct {
	Model     string     `json:"model"`
	System    string     `json:"system,omitempty"`
	Messages  []Message  `json:"messages"`
	Tools     []ToolSpec `json:"tools,omitempty"`
	MaxTokens int        `json:"max_tokens,omitempty"`
}

// Response is the provider-agnostic result from Client.Complete.
type Response struct {
	Message    Message    `json:"message"`
	StopReason StopReason `json:"stop_reason"`
	Usage      Usage      `json:"usage"`
}

// Client is the minimal single-method interface every model adapter implements.
type Client interface {
	Complete(ctx context.Context, req Request) (Response, error)
}
