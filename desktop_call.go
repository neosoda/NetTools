package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"time"

	"nettools/internal/api"
	"nettools/internal/logger"
)

// desktop.call lets the NetTools interface drive an engine that runs elsewhere
// (Windows service, --headless): the interface forwards each of its calls and
// the engine runs the same App method. It is reserved to keys holding
// desktop:control (administrator profile) and hidden from MCP and from the
// capability catalog.

// DesktopCallInput is one interface call.
type DesktopCallInput struct {
	Method string            `json:"method" required:"true" max:"100" doc:"Name of the interface method."`
	Args   []json.RawMessage `json:"args" max:"20" doc:"Positional arguments."`
}

// Methods that only make sense inside the interface process: they open local
// dialogs or manage the interface's own connection to the engine.
var desktopLocalOnly = map[string]bool{
	"EngineCall": true, "ConnectEngine": true, "GetEngineConnection": true, "ForgetEngineConnection": true,
	"UseLocalEngine": true, "OpenAPIDocs": true, "ExportInventory": true, "ImportInventoryJSON": true,
	"ExportScan": true, "ExportBackupsZip": true, "ExportDiffHTML": true,
}

var errorType = reflect.TypeOf((*error)(nil)).Elem()

func (a *App) desktopCall(ctx context.Context, in *DesktopCallInput) (any, error) {
	p := api.PrincipalFrom(ctx)
	if p != nil && p.RequireApproval {
		// desktop.call would bypass the approval workflow of the key.
		return nil, api.Errorf(403, "forbidden", "une clé soumise à approbation ne peut pas piloter le moteur depuis l'interface")
	}
	name := strings.TrimSpace(in.Method)
	if name == "" || desktopLocalOnly[name] || name[0] < 'A' || name[0] > 'Z' {
		return nil, api.Errorf(400, "invalid_method", "méthode d'interface inconnue ou non disponible à distance : %s", name)
	}
	m := reflect.ValueOf(a).MethodByName(name)
	if !m.IsValid() {
		return nil, api.Errorf(400, "invalid_method", "méthode d'interface inconnue : %s", name)
	}
	t := m.Type()
	if t.IsVariadic() || len(in.Args) > t.NumIn() {
		return nil, api.Errorf(400, "invalid_args", "%s attend %d argument(s)", name, t.NumIn())
	}
	args := make([]reflect.Value, t.NumIn())
	for i := range args {
		v := reflect.New(t.In(i))
		if i < len(in.Args) && len(in.Args[i]) > 0 && string(in.Args[i]) != "null" {
			if err := json.Unmarshal(in.Args[i], v.Interface()); err != nil {
				return nil, api.Errorf(400, "invalid_args", "argument %d de %s invalide : %v", i+1, name, err)
			}
		}
		args[i] = v.Elem()
	}
	start := time.Now()
	out := m.Call(args)
	var result any
	var err error
	for i, v := range out {
		if t.Out(i) == errorType {
			if !v.IsNil() {
				err = v.Interface().(error)
			}
			continue
		}
		result = v.Interface()
	}
	if !strings.HasPrefix(name, "Get") && !strings.HasPrefix(name, "List") && !strings.HasPrefix(name, "Is") {
		status := "success"
		if err != nil {
			status = "failure"
		}
		who := "interface"
		if p != nil {
			who = p.Name
		}
		logger.AuditAction(ctx, "desktop_call", "engine", name, fmt.Sprintf("Appel distant de l'interface (%s)", who), status, time.Since(start).Milliseconds())
	}
	if err != nil {
		return nil, errors.New(api.RedactText(err.Error()))
	}
	return result, nil
}

func (a *App) registerDesktopOps(r *api.Registry) {
	r.Add(api.Define(api.Operation{ID: "desktop.call", Method: "POST", Path: "/desktop/call", Tag: "system", Scope: "desktop:control", Risk: api.RiskExecute,
		Internal: true, Timeout: 4 * time.Hour,
		Summary:     "Piloter le moteur depuis l'interface NetTools",
		Description: "Réservé à l'interface graphique connectée à un moteur service ou headless : exécute une méthode de l'interface sur le moteur. Masqué des outils MCP."},
		a.desktopCall))
}
