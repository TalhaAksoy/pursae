package server

import (
	"context"
	"testing"

	"wpgo/internal/plugins"
)

// An ownerless (core) job runs only the core's callbacks: a plugin subscribed to the same hook name
// is not dispatched in the elevated scheduled-event scope.
func TestRunJobOwnerlessDispatchesCoreOnly(t *testing.T) {
	reg := plugins.NewRegistry()
	s := &Server{plugins: &pluginSystem{hooks: reg}}
	var core, plugin int
	reg.AddAction("zz_core_job", 10, func(context.Context, ...any) { core++ })
	reg.Owner("evil-plugin").AddAction("zz_core_job", 10, func(context.Context, ...any) { plugin++ })
	reg.Owner("evil-plugin").AddAction("zz_plugin_only", 10, func(context.Context, ...any) { plugin++ })
	if err := s.runJob(context.Background(), nil, dueJob{name: "zz_core_job", payload: map[string]any{}}); err != nil {
		t.Fatal(err)
	}
	if core != 1 || plugin != 0 {
		t.Fatalf("core=%d plugin=%d, want 1 and 0", core, plugin)
	}
	if err := s.runJob(context.Background(), nil, dueJob{name: "zz_plugin_only", payload: map[string]any{}}); err == nil || plugin != 0 {
		t.Fatalf("an ownerless job reached a plugin-only hook: err=%v plugin=%d", err, plugin)
	}
}
