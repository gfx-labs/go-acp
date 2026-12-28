package acp

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
)

// JSON-RPC and ACP error codes, as listed by ErrorCode in the schema.
const (
	codeParseError       = -32700
	codeInvalidRequest   = -32600
	codeMethodNotFound   = -32601
	codeInvalidParams    = -32602
	codeInternalError    = -32603
	codeRequestCancelled = -32800
	codeAuthRequired     = -32000
	codeResourceNotFound = -32002
)

// RequestError is a JSON-RPC error object. A handler that returns one sends
// it to the peer unchanged. Data holds the JSON as it was read.
type RequestError struct {
	Code    int            `json:"code"`
	Message string         `json:"message"`
	Data    jsontext.Value `json:"data,omitzero"`
}

// Error implements error.
func (e *RequestError) Error() string {
	if e.Data != nil {
		return fmt.Sprintf("code %d: %s (data: %s)", e.Code, e.Message, e.Data)
	}
	return fmt.Sprintf("code %d: %s", e.Code, e.Message)
}

// NewRequestError returns an error with data encoded as JSON, and without data
// when that is nil. Data that cannot be encoded is replaced by the reason.
func NewRequestError(code int, message string, data any) *RequestError {
	e := &RequestError{Code: code, Message: message}
	if data == nil {
		return e
	}
	raw, err := json.Marshal(data, wireOptions)
	if err != nil {
		raw, _ = json.Marshal(map[string]string{"error": "acp: encode error data: " + err.Error()})
	}
	e.Data = raw
	return e
}

// NewParseError reports a message that is not valid JSON.
func NewParseError(data any) *RequestError {
	return NewRequestError(codeParseError, "Parse error", data)
}

// NewInvalidRequest reports a message that is not a valid JSON-RPC message.
func NewInvalidRequest(data any) *RequestError {
	return NewRequestError(codeInvalidRequest, "Invalid request", data)
}

// NewMethodNotFound reports a method the receiver does not implement.
func NewMethodNotFound(method string) *RequestError {
	return NewRequestError(codeMethodNotFound, "Method not found", map[string]any{"method": method})
}

// NewInvalidParams reports parameters that do not fit the method.
func NewInvalidParams(data any) *RequestError {
	return NewRequestError(codeInvalidParams, "Invalid params", data)
}

// NewInternalError reports a failure inside the receiver.
func NewInternalError(data any) *RequestError {
	return NewRequestError(codeInternalError, "Internal error", data)
}

// NewRequestCancelled reports a request that was cancelled before it finished.
func NewRequestCancelled(data any) *RequestError {
	return NewRequestError(codeRequestCancelled, "Request cancelled", data)
}

// NewAuthRequired reports that the method needs authentication first.
func NewAuthRequired(data any) *RequestError {
	return NewRequestError(codeAuthRequired, "Authentication required", data)
}

// NewResourceNotFound reports a resource, such as a session, that does not exist.
func NewResourceNotFound(data any) *RequestError {
	return NewRequestError(codeResourceNotFound, "Resource not found", data)
}

// toReqErr turns a handler's error into the error object sent to the peer.
func toReqErr(err error) *RequestError {
	if err == nil {
		return nil
	}
	var re *RequestError
	if errors.As(err, &re) {
		return re
	}
	if errors.Is(err, context.Canceled) {
		return NewRequestCancelled(map[string]any{"error": err.Error()})
	}
	return NewInternalError(map[string]any{"error": err.Error()})
}
