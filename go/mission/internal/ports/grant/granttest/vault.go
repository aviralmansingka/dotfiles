package granttest

import (
	"context"
	"testing"

	"mission.local/prototype/internal/ports/grant"
)

func RunVault(t *testing.T, v grant.Vault) {
	t.Helper()
	ctx := context.Background()
	sealed, version, err := v.Credential(ctx, "linear")
	if err != nil || sealed != "" || version != 0 {
		t.Fatalf("empty vault = %q %d %v", sealed, version, err)
	}
	if ok, err := v.SwapCredential(ctx, "linear", "one", 0); !ok || err != nil {
		t.Fatalf("first save = %v %v", ok, err)
	}
	if ok, err := v.SwapCredential(ctx, "linear", "racer", 0); ok || err != nil {
		t.Fatalf("a second first save = %v %v", ok, err)
	}
	sealed, version, err = v.Credential(ctx, "linear")
	if err != nil || sealed != "one" || version != 1 {
		t.Fatalf("after save = %q %d %v", sealed, version, err)
	}
	if ok, err := v.SwapCredential(ctx, "linear", "two", 1); !ok || err != nil {
		t.Fatalf("swap = %v %v", ok, err)
	}
	if ok, err := v.SwapCredential(ctx, "linear", "stale", 1); ok || err != nil {
		t.Fatalf("stale swap = %v %v", ok, err)
	}
	sealed, version, err = v.Credential(ctx, "linear")
	if err != nil || sealed != "two" || version != 2 {
		t.Fatalf("after swap = %q %d %v", sealed, version, err)
	}
	if other, _, _ := v.Credential(ctx, "github"); other != "" {
		t.Fatalf("names leak into each other: %q", other)
	}
	if _, err := v.SwapCredential(ctx, "", "x", 0); err == nil {
		t.Fatal("saved a nameless credential")
	}
}
