// Command fiber starts only Fiber's server; the benchmark lists the modules it compiles.
package main

import "github.com/gofiber/fiber/v3"

func main() {
	_ = fiber.New().Listen(":0")
}
