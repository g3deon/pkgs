package objectstore_test

import (
	"testing"

	"go.g3deon.com/pkgs/objectstore"
	"go.g3deon.com/pkgs/objectstore/memory"
	"go.g3deon.com/pkgs/objectstore/objectstoretest"
)

// Not parallel: Run measures the heap while it streams, alone.
func TestMemory_Conformance(t *testing.T) {
	objectstoretest.Run(t, func(*testing.T) objectstore.Store { return memory.New() }, objectstoretest.Options{
		KeyConflicts: true,
		BuffersPuts:  true,
	})
}
