package main

import (
	"os"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// TestFunctionalParity keeps the interface, the REST API, MCP and the
// coverage matrix (docs/api/COUVERTURE.md) in step:
//   - every interface method (Wails binding) is documented, with its API
//     operation or as interface-only;
//   - every API operation is documented, and every operation named in the
//     matrix exists;
//   - MCP exposes every operation except the documented exclusions.
func TestFunctionalParity(t *testing.T) {
	_, srv := startTestApp(t)
	c := apiClient{t: t, base: srv.URL, key: bootstrapKey(t, "parity", "*")}
	doc, err := os.ReadFile("docs/api/COUVERTURE.md")
	if err != nil {
		t.Fatal(err)
	}
	matrix := string(doc)
	documented := map[string]bool{}
	for _, m := range regexp.MustCompile("`([^`]+)`").FindAllStringSubmatch(matrix, -1) {
		documented[m[1]] = true
	}

	appType := reflect.TypeOf(&App{})
	for i := 0; i < appType.NumMethod(); i++ {
		if name := appType.Method(i).Name; !documented[name] {
			t.Errorf("interface method %s missing from docs/api/COUVERTURE.md", name)
		}
	}

	r := apiClient{t: t, base: srv.URL}.do("GET", "/api/v1/openapi.json", nil)
	expect(t, r, 200, "openapi")
	ops := map[string]bool{}
	for _, item := range r.Body["paths"].(map[string]any) {
		for _, op := range item.(map[string]any) {
			ops[op.(map[string]any)["operationId"].(string)] = true
		}
	}
	for id := range ops {
		if !documented[id] {
			t.Errorf("API operation %s missing from docs/api/COUVERTURE.md", id)
		}
	}
	opToken := regexp.MustCompile(`^[a-z_]+(\.[a-z_]+)+$`)
	for _, line := range strings.Split(matrix, "\n") {
		cells := strings.Split(line, "|")
		if len(cells) < 5 || !strings.HasPrefix(strings.TrimSpace(line), "|") {
			continue
		}
		// Third column of the matrix tables: "Opération API".
		for _, m := range regexp.MustCompile("`([^`]+)`").FindAllStringSubmatch(cells[3], -1) {
			if opToken.MatchString(m[1]) && !ops[m[1]] {
				t.Errorf("COUVERTURE.md names unknown operation %s", m[1])
			}
		}
	}

	// MCP: every operation is a tool, except the SSE streams, the Prometheus
	// endpoint and the internal desktop relay (documented exclusions).
	excluded := map[string]bool{"jobs.events": true, "events.stream": true, "system.metrics": true, "desktop.call": true}
	res := c.do("POST", "/mcp", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list", "params": map[string]any{}})
	expect(t, res, 200, "tools/list")
	tools := map[string]bool{}
	for _, tool := range res.Body["result"].(map[string]any)["tools"].([]any) {
		tools[tool.(map[string]any)["name"].(string)] = true
	}
	var missing, extra []string
	for id := range ops {
		name := strings.ReplaceAll(id, ".", "_")
		if excluded[id] == tools[name] {
			if excluded[id] {
				extra = append(extra, name)
			} else {
				missing = append(missing, name)
			}
		}
	}
	sort.Strings(missing)
	sort.Strings(extra)
	if len(missing)+len(extra) > 0 || len(tools) != len(ops)-len(excluded) {
		t.Fatalf("MCP tools differ from the API: missing %v, unexpected %v (%d tools, %d operations)", missing, extra, len(tools), len(ops))
	}
}
