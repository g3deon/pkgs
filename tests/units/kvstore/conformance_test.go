package kvstore_test

import (
	"testing"
	"time"

	"go.g3deon.com/pkgs/kvstore"
	"go.g3deon.com/pkgs/kvstore/kvstoretest"
	"go.g3deon.com/pkgs/kvstore/memory"
)

func TestConformance(t *testing.T) {
	kvstoretest.Run(t, func(t *testing.T) (kvstore.Store, func(time.Duration)) {
		clk := kvstoretest.NewClock(time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC))
		s := memory.New(memory.WithClock(clk.Now))
		t.Cleanup(func() { _ = s.Close() })
		return s, clk.Advance
	})
}
