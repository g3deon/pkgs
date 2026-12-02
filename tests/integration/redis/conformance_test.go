//go:build integration

package redis_test

import (
	"testing"
	"time"

	"go.g3deon.com/pkgs/kvstore"
	"go.g3deon.com/pkgs/kvstore/kvstoretest"
)

func TestConformance(t *testing.T) {
	for _, srv := range servers() {
		t.Run(srv.name, func(t *testing.T) {
			skipUnset(t, srv)
			kvstoretest.Run(t, func(t *testing.T) (kvstore.Store, func(time.Duration)) {
				return open(t, srv.url), time.Sleep
			})
		})
	}
}
