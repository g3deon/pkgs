//go:build !goexperiment.jsonv2

package httpserver_test

// jsonV2 is whether encoding/json is json v2 (the default since Go 1.27) or json v1 (Go 1.26, or Go
// 1.27 with GOEXPERIMENT=nojsonv2). What differs between them is in the doc of Ctx.Decode.
const jsonV2 = false
