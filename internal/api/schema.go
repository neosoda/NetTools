package api

import (
	"encoding/json"
	"fmt"
	"path"
	"reflect"
	"strconv"
	"strings"
	"time"
)

// Input struct tags understood by the API:
//
//	json:"name"        field name (required)
//	in:"path|query"    where the field is read from in REST calls (default: body,
//	                   or query string for GET operations)
//	doc:"..."          description published in OpenAPI and MCP schemas
//	required:"true"    the field must be present and non-empty
//	enum:"a,b"         allowed string values
//	max:"N"            maximum string length or number of items
//	min:"N", maxval:"N" integer bounds
//	example:"..."      example value

var timeType = reflect.TypeOf(time.Time{})
var rawMessageType = reflect.TypeOf(json.RawMessage{})

// schemaGen produces JSON Schema (draft 2020-12, as used by OpenAPI 3.1).
type schemaGen struct {
	inline bool                      // inline every type (MCP tools)
	defs   map[string]map[string]any // components.schemas
	names  map[reflect.Type]string
	stack  map[reflect.Type]bool
}

func newSchemaGen(inline bool) *schemaGen {
	return &schemaGen{inline: inline, defs: map[string]map[string]any{}, names: map[reflect.Type]string{}, stack: map[reflect.Type]bool{}}
}

func (g *schemaGen) typeName(t reflect.Type) string {
	if n, ok := g.names[t]; ok {
		return n
	}
	name := t.Name()
	if name == "" {
		name = "Anonymous"
	}
	for _, other := range g.names {
		if other == name {
			pkg := path.Base(t.PkgPath())
			name = strings.ToUpper(pkg[:1]) + pkg[1:] + name
			break
		}
	}
	g.names[t] = name
	return name
}

func (g *schemaGen) schema(t reflect.Type) map[string]any {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	switch {
	case t == timeType:
		return map[string]any{"type": "string", "format": "date-time"}
	case t == rawMessageType:
		return map[string]any{}
	}
	switch t.Kind() {
	case reflect.String:
		return map[string]any{"type": "string"}
	case reflect.Bool:
		return map[string]any{"type": "boolean"}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return map[string]any{"type": "integer"}
	case reflect.Float32, reflect.Float64:
		return map[string]any{"type": "number"}
	case reflect.Slice, reflect.Array:
		if t.Elem().Kind() == reflect.Uint8 {
			return map[string]any{"type": "string", "contentEncoding": "base64"}
		}
		return map[string]any{"type": "array", "items": g.schema(t.Elem())}
	case reflect.Map:
		return map[string]any{"type": "object", "additionalProperties": g.schema(t.Elem())}
	case reflect.Interface:
		return map[string]any{}
	case reflect.Struct:
		if g.inline || t.Name() == "" {
			if g.stack[t] {
				return map[string]any{"type": "object"}
			}
			g.stack[t] = true
			defer delete(g.stack, t)
			return g.structSchema(t)
		}
		name := g.typeName(t)
		if _, done := g.defs[name]; !done {
			g.defs[name] = map[string]any{"type": "object"} // placeholder against recursion
			g.defs[name] = g.structSchema(t)
		}
		return map[string]any{"$ref": "#/components/schemas/" + name}
	}
	return map[string]any{}
}

func (g *schemaGen) structSchema(t reflect.Type) map[string]any {
	props := map[string]any{}
	var order []string
	var required []string
	var walk func(reflect.Type)
	walk = func(t reflect.Type) {
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			if f.Anonymous && f.Type.Kind() == reflect.Struct && f.Tag.Get("json") == "" {
				walk(f.Type)
				continue
			}
			name, ok := jsonName(f)
			if !ok {
				continue
			}
			s := g.schema(f.Type)
			if _, isRef := s["$ref"]; isRef && f.Tag.Get("doc") != "" {
				s = map[string]any{"allOf": []any{s}}
			}
			applyFieldTags(s, f)
			props[name] = s
			order = append(order, name)
			if f.Tag.Get("required") == "true" {
				required = append(required, name)
			}
		}
	}
	walk(t)
	out := map[string]any{"type": "object", "properties": props}
	if len(required) > 0 {
		out["required"] = required
	}
	_ = order
	return out
}

func applyFieldTags(s map[string]any, f reflect.StructField) {
	if d := f.Tag.Get("doc"); d != "" {
		s["description"] = d
	}
	if e := f.Tag.Get("enum"); e != "" {
		s["enum"] = strings.Split(e, ",")
	}
	if ex := f.Tag.Get("example"); ex != "" {
		s["examples"] = []any{ex}
	}
	if m := f.Tag.Get("max"); m != "" {
		n, _ := strconv.Atoi(m)
		switch s["type"] {
		case "string":
			s["maxLength"] = n
		case "array":
			s["maxItems"] = n
		}
	}
	if m := f.Tag.Get("min"); m != "" {
		n, _ := strconv.Atoi(m)
		s["minimum"] = n
	}
	if m := f.Tag.Get("maxval"); m != "" {
		n, _ := strconv.Atoi(m)
		s["maximum"] = n
	}
}

