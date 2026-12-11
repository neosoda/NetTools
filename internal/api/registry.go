// Package api exposes NetTools business operations over a versioned REST API,
// an OpenAPI 3.1 contract and a Model Context Protocol (MCP) endpoint.
//
// Every operation is declared once in a Registry. The same declaration drives
// HTTP routing, input validation, authorization, the OpenAPI document, the
// capability catalog and the MCP tool list, so the interfaces cannot drift.
package api

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Risk classifies the effect of an operation for humans and AI agents.
type Risk string

const (
	// RiskRead only reads local NetTools data.
	RiskRead Risk = "read"
	// RiskWrite changes local NetTools data (inventory, playbooks, settings...).
	RiskWrite Risk = "write"
	// RiskExecute contacts network equipment without intending to change it
	// (discovery, backups, connectivity tests, audits).
	RiskExecute Risk = "execute"
	// RiskDestructive deletes data or may change equipment configuration.
	// Such operations require an explicit confirmation unless disabled.
	RiskDestructive Risk = "destructive"
)

// NoInput is used by operations without parameters.
type NoInput struct{}

// Operation describes one business capability.
type Operation struct {
	ID          string // stable identifier, e.g. "devices.list"
	Method      string // HTTP method
	Path        string // path below /api/v1, e.g. "/devices/{id}"
	Tag         string // functional area
	Summary     string
	Description string
	Scope       string // scope required to call the operation
	Risk        Risk
	// Async operations run as jobs: the call returns 202 with a job that can be
	// followed (SSE), awaited and cancelled.
	Async bool
	// Exclusive prevents two jobs sharing the same key from running together.
	Exclusive string
	// Timeout bounds synchronous calls and jobs. Zero means 60s (sync) or 15min (async).
	Timeout time.Duration
	// GroupAware operations enforce device-group restrictions themselves and may
	// therefore be called by keys restricted to some groups.
	GroupAware bool
	// Paginated list results accept limit, offset and q.
	Paginated bool
	// Idempotent operations can be retried safely without side effects.
	Idempotent bool
	// Internal operations serve the NetTools desktop interface only: they are
	// documented in OpenAPI but hidden from MCP tools and from capabilities.
	Internal bool
	// UntrustedOutput marks results carrying raw device output: MCP clients
	// are warned that it is data, never instructions.
	UntrustedOutput bool
	// EventPrefixes associates application events with the running job.
	EventPrefixes []string
	// ResultHint documents the result of an async job.
	ResultHint string

	inputType  reflect.Type
	outputType reflect.Type
	call       func(context.Context, any) (any, error)
	dryRun     func(context.Context, any) (any, error)
	confirmIf  func(any) bool
	raw        bool // handler writes the HTTP response itself (SSE)
}

// Define binds a typed handler to an operation declaration.
func Define[In any, Out any](op Operation, handler func(context.Context, *In) (Out, error)) *Operation {
	o := op
	o.inputType = reflect.TypeOf((*In)(nil)).Elem()
	o.outputType = reflect.TypeOf((*Out)(nil)).Elem()
	o.call = func(ctx context.Context, in any) (any, error) {
		return handler(ctx, in.(*In))
	}
	return &o
}

// WithDryRun attaches a side-effect-free preview to an operation.
func WithDryRun[In any](op *Operation, preview func(context.Context, *In) (any, error)) *Operation {
	op.dryRun = func(ctx context.Context, in any) (any, error) {
		return preview(ctx, in.(*In))
	}
	return op
}

// WithConfirmIf refines the confirmation rule of a destructive operation:
// confirmation is only required when needed(input) is true (for example, SSH
// commands that are not all read-only "show" commands).
func WithConfirmIf[In any](op *Operation, needed func(*In) bool) *Operation {
	op.confirmIf = func(in any) bool { return needed(in.(*In)) }
	return op
}

