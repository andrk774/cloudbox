package antivirus

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"
)

func TestPolicyScope(t *testing.T) {
	t.Setenv("MANGO_ANTIVIRUS_SCOPE", "")
	t.Setenv("MANGO_ANTIVIRUS_MODE", "required")
	addr, input := daemon(t, "stream: OK\x00", false)
	t.Setenv("MANGO_ANTIVIRUS_ADDR", "mango-antivirus:3310")
	t.Setenv("MANGO_ANTIVIRUS_TARGETS", addr)
	dir := t.TempDir()
	local := NewPolicy(dir, false)
	ctx := context.Background()
	good := Selection{addr, 60}
	if err := local.Apply(ctx, good, true); err != nil {
		t.Fatal(err)
	}
	if string(<-input) != "ClamAV connection test" {
		t.Fatal("unexpected probe")
	}
	client, err := NewPolicy(dir, false).Client()
	if err != nil || client.Address != addr || client.Timeout != 60*time.Second {
		t.Fatalf("saved profile: %+v %v", client, err)
	}
	shared := NewPolicy(dir, true)
	if !errors.Is(shared.Apply(ctx, good, true), ErrShared) || shared.Info().Targets != nil {
		t.Fatal("shared profile must be locked")
	}
	if c, err := shared.Client(); err != nil || c.Address != "mango-antivirus:3310" {
		t.Fatal("standalone override leaked")
	}
	if !errors.Is(local.Apply(ctx, Selection{"invalid:3310", 30}, false), ErrSettings) || !errors.Is(local.Apply(ctx, Selection{addr, 0}, true), ErrSettings) {
		t.Fatal("invalid settings accepted")
	}
	failed, _ := daemon(t, "stream: invalid\x00", false)
	t.Setenv("MANGO_ANTIVIRUS_TARGETS", failed+","+addr)
	if !errors.Is(NewPolicy(dir, false).Apply(ctx, Selection{failed, 45}, true), ErrUnavailable) || local.Info().Selection != good {
		t.Fatal("failed save replaced active profile")
	}
	t.Setenv("MANGO_ANTIVIRUS_TARGETS", "")
	if _, err := NewPolicy(dir, false).Client(); !errors.Is(err, ErrUnavailable) {
		t.Fatal("removed target must block uploads")
	}
	if err := os.WriteFile(local.path, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if !local.Info().Invalid {
		t.Fatal("corrupt profile")
	}
	t.Setenv("MANGO_ANTIVIRUS_SCOPE", "shared")
	if !NewPolicy(dir, false).Shared {
		t.Fatal("shared operator override not applied")
	}
}

func TestSharedSettingsRemainPrivateAndReportInvalidConfig(t *testing.T) {
	t.Setenv("MANGO_ANTIVIRUS_MODE", "required")
	t.Setenv("MANGO_ANTIVIRUS_ADDR", "shared.invalid:3310")
	t.Setenv("MANGO_ANTIVIRUS_TARGETS", "local.invalid:3310")
	t.Setenv("MANGO_ANTIVIRUS_SCOPE", "  SHARED ")
	p := NewPolicy(t.TempDir(), false)
	if in := p.Info(); !in.Shared || in.Invalid || in.Target != "" || len(in.Targets) != 0 {
		t.Errorf("expected hidden shared policy, got %+v", in)
	}
	t.Setenv("MANGO_ANTIVIRUS_ADDR", "missing-port.invalid")
	p = NewPolicy(t.TempDir(), true)
	if in := p.Info(); !in.Invalid || in.Target != "" || len(in.Targets) != 0 {
		t.Errorf("shared health does not match client, got %+v", in)
	}
	if _, err := p.Client(); !errors.Is(err, ErrUnavailable) {
		t.Errorf("invalid target accepted: %v", err)
	}
}

func TestRejectedProbeDoesNotPersist(t *testing.T) {
	t.Setenv("MANGO_ANTIVIRUS_MODE", "required")
	t.Setenv("MANGO_ANTIVIRUS_SCOPE", "")
	t.Setenv("MANGO_ANTIVIRUS_ADDR", "127.0.0.1:3310")
	addr, _ := daemon(t, "stream: OK\x00unexpected", false)
	t.Setenv("MANGO_ANTIVIRUS_TARGETS", addr)
	p := NewPolicy(t.TempDir(), false)
	err := p.Apply(context.Background(), Selection{addr, 60}, true)
	if !errors.Is(err, ErrUnavailable) || p.Info().Target != "127.0.0.1:3310" {
		t.Fatalf("invalid probe replaced previous settings: %v", err)
	}
}
