package ct

import (
	"context"
	"net"
	"testing"
)

func TestMainDisarmsResolverTrap(t *testing.T) {
	trapArmed := false
	net.DefaultResolver.PreferGo = true
	net.DefaultResolver.Dial = func(ctx context.Context, network, address string) (net.Conn, error) {
		trapArmed = true
		return nil, nil
	}

	code := Main([]string{})

	if code != 1 {
		t.Fatalf("Main with no args = %d, want 1", code)
	}
	if net.DefaultResolver.PreferGo {
		t.Fatal("resolver PreferGo still enabled after Main")
	}
	if net.DefaultResolver.Dial != nil {
		t.Fatal("resolver trap still armed after Main")
	}
	if trapArmed {
		t.Fatal("trap fired")
	}
}

func TestMainUsageExitCodes(t *testing.T) {
	if code := Main([]string{"bogus-subcommand"}); code != 1 {
		t.Fatalf("bogus subcommand = %d, want 1", code)
	}
}
