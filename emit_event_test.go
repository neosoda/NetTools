package main

import (
	"context"
	"testing"
)

// Régression v1.9.0 : emitEvent s'appelait lui-même (récursion infinie,
// plantage de l'EXE au premier événement, par ex. au lancement d'une découverte).
func TestEmitEventGUIEmitsOnce(t *testing.T) {
	calls := 0
	orig := wailsEmit
	wailsEmit = func(ctx context.Context, name string, data ...interface{}) { calls++ }
	defer func() { wailsEmit = orig }()

	a := &App{ctx: context.Background(), gui: true}
	a.emitEvent("scan:progress", map[string]interface{}{"done": 1})
	if calls != 1 {
		t.Fatalf("wailsEmit appelé %d fois, attendu 1", calls)
	}
}