// jsonName returns the JSON name of an exported field.
func jsonName(f reflect.StructField) (string, bool) {
	if !f.IsExported() {
		return "", false
	}
	tag := f.Tag.Get("json")
	if tag == "-" {
		return "", false
	}
	name, _, _ := strings.Cut(tag, ",")
	if name == "" {
		name = f.Name
	}
	return name, true
}

func fieldByJSONName(t reflect.Type, name string) (reflect.StructField, bool) {
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if n, ok := jsonName(f); ok && n == name {
			return f, true
		}
	}
	return reflect.StructField{}, false
}

// bindParams sets input fields from path and query string values.
func bindParams(in any, op *Operation, path map[string]string, query map[string][]string) *Error {
	v := reflect.ValueOf(in).Elem()
	t := v.Type()
	for name, val := range path {
		f, _ := fieldByJSONName(t, name)
		if err := setField(v.FieldByIndex(f.Index), []string{val}); err != nil {
			return BadRequest("path parameter %s: %v", name, err)
		}
	}
	for name, vals := range query {
		if reservedQuery(op, name) {
			continue
		}
		f, ok := fieldByJSONName(t, name)
		where := f.Tag.Get("in")
		if !ok || where == "path" || (where != "query" && op.Method != "GET") {
			return BadRequest("unknown query parameter %q", name)
		}
		if err := setField(v.FieldByIndex(f.Index), vals); err != nil {
			return BadRequest("query parameter %s: %v", name, err)
		}
	}
	return nil
}

func reservedQuery(op *Operation, name string) bool {
	switch name {
	case "dry_run", "confirm", "wait":
		return true
	case "limit", "offset", "q":
		return op.Paginated
	}
	return false
}

func setField(fv reflect.Value, vals []string) error {
	switch fv.Kind() {
	case reflect.String:
		fv.SetString(vals[len(vals)-1])
	case reflect.Bool:
		b, err := strconv.ParseBool(vals[len(vals)-1])
		if err != nil {
			return fmt.Errorf("boolean expected")
		}
		fv.SetBool(b)
	case reflect.Int, reflect.Int64, reflect.Int32:
		n, err := strconv.ParseInt(vals[len(vals)-1], 10, 64)
		if err != nil {
			return fmt.Errorf("integer expected")
		}
		fv.SetInt(n)
	case reflect.Slice:
		if fv.Type().Elem().Kind() != reflect.String {
			return fmt.Errorf("unsupported parameter type")
		}
		var items []string
		for _, v := range vals {
			for _, p := range strings.Split(v, ",") {
				if p = strings.TrimSpace(p); p != "" {
					items = append(items, p)
				}
			}
		}
		fv.Set(reflect.ValueOf(items))
	default:
		return fmt.Errorf("unsupported parameter type")
	}
	return nil
}

// validateInput enforces required/enum/max/min tags.
func validateInput(in any) *Error {
	v := reflect.ValueOf(in).Elem()
	t := v.Type()
	var problems []string
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		name, ok := jsonName(f)
		if !ok {
			continue
		}
		fv := v.Field(i)
		if f.Tag.Get("required") == "true" && isEmpty(fv) {
			problems = append(problems, name+": required")
			continue
		}
		if m := f.Tag.Get("max"); m != "" {
			n, _ := strconv.Atoi(m)
			if (fv.Kind() == reflect.String || fv.Kind() == reflect.Slice) && fv.Len() > n {
				problems = append(problems, fmt.Sprintf("%s: at most %d", name, n))
			}
		}
		if fv.Kind() == reflect.Int {
			if m := f.Tag.Get("min"); m != "" {
				if n, _ := strconv.Atoi(m); fv.Int() < int64(n) && !fv.IsZero() {
					problems = append(problems, fmt.Sprintf("%s: minimum %d", name, n))
				}
			}
			if m := f.Tag.Get("maxval"); m != "" {
				if n, _ := strconv.Atoi(m); fv.Int() > int64(n) {
					problems = append(problems, fmt.Sprintf("%s: maximum %d", name, n))
				}
			}
		}
		if e := f.Tag.Get("enum"); e != "" && fv.Kind() == reflect.String && fv.String() != "" {
			allowed := strings.Split(e, ",")
			found := false
			for _, a := range allowed {
				if a == fv.String() {
					found = true
				}
			}
			if !found {
				problems = append(problems, fmt.Sprintf("%s: must be one of %s", name, e))
			}
		}
		if fv.Kind() == reflect.String && strings.ContainsRune(fv.String(), 0) {
			problems = append(problems, name+": NUL character not allowed")
		}
	}
	if len(problems) > 0 {
		e := BadRequest("invalid parameters: %s", strings.Join(problems, "; "))
		e.Details = problems
		return e
	}
	return nil
}

func isEmpty(v reflect.Value) bool {
	switch v.Kind() {
	case reflect.String:
		return strings.TrimSpace(v.String()) == ""
	case reflect.Slice, reflect.Map:
		return v.Len() == 0
	}
	return v.IsZero()
}
