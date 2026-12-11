package api

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
)

// OpenAPI builds the OpenAPI 3.1 document from the registry.
func (s *Server) OpenAPI() map[string]any {
	gen := newSchemaGen(false)
	errorSchema := map[string]any{"type": "object", "required": []string{"error"}, "properties": map[string]any{
		"error": gen.schema(reflect.TypeOf(Error{})),
	}}
	gen.defs["ErrorResponse"] = errorSchema
	errRef := map[string]any{"$ref": "#/components/schemas/ErrorResponse"}
	gen.defs["Meta"] = map[string]any{"type": "object", "properties": map[string]any{
		"request_id": map[string]any{"type": "string"},
		"operation":  map[string]any{"type": "string"},
		"job_id":     map[string]any{"type": "string"},
		"dry_run":    map[string]any{"type": "boolean"},
		"pagination": map[string]any{"type": "object", "properties": map[string]any{
			"total": map[string]any{"type": "integer"}, "limit": map[string]any{"type": "integer"},
			"offset": map[string]any{"type": "integer"}, "returned": map[string]any{"type": "integer"},
			"has_more": map[string]any{"type": "boolean"}, "q": map[string]any{"type": "string"},
		}},
	}}
	metaRef := map[string]any{"$ref": "#/components/schemas/Meta"}
	jobRef := gen.schema(reflect.TypeOf(JobView{}))

	errResp := func(desc string) map[string]any {
		return map[string]any{"description": desc, "content": map[string]any{"application/json": map[string]any{"schema": errRef}}}
	}
	paths := map[string]any{}
	tags := map[string]bool{}
	for _, op := range s.reg.Operations() {
		tags[op.Tag] = true
		p := "/api/v1" + op.Path
		item, _ := paths[p].(map[string]any)
		if item == nil {
			item = map[string]any{}
			paths[p] = item
		}
		var params []any
		pathSet := map[string]bool{}
		for _, name := range op.pathParams() {
			pathSet[name] = true
			f, _ := fieldByJSONName(op.inputType, name)
			s := gen.schema(f.Type)
			params = append(params, map[string]any{"name": name, "in": "path", "required": true, "schema": s, "description": f.Tag.Get("doc")})
		}
		bodyProps := false
		for i := 0; i < op.inputType.NumField(); i++ {
			f := op.inputType.Field(i)
			name, ok := jsonName(f)
			if !ok || pathSet[name] {
				continue
			}
			if op.Method == "GET" || f.Tag.Get("in") == "query" {
				sch := gen.schema(f.Type)
				applyFieldTags(sch, f)
				params = append(params, map[string]any{"name": name, "in": "query", "required": f.Tag.Get("required") == "true", "schema": sch, "explode": false, "style": "form"})
			} else {
				bodyProps = true
			}
		}
		if op.Paginated {
			params = append(params,
				map[string]any{"name": "limit", "in": "query", "schema": map[string]any{"type": "integer", "default": 100, "maximum": 1000}},
				map[string]any{"name": "offset", "in": "query", "schema": map[string]any{"type": "integer", "default": 0}},
				map[string]any{"name": "q", "in": "query", "description": "Case-insensitive search across item fields.", "schema": map[string]any{"type": "string"}})
		}
		if op.dryRun != nil {
			params = append(params, map[string]any{"name": "dry_run", "in": "query", "description": "Simulate: return a preview without side effects.", "schema": map[string]any{"type": "boolean"}})
		}
		if op.Risk == RiskDestructive {
			params = append(params, map[string]any{"name": "confirm", "in": "query", "description": "Required (true) for destructive operations unless confirmation is disabled. Header X-NetTools-Confirm is equivalent.", "schema": map[string]any{"type": "boolean"}})
		}
		if op.Async {
			params = append(params, map[string]any{"name": "wait", "in": "query", "description": "Wait up to N seconds (max 120) for the job to finish.", "schema": map[string]any{"type": "integer", "maximum": 120}})
		}
		if op.Method != "GET" {
			params = append(params, map[string]any{"name": "Idempotency-Key", "in": "header", "description": "Makes retries safe for 24h.", "schema": map[string]any{"type": "string"}})
		}

		responses := map[string]any{
			"400": errResp("Invalid request"), "401": errResp("Missing or invalid API key"),
			"403": errResp("Insufficient scope or restricted key"), "429": errResp("Rate limited"),
		}
		if op.raw {
			responses["200"] = map[string]any{"description": "Server-Sent Events stream (event: <type>, data: Event JSON).",
				"content": map[string]any{"text/event-stream": map[string]any{"schema": map[string]any{"type": "string"}}}}
		} else if op.Async {
			responses["202"] = map[string]any{"description": "Job accepted. Follow links.self, links.events.", "content": map[string]any{"application/json": map[string]any{"schema": map[string]any{
				"type": "object", "properties": map[string]any{"data": jobRef, "meta": metaRef}}}}}
			responses["200"] = map[string]any{"description": "Job finished within the wait delay; data.result holds the result.", "content": map[string]any{"application/json": map[string]any{"schema": map[string]any{
				"type": "object", "properties": map[string]any{"data": jobRef, "meta": metaRef}}}}}
			responses["409"] = errResp("A job of the same kind is already running")
		} else {
			outSchema := gen.schema(op.outputType)
			responses["200"] = map[string]any{"description": "Success", "content": map[string]any{"application/json": map[string]any{"schema": map[string]any{
				"type": "object", "properties": map[string]any{"data": outSchema, "meta": metaRef}}}}}
			responses["422"] = errResp("Rejected by the NetTools engine")
		}
		if op.Risk == RiskDestructive {
			responses["428"] = errResp("Confirmation required; details.preview shows the impact")
		}
		desc := op.Description
		if op.ResultHint != "" {
			desc += "\n\nRésultat de la tâche : " + op.ResultHint
		}
		entry := map[string]any{
			"operationId": op.ID, "summary": op.Summary, "description": desc, "tags": []string{op.Tag},
			"parameters": params, "responses": responses,
			"x-nettools-scope": op.Scope, "x-nettools-risk": op.Risk, "x-nettools-async": op.Async,
			"x-nettools-dry-run": op.dryRun != nil, "x-nettools-tool": op.ToolName(), "x-nettools-group-aware": op.GroupAware,
		}
		if bodyProps {
			sch := gen.schema(op.inputType)
			entry["requestBody"] = map[string]any{"required": true, "content": map[string]any{"application/json": map[string]any{"schema": sch}}}
		}
		item[strings.ToLower(op.Method)] = entry
	}

	tagList := []any{}
	for _, t := range []string{"system", "inventory", "groups", "credentials", "discovery", "backups", "commands", "playbooks", "audit", "diff", "scheduler", "logs", "settings", "jobs", "api-admin"} {
		if tags[t] {
			tagList = append(tagList, map[string]any{"name": t})
		}
	}
	return map[string]any{
		"openapi": "3.1.0",
		"info": map[string]any{
			"title":   "NetTools API",
			"version": s.opts.Version,
			"description": "API REST de NetTools : inventaire, découverte SNMP, sauvegardes SSH, commandes, playbooks, audit, comparaison, planification et journaux. " +
				"Toutes les opérations partagent le moteur de l'application. Authentification : Authorization: Bearer <clé API>. " +
				"Les opérations destructrices exigent confirm=true ; dry_run=true simule quand c'est possible. Serveur MCP : POST /mcp.",
			"license": map[string]any{"name": "Apache-2.0", "identifier": "Apache-2.0"},
		},
		"servers":  []any{map[string]any{"url": "/"}},
		"security": []any{map[string]any{"bearerAuth": []any{}}, map[string]any{"apiKeyHeader": []any{}}},
		"tags":     tagList,
		"paths":    paths,
		"components": map[string]any{
			"schemas": gen.defs,
			"securitySchemes": map[string]any{
				"bearerAuth":   map[string]any{"type": "http", "scheme": "bearer", "description": "Clé API NetTools (ntk_...)."},
				"apiKeyHeader": map[string]any{"type": "apiKey", "in": "header", "name": "X-API-Key"},
			},
		},
	}
}

func (s *Server) openAPIHandler(w http.ResponseWriter, r *http.Request) {
	data, _ := json.MarshalIndent(s.OpenAPI(), "", "  ")
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_, _ = w.Write(data)
}