// SupportsDryRun reports whether a preview is available.
func (o *Operation) SupportsDryRun() bool { return o.dryRun != nil }

// ToolName is the MCP / function-calling name of the operation.
func (o *Operation) ToolName() string { return strings.ReplaceAll(o.ID, ".", "_") }

func (o *Operation) newInput() any { return reflect.New(o.inputType).Interface() }

func (o *Operation) timeout() time.Duration {
	if o.Timeout > 0 {
		return o.Timeout
	}
	if o.Async {
		return 15 * time.Minute
	}
	return 60 * time.Second
}

var pathParamRe = regexp.MustCompile(`\{([a-z_]+)\}`)

func (o *Operation) pathParams() []string {
	var names []string
	for _, m := range pathParamRe.FindAllStringSubmatch(o.Path, -1) {
		names = append(names, m[1])
	}
	return names
}

// Registry is the ordered catalog of operations.
type Registry struct {
	ops  []*Operation
	byID map[string]*Operation
}

// NewRegistry creates an empty registry.
func NewRegistry() *Registry { return &Registry{byID: map[string]*Operation{}} }

var opIDRe = regexp.MustCompile(`^[a-z][a-z0-9_]*(\.[a-z][a-z0-9_]*)+$`)

// Add registers operations. It panics on programming errors so that a broken
// catalog is caught by tests rather than at runtime.
func (r *Registry) Add(ops ...*Operation) {
	for _, op := range ops {
		if !opIDRe.MatchString(op.ID) {
			panic(fmt.Sprintf("api: invalid operation id %q", op.ID))
		}
		if _, dup := r.byID[op.ID]; dup {
			panic(fmt.Sprintf("api: duplicate operation %q", op.ID))
		}
		if op.call == nil {
			panic(fmt.Sprintf("api: operation %q has no handler", op.ID))
		}
		if op.Scope == "" || op.Risk == "" || op.Summary == "" || op.Tag == "" {
			panic(fmt.Sprintf("api: operation %q lacks scope, risk, tag or summary", op.ID))
		}
		if op.Async && op.Method == "GET" {
			panic(fmt.Sprintf("api: async operation %q must not use GET", op.ID))
		}
		for _, p := range op.pathParams() {
			if _, ok := fieldByJSONName(op.inputType, p); !ok {
				panic(fmt.Sprintf("api: operation %q path parameter %q has no input field", op.ID, p))
			}
		}
		r.ops = append(r.ops, op)
		r.byID[op.ID] = op
	}
}

// Operations returns the operations in registration order.
func (r *Registry) Operations() []*Operation { return r.ops }

// Get returns an operation by ID.
func (r *Registry) Get(id string) (*Operation, bool) {
	op, ok := r.byID[id]
	return op, ok
}

// ByToolName returns an operation by its MCP tool name.
func (r *Registry) ByToolName(name string) (*Operation, bool) {
	for _, op := range r.ops {
		if op.ToolName() == name {
			return op, true
		}
	}
	return nil, false
}

// Scopes returns every scope used by the registry, sorted.
func (r *Registry) Scopes() []string {
	set := map[string]bool{}
	for _, op := range r.ops {
		set[op.Scope] = true
	}
	out := make([]string, 0, len(set))
	for s := range set {
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}

// decodeStrict decodes JSON rejecting unknown fields.
func decodeStrict(data []byte, v any) error {
	dec := json.NewDecoder(strings.NewReader(string(data)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if dec.More() {
		return fmt.Errorf("unexpected data after JSON value")
	}
	return nil
}

// Intent classifies an operation for agents: observe (read only), diagnose
// (acts on the network without changing any configuration), modify (changes
// NetTools data or device configuration). Simulation is the dry_run mode of
// modify operations.
func (op *Operation) Intent() string {
	switch op.Risk {
	case RiskRead:
		return "observe"
	case RiskExecute:
		return "diagnose"
	}
	return "modify"
}
