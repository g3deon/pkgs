// Package fieldmask names the fields of a struct by dot-separated paths, as in
// "name,ship.city". A path is made of the fields' JSON names, the names a client sees, never the
// Go names.
//
// A PATCH request lists the fields it changes in a mask: the fields the mask names take the body's
// value, or clear when the body leaves them out, and every other field is left alone. A mask is
// parsed from the query once, then asked what it covers.
//
//	mask, err := fieldmask.Parse("name,ship.city")
//	if err != nil {
//		return err // a fault with the malformed paths as Fields
//	}
//	mask.Covers("ship.city") // true
//	mask.Covers("ship.zip")  // false
package fieldmask
