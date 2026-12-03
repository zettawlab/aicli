package tui

import "testing"

func TestMaskKey(t *testing.T) {
	got := maskKey("ztw_3f8a2c9d1e5b7f0a4c6e8d2b9f1a3c5e")
	if got != "ztw_••••••••••••••••3c5e" {
		t.Fatalf("maskKey = %q", got)
	}
	if maskKey("short") != "•••••" {
		t.Fatal("short keys must be fully masked")
	}
}
