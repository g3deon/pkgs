// Command nethttp starts only net/http's server; the benchmark lists the modules it compiles.
package main

import "net/http"

func main() {
	_ = (&http.Server{Handler: http.NewServeMux()}).ListenAndServe()
}
