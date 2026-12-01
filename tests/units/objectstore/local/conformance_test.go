package local_test

import (
	"testing"

	"go.g3deon.com/pkgs/objectstore"
	"go.g3deon.com/pkgs/objectstore/objectstoretest"
)

// Not parallel: Run measures the heap while it streams, alone.
func TestLocal_Conformance(t *testing.T) {
	newStore := func(t *testing.T) objectstore.Store {
		t.Helper()
		s, _ := open(t)
		return s
	}
	objectstoretest.Run(t, newStore, objectstoretest.Options{
		KeyConflicts: true,
		MaxBuffered:  4 << 20,
	})
}
