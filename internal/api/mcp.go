package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"time"

	"github.com/google/uuid"
)

// MCP (Model Context Protocol) endpoint: JSON-RPC 2.0 over streamable HTTP,
// answering with application/json. Each registry operation is a tool, so MCP
// clients reach exactly the same engine, scopes and guards as REST clients.

var mcpVersions = []string{"2025-06-18", "2025-03-26", "2024-11-05"}

const mcpInstructions = `NetTools administre des équipements réseau (inventaire, découverte SNMP, sauvegardes SSH, commandes, playbooks, audit).
Bonnes pratiques :
1. Appelez system_capabilities pour découvrir les opérations autorisées à votre clé.
2. Lisez avant d'agir (inventory_devices_list, groups_list).
3. Pour toute modification, appelez d'abord l'outil avec dry_run=true, montrez l'aperçu à l'utilisateur, puis répétez avec confirm=true seulement après accord.
4. Les opérations longues renvoient une tâche : suivez-la avec jobs_get (wait_seconds, include_events) et annulez avec jobs_cancel.
Les secrets ne sont jamais renvoyés.`

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

func (s *Server) mcpHandler(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	entry := RequestLog{Time: start.UTC(), RequestID: uuid.NewString(), Method: r.Method, Path: r.URL.Path, Operation: "mcp", Remote: remoteIP(r), Source: "mcp"}
	status := http.StatusOK
	defer func() {
		entry.Status, entry.DurationMs = status, time.Since(start).Milliseconds()
		s.logRequest(entry)
	}()
	s.inFlight.Add(1)
	defer s.inFlight.Add(-1)

	p, aerr := s.authenticate(r)
	if aerr != nil {
		status = aerr.Status
		w.Header().Set("WWW-Authenticate", `Bearer realm="nettools"`)
		writeError(w, entry.RequestID, aerr)
		return
	}
	p.Source = "mcp"
	entry.KeyID, entry.KeyName = p.KeyID, p.Name

	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, s.config().MaxBodyBytes))
	if err != nil {
		status = http.StatusRequestEntityTooLarge
		writeJSON(w, status, rpcResponse{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &rpcError{Code: -32600, Message: "request too large"}})
		return
	}
	body = bytes.TrimSpace(body)
	if len(body) > 0 && body[0] == '[' {
		var batch []rpcRequest
		if err := json.Unmarshal(body, &batch); err != nil {
			writeJSON(w, http.StatusOK, rpcResponse{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &rpcError{Code: -32700, Message: "parse error"}})
			return
		}
		var out []rpcResponse
		for _, req := range batch {
			if resp, ok := s.mcpDispatch(r.Context(), p, req, &entry); ok {
				out = append(out, resp)
			}
		}
		if len(out) == 0 {
			status = http.StatusAccepted
			w.WriteHeader(status)
			return
		}
		writeJSON(w, http.StatusOK, out)
		return
	}
	var req rpcRequest
	if err := json.Unmarshal(body, &req); err != nil {
		writeJSON(w, http.StatusOK, rpcResponse{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &rpcError{Code: -32700, Message: "parse error"}})
		return
	}
	resp, ok := s.mcpDispatch(r.Context(), p, req, &entry)
	if !ok {
		status = http.StatusAccepted
		w.WriteHeader(status)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

// mcpDispatch handles one JSON-RPC message. ok=false for notifications.
func (s *Server) mcpDispatch(ctx context.Context, p *Principal, req rpcRequest, entry *RequestLog) (rpcResponse, bool) {
	if len(req.ID) == 0 || string(req.ID) == "null" {
		return rpcResponse{}, false // notification (e.g. notifications/initialized)
	}
	resp := rpcResponse{JSONRPC: "2.0", ID: req.ID}
	if req.JSONRPC != "2.0" {
		resp.Error = &rpcError{Code: -32600, Message: "jsonrpc must be 2.0"}
		return resp, true
	}
	entry.Operation = "mcp:" + req.Method
	switch req.Method {
	case "initialize":
		var params struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(req.Params, &params)
		version := mcpVersions[0]
		for _, v := range mcpVersions {
			if v == params.ProtocolVersion {
				version = v
			}
		}
		resp.Result = map[string]any{
			"protocolVersion": version,
			"capabilities":    map[string]any{"tools": map[string]any{"listChanged": false}},
			"serverInfo":      map[string]any{"name": "nettools", "title": "NetTools", "version": s.opts.Version},
			"instructions":    mcpInstructions,
		}
	case "ping":
		resp.Result = map[string]any{}
	case "tools/list":
		resp.Result = map[string]any{"tools": s.mcpTools(p)}
	case "tools/call":
		resp.Result = s.mcpCall(ctx, p, req.Params, entry)
	case "resources/list":
		resp.Result = map[string]any{"resources": []any{}}
	case "prompts/list":
		resp.Result = map[string]any{"prompts": []any{}}
	default:
		resp.Error = &rpcError{Code: -32601, Message: "method not found: " + req.Method}
	}
	return resp, true
}

func (s *Server) mcpTools(p *Principal) []map[string]any {
	gen := newSchemaGen(true)
	cfg := s.config()
	var tools []map[string]any
	for _, op := range s.reg.Operations() {
		if op.raw {
			continue
		}
		if op.Scope != "authenticated" && !p.HasScope(op.Scope) {
			continue
		}
		if p.Restricted() && !op.GroupAware {
			continue
		}
		schema := gen.schema(op.inputType)
		props, _ := schema["properties"].(map[string]any)
		if props == nil {
			props = map[string]any{}
			schema["properties"] = props
		}
		if op.dryRun != nil {
			props["dry_run"] = map[string]any{"type": "boolean", "description": "Simuler sans effet et renvoyer un aperçu. Recommandé avant toute modification."}
		}
		if op.Risk == RiskDestructive && !cfg.DisableConfirmation {
			props["confirm"] = map[string]any{"type": "boolean", "description": "Obligatoire (true) pour exécuter cette opération destructrice, après validation humaine de l'aperçu."}
		}
		if op.Async {
			props["wait"] = map[string]any{"type": "integer", "maximum": 120, "description": "Secondes d'attente de la fin de la tâche (défaut 20)."}
		}
		if op.Paginated {
			props["limit"] = map[string]any{"type": "integer", "maximum": 1000}
			props["offset"] = map[string]any{"type": "integer"}
			props["q"] = map[string]any{"type": "string", "description": "Recherche texte insensible à la casse."}
		}
		desc := op.Summary + ". " + op.Description
		if op.Async {
			desc += " Opération longue : renvoie une tâche à suivre avec jobs_get."
		}
		if op.ResultHint != "" {
			desc += " Résultat : " + op.ResultHint
		}
		desc += " [risque: " + string(op.Risk) + ", scope: " + op.Scope + "]"
		tools = append(tools, map[string]any{
			"name": op.ToolName(), "title": op.Summary, "description": desc, "inputSchema": schema,
			"annotations": map[string]any{
				"title":           op.Summary,
				"readOnlyHint":    op.Risk == RiskRead,
				"destructiveHint": op.Risk == RiskDestructive,
				"idempotentHint":  op.Idempotent,
				"openWorldHint":   op.Risk == RiskExecute || op.Risk == RiskDestructive,
			},
		})
	}
	return tools
}

func (s *Server) mcpCall(ctx context.Context, p *Principal, raw json.RawMessage, entry *RequestLog) map[string]any {
	start := time.Now()
	var params struct {
		Name      string                     `json:"name"`
		Arguments map[string]json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(raw, &params); err != nil {
		return toolError(BadRequest("invalid tools/call params"))
	}
	op, ok := s.reg.ByToolName(params.Name)
	if !ok || op.raw {
		return toolError(NotFound("unknown tool %q", params.Name))
	}
	entry.Operation = op.ID
	args := params.Arguments
	if args == nil {
		args = map[string]json.RawMessage{}
	}
	c := call{op: op, principal: p, requestID: entry.RequestID, wait: 20 * time.Second}
	take := func(name string, dst any) {
		if v, ok := args[name]; ok {
			_ = json.Unmarshal(v, dst)
			delete(args, name)
		}
	}
	take("dry_run", &c.dryRun)
	take("confirm", &c.confirm)
	if op.Async {
		var wsec int
		take("wait", &wsec)
		if wsec > 0 && wsec <= 120 {
			c.wait = time.Duration(wsec) * time.Second
		}
	}
	if op.Paginated {
		take("limit", &c.limit)
		take("offset", &c.offset)
		take("q", &c.q)
	}
	in := op.newInput()
	rest, _ := json.Marshal(args)
	if err := decodeStrict(rest, in); err != nil {
		return toolError(BadRequest("invalid arguments: %v", err))
	}
	if e := validateInput(in); e != nil {
		return toolError(e)
	}
	c.input = in
	out, e := s.invoke(ctx, c)
	status := "success"
	code := out.status
	if e != nil {
		status, code = "failure", e.Status
	}
	if op.Risk != RiskRead || e != nil {
		s.audit("api."+op.ID, p.KeyID, map[string]any{"key": p.Name, "via": "mcp", "status": code, "request_id": entry.RequestID, "dry_run": c.dryRun, "risk": op.Risk}, status, time.Since(start))
	}
	if e != nil {
		return toolError(e)
	}
	structured := map[string]any{"data": out.data, "meta": out.meta}
	text, _ := json.Marshal(structured)
	return map[string]any{"content": []any{map[string]any{"type": "text", "text": string(text)}}, "structuredContent": structured, "isError": false}
}

func toolError(e *Error) map[string]any {
	body := map[string]any{"error": map[string]any{"code": e.Code, "message": e.Message, "details": e.Details}}
	text, _ := json.Marshal(body)
	return map[string]any{"content": []any{map[string]any{"type": "text", "text": string(text)}}, "structuredContent": body, "isError": true}
}
