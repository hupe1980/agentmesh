package message

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"reflect"
)

// SerializableMessage wraps a Message for JSON serialization.
// This enables message.Message interfaces to be marshaled/unmarshaled through Redis.
type SerializableMessage struct {
	Role       string         `json:"role,omitempty"`
	Metadata   map[string]any `json:"metadata,omitempty"`
	MsgType    Type           `json:"type"`
	Parts      []SerialPart   `json:"parts"`
	ToolCalls  []ToolCall     `json:"tool_calls,omitempty"`
	Name       string         `json:"name,omitempty"`
	ToolCallID string         `json:"tool_call_id,omitempty"`
}

// UnmarshalJSON keeps numeric fields exact in untyped data, metadata and tool responses.
func (m *SerializableMessage) UnmarshalJSON(data []byte) error {
	type wire SerializableMessage
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	return d.Decode((*wire)(m))
}

// PartKind represents the type of a serializable content part.
type PartKind string

// Part kind constants for serialization.
const (
	PartKindText             PartKind = "text"
	PartKindData             PartKind = "data"
	PartKindFile             PartKind = "file"
	PartKindFunctionCall     PartKind = "function_call"
	PartKindFunctionResponse PartKind = "function_response"
)

// File type constants for serialization.
const (
	fileTypeRaw    = "raw"
	fileTypeBase64 = "base64"
	fileTypePath   = "path"
	fileTypeURI    = "uri"
)

// SerialPart represents a serializable content part.
type SerialPart struct {
	Kind PartKind       `json:"kind"`
	Data map[string]any `json:"data"`
}

// partValue normalizes the pointer and value forms of sealed part types.
func partValue(value any) any {
	v := reflect.Indirect(reflect.ValueOf(value))
	if !v.IsValid() {
		return nil
	}
	return v.Interface()
}

// MarshalJSON rejects incomplete parts instead of writing unreadable snapshots.
func (p SerialPart) MarshalJSON() ([]byte, error) {
	if p.Kind == "" || len(p.Data) == 0 || (p.Kind == PartKindFile && p.Data["file_type"] == nil) {
		return nil, fmt.Errorf("incomplete message part %q", p.Kind)
	}
	type wire SerialPart
	return json.Marshal(wire(p))
}

// ToSerializable converts a Message interface to a serializable form.
//
//nolint:gocyclo // Message type conversion requires exhaustive type checking
func ToSerializable(msg Message) *SerializableMessage {
	if msg == nil {
		return nil
	}

	parts := msg.Parts()
	sm := &SerializableMessage{MsgType: msg.Type(), Parts: make([]SerialPart, 0, len(parts))}
	for _, part := range parts {
		sp := SerialPart{Data: make(map[string]any)}
		switch p := partValue(part).(type) {
		case TextPart:
			sp.Kind = PartKindText
			sp.Data["text"] = p.Text
		case DataPart:
			sp.Kind = PartKindData
			sp.Data["data"] = p.Data
		case FunctionCallPart:
			sp.Kind = PartKindFunctionCall
			if f := p.FunctionCall; f != nil {
				sp.Data["id"] = f.ID
				sp.Data["name"] = f.Name
				sp.Data["arguments"] = f.Arguments
			}
		case FunctionResponsePart:
			sp.Kind = PartKindFunctionResponse
			if f := p.FunctionResponse; f != nil {
				sp.Data["id"] = f.ID
				sp.Data["name"] = f.Name
				sp.Data["response"] = f.Response
			}
		case FilePart:
			sp.Kind = PartKindFile
			sp.Data["mime_type"] = p.MimeType
			sp.Data["name"] = p.Name
			switch fc := partValue(p.File).(type) {
			case FileRawBytes:
				sp.Data["file_type"] = fileTypeRaw
				sp.Data["bytes"] = fc.Bytes
			case FileBase64:
				sp.Data["file_type"] = fileTypeBase64
				sp.Data["base64"] = fc.Base64
			case FilePath:
				sp.Data["file_type"] = fileTypePath
				sp.Data["path"] = fc.Path
			case FileURI:
				sp.Data["file_type"] = fileTypeURI
				sp.Data["uri"] = fc.URI
			}
		}
		sm.Parts = append(sm.Parts, sp)
	}
	// Add type-specific fields
	switch m := msg.(type) {
	case *HumanMessage:
		sm.Metadata = m.base.metadata
	case *SystemMessage:
		sm.Metadata = m.base.metadata
	case *ChatMessage:
		sm.Metadata = m.base.metadata
		sm.MsgType = TypeChat
		sm.Role = string(m.msgType)
	case *AIMessageChunk:
		sm.Metadata = m.base.metadata
		sm.ToolCalls = m.ToolCalls
	case *AIMessage:
		sm.Metadata = m.base.metadata
		sm.ToolCalls = m.ToolCalls
		sm.Name = m.Name
	case *FunctionMessage:
		sm.Metadata = m.base.metadata
		sm.Name = m.Name
	case *ToolMessage:
		sm.Metadata = m.base.metadata
		sm.ToolCallID = m.ToolCallID
	}

	return sm
}

