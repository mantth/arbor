package runtime

import (
	"errors"
	"testing"

	"github.com/songsong/arbor/backend/internal/domain"
)

func TestTerminalShellProbeAndResolve(t *testing.T) {
	info := ListTerminalShells()
	if info.Platform == "" {
		t.Fatal("expected platform in shell probe result")
	}
	if len(info.Shells) == 0 {
		t.Fatal("expected at least one detected terminal shell")
	}
	defaultShell, err := ResolveTerminalShell("")
	if err != nil {
		t.Fatalf("resolve default shell: %v", err)
	}
	if !defaultShell.Available || defaultShell.Path == "" {
		t.Fatalf("expected available default shell, got %+v", defaultShell)
	}
	if !defaultShell.Default || defaultShell.ID != info.DefaultID {
		t.Fatalf("expected default shell %q, got %+v", info.DefaultID, defaultShell)
	}
	if _, err := ResolveTerminalShell("missing-shell-for-test"); !errors.Is(err, ErrTerminalShellUnavailable) {
		t.Fatalf("expected ErrTerminalShellUnavailable, got %v", err)
	}
}

func TestTerminalCommandUsesSelectedShellProfile(t *testing.T) {
	m := NewTerminalManager()
	shell, err := ResolveTerminalShell("")
	if err != nil {
		t.Fatalf("resolve default shell: %v", err)
	}
	bin, args, _, _, cleanup, err := m.terminalCommand(domain.Agent{
		ID:              "shell:test",
		TeamID:          "team_test",
		Name:            "local-terminal",
		RuntimeType:     runtimeTerminalShell,
		TerminalCommand: shell.ID,
	})
	if cleanup != nil {
		defer cleanup()
	}
	if err != nil {
		t.Fatalf("resolve terminal command: %v", err)
	}
	if bin != shell.Path {
		t.Fatalf("expected shell path %q, got %q", shell.Path, bin)
	}
	if len(args) != len(shell.Args) {
		t.Fatalf("expected shell args %v, got %v", shell.Args, args)
	}
	for i := range args {
		if args[i] != shell.Args[i] {
			t.Fatalf("expected shell args %v, got %v", shell.Args, args)
		}
	}
}

func TestTerminalManagerStartsDetectedShell(t *testing.T) {
	m := NewTerminalManager()
	defer m.Close()

	shell, err := ResolveTerminalShell("")
	if err != nil {
		t.Fatalf("resolve default shell: %v", err)
	}
	status, err := m.StartShell("shell:test", "team_test", "", shell.ID, 80, 24)
	if err != nil {
		t.Fatalf("start detected shell %s: %v", shell.ID, err)
	}
	if !status.Running || status.PID <= 0 {
		t.Fatalf("expected running shell status, got %+v", status)
	}
	m.Stop("shell:test")
}
