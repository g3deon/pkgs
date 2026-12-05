package httpserver_test

// Types of the tests of the key of Fields for a wrong type that read a dotted Field over them.
type (
	wLeaf struct {
		Qty int `json:"qty"`
	}
	wLines struct {
		Lines []wLeaf `json:"lines"`
	}
	wByKey struct {
		ByKey map[string]wLeaf `json:"byKey"`
	}
	// wRecMap refers to itself through a map.
	wRecMap struct {
		M map[string]wRecMap `json:"m"`
		N int                `json:"n"`
	}
	ambLeaf struct {
		N int `json:"n"`
	}
	ambInner struct {
		A ambLeaf `json:"a"`
		N int     `json:"n"`
	}
	amb struct {
		M map[string]ambInner `json:"m"`
	}
)
