package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/Miguel-Herrero/recadia/services/ops-gateway/internal/domain"
)

// The MCP server is the "streamable HTTP" transport reduced to what a read-only tool server needs:
// each POST carries one JSON-RPC message and gets one JSON answer; there are no sessions and no
// server-initiated stream. initialize, ping, tools/list and tools/call are all it speaks.

var supportedProtocols = []string{"2025-06-18", "2025-03-26", "2024-11-05"}

const instructions = "Read-only access to Recadia's orders and dispatch through named operations. " +
	"Every call needs `caller` (who you are, e.g. agent:builder) and `purpose` (the issue or alert you act for: issue:<number> or alert:<name>); " +
	"a call without them is refused. Personal data is masked and cannot be asked for. Every call is recorded."

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

const (
	codeParse          = -32700
	codeInvalidRequest = -32600
	codeNoMethod       = -32601
	codeInvalidParams  = -32602
)

func reply(w http.ResponseWriter, id json.RawMessage, result any) {
	writeJSON(w, http.StatusOK, rpcResponse{JSONRPC: "2.0", ID: id, Result: result})
}

func replyError(w http.ResponseWriter, id json.RawMessage, code int, msg string) {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	writeJSON(w, http.StatusOK, rpcResponse{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: code, Message: msg}})
}

func (a api) mcp(w http.ResponseWriter, r *http.Request) {
	var req rpcRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody)).Decode(&req); err != nil {
		replyError(w, nil, codeParse, "the body is not a JSON-RPC message (batches are not supported)")
		return
	}
	if req.JSONRPC != "2.0" || req.Method == "" {
		replyError(w, req.ID, codeInvalidRequest, "not a JSON-RPC 2.0 request")
		return
	}
	if len(req.ID) == 0 { // a notification: nothing to answer
		w.WriteHeader(http.StatusAccepted)
		return
	}
	switch req.Method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(req.Params, &p)
		version := supportedProtocols[0]
		for _, v := range supportedProtocols {
			if v == p.ProtocolVersion {
				version = v
			}
		}
		reply(w, req.ID, map[string]any{
			"protocolVersion": version,
			"capabilities":    map[string]any{"tools": map[string]any{"listChanged": false}},
			"serverInfo":      map[string]any{"name": "recadia-ops-gateway", "version": a.version},
			"instructions":    instructions,
		})
	case "ping":
		reply(w, req.ID, map[string]any{})
	case "tools/list":
		reply(w, req.ID, map[string]any{"tools": a.tools()})
	case "tools/call":
		a.toolCall(w, r, req)
	default:
		replyError(w, req.ID, codeNoMethod, "method not found: "+domain.Truncate(req.Method, 60))
	}
}

func (a api) tools() []map[string]any {
	tools := []map[string]any{}
	for _, op := range a.gw.Catalog() {
		props := map[string]any{
			"caller":  map[string]any{"type": "string", "description": "Who is asking, e.g. agent:builder."},
			"purpose": map[string]any{"type": "string", "description": "The issue or alert this call acts for: issue:<number> or alert:<name>."},
		}
		required := []string{"caller", "purpose"}
		for _, p := range op.Params {
			prop := map[string]any{"type": jsonType(p.Kind), "description": p.Description}
			switch p.Kind {
			case domain.KindState:
				prop["enum"] = domain.OrderStates
			case domain.KindCount:
				prop["minimum"], prop["maximum"] = 1, op.MaxRows
			case domain.KindOrderID, domain.KindDuration, domain.KindCity:
			}
			props[p.Name] = prop
			if p.Required {
				required = append(required, p.Name)
			}
		}
		tools = append(tools, map[string]any{
			"name":        op.Name,
			"description": op.Description + " At most " + strconv.Itoa(op.MaxRows) + " rows and " + op.TimeLimit.String() + "; an answer over either is cut and says so.",
			"inputSchema": map[string]any{"type": "object", "properties": props, "required": required, "additionalProperties": false},
			"annotations": map[string]any{"readOnlyHint": true, "destructiveHint": false, "idempotentHint": true, "openWorldHint": false},
		})
	}
	return tools
}

func (a api) toolCall(w http.ResponseWriter, r *http.Request, req rpcRequest) {
	var p struct {
		Name      string         `json:"name"`
		Arguments map[string]any `json:"arguments"`
	}
	if err := json.Unmarshal(req.Params, &p); err != nil || p.Name == "" {
		// Not a usable call, but still a call: it is written down, as refused.
		_, _ = a.gw.Call(r.Context(), domain.Request{Operation: p.Name})
		replyError(w, req.ID, codeInvalidParams, "tools/call needs a name and arguments")
		return
	}
	// caller and purpose travel with the arguments, because an MCP client connects once and the
	// purpose changes with the issue; the rest of the arguments are the operation's own.
	call := domain.Request{Operation: p.Name, Arguments: map[string]any{}}
	for k, v := range p.Arguments {
		switch k {
		case "caller":
			call.Caller, _ = v.(string)
		case "purpose":
			call.Purpose, _ = v.(string)
		default:
			call.Arguments[k] = v
		}
	}
	res, err := a.gw.Call(r.Context(), call)
	switch {
	case errors.Is(err, domain.ErrUnknownOperation):
		replyError(w, req.ID, codeInvalidParams, err.Error())
	case err != nil:
		reply(w, req.ID, toolResult(errorText(err), true))
	default:
		body, _ := json.Marshal(res)
		reply(w, req.ID, toolResult(string(body), false))
	}
}

func errorText(err error) string {
	switch {
	case errors.Is(err, domain.ErrRefused), errors.Is(err, domain.ErrInvalid), errors.Is(err, domain.ErrNotFound),
		errors.Is(err, domain.ErrUnavailable), errors.Is(err, domain.ErrAudit):
		return err.Error()
	}
	return "internal error"
}

func toolResult(text string, isError bool) map[string]any {
	return map[string]any{"content": []map[string]any{{"type": "text", "text": text}}, "isError": isError}
}