// FromSerializable converts a SerializableMessage back to a Message interface.
func FromSerializable(sm *SerializableMessage) (Message, error) {
	if sm == nil {
		return nil, nil
	}

	parts := make(Parts, 0, len(sm.Parts))
	for i, sp := range sm.Parts {
		part, err := decodePart(sp)
		if err != nil {
			return nil, fmt.Errorf("message part %d: %w", i, err)
		}
		parts = append(parts, part)
	}
	// Create appropriate message type
	base := newMessageBase(parts, WithMetadata(sm.Metadata))
	switch sm.MsgType {
	case TypeSystem:
		return &SystemMessage{base: base}, nil
	case TypeHuman:
		return &HumanMessage{base: base}, nil
	case TypeAI:
		return &AIMessage{base: base, ToolCalls: sm.ToolCalls, Name: sm.Name}, nil
	case TypeAIChunk:
		c := NewAIMessageChunk("")
		c.base = base
		c.ToolCalls = sm.ToolCalls
		return c, nil
	case TypeChat:
		return &ChatMessage{base: base, msgType: Type(sm.Role)}, nil
	case TypeFunction:
		return &FunctionMessage{base: base, Name: sm.Name}, nil
	case TypeTool:
		return &ToolMessage{base: base, ToolCallID: sm.ToolCallID}, nil
	default:
		return nil, fmt.Errorf("unknown message type: %s", sm.MsgType)
	}
}

func decodePart(sp SerialPart) (Part, error) {
	d := sp.Data
	id, _ := d["id"].(string)
	name, _ := d["name"].(string)
	switch sp.Kind {
	case PartKindText:
		if text, ok := d["text"].(string); ok {
			return TextPart{Text: text}, nil
		}
	case PartKindData:
		if data, ok := d["data"].(map[string]any); ok {
			return DataPart{Data: data}, nil
		}
		if data, ok := d["data"]; ok && data == nil {
			return DataPart{}, nil
		}
	case PartKindFunctionCall:
		if args, ok := d["arguments"].(string); ok {
			return FunctionCallPart{FunctionCall: &FunctionCall{ID: id, Name: name, Arguments: args}}, nil
		}
	case PartKindFunctionResponse:
		if resp, ok := d["response"]; ok {
			return FunctionResponsePart{FunctionResponse: &FunctionResponse{ID: id, Name: name, Response: resp}}, nil
		}
	case PartKindFile:
		mime, _ := d["mime_type"].(string)
		content, err := decodeFile(d)
		if err != nil {
			return nil, err
		}
		return FilePart{File: content, MimeType: mime, Name: name}, nil
	}
	return nil, fmt.Errorf("unsupported or incomplete part %q", sp.Kind)
}

func decodeFile(d map[string]any) (FilePartContent, error) {
	switch d["file_type"] {
	case fileTypeRaw:
		raw, ok := d["bytes"]
		if ok && raw == nil {
			return FileRawBytes{}, nil
		}
		switch b := raw.(type) {
		case []byte:
			return FileRawBytes{Bytes: b}, nil
		case string:
			data, err := base64.StdEncoding.DecodeString(b)
			if err != nil {
				return nil, err
			}
			return FileRawBytes{Bytes: data}, nil
		}
	case fileTypeBase64:
		if b, ok := d["base64"].(string); ok {
			return FileBase64{Base64: b}, nil
		}
	case fileTypePath:
		if path, ok := d["path"].(string); ok {
			return FilePath{Path: path}, nil
		}
	case fileTypeURI:
		if uri, ok := d["uri"].(string); ok {
			return FileURI{URI: uri}, nil
		}
	}
	return nil, fmt.Errorf("unsupported or incomplete file content")
}

// MarshalMessage implements json.Marshaler for Message interface.
func MarshalMessage(msg Message) ([]byte, error) {
	sm := ToSerializable(msg)
	return json.Marshal(sm)
}

// UnmarshalMessage implements json.Unmarshaler for Message interface.
func UnmarshalMessage(data []byte) (Message, error) {
	var sm SerializableMessage
	if err := json.Unmarshal(data, &sm); err != nil {
		return nil, err
	}
	return FromSerializable(&sm)
}
