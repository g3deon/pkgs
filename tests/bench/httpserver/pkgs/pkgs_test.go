package pkgs_test

import (
	"io"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"testing"
	"time"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/httpserver"
	"go.g3deon.com/pkgs/logger"
	"go.g3deon.com/pkgs/tests/bench/httpserver/benchkit"
)

// The benchmark's own fault, in module 398 (399 is the blind tests').
var errOrderNotFound = fault.Define(39811, fault.NotFound, "Order not found")

var candidate = benchkit.Candidate{Name: "pkgs", New: newServer}

func TestGates(t *testing.T)       { benchkit.RunGates(t, candidate) }
func BenchmarkEngine(b *testing.B) { benchkit.RunBenchmarks(b, candidate) }

type order struct {
	ID       string `json:"id"`
	Customer string `json:"customer"`
	Status   string `json:"status"`
	Total    int64  `json:"total"`
	Currency string `json:"currency"`
}

type line struct {
	SKU   string `json:"sku"`
	Label string `json:"label"`
	Qty   int    `json:"qty"`
	Price int64  `json:"price"`
}

type newOrder struct {
	Customer string `json:"customer"`
	Currency string `json:"currency"`
	Notes    string `json:"notes"`
	Lines    []line `json:"lines"`
}

type created struct {
	ID string `json:"id"`
	newOrder
}

// server is the real httpserver.Server as the benchmark sees it: Shutdown and Test are the
// package's own, Listen is Start.
type server struct{ *httpserver.Server }

// Listen starts the server on the address it was built with (loopback, a free port): the package
// takes its address from Config, so addr, which the benchmark always gives as that same one, is
// not used.
func (s server) Listen(string) (net.Addr, error) {
	if err := s.Start(); err != nil {
		return nil, err
	}
	return s.Addr(), nil
}

// newServer builds the package's server with its own logger, JSON at info into io.Discard: the
// *slog.Logger benchkit hands over is the same, and the shipped stack is what is measured.
func newServer(*slog.Logger) benchkit.Server {
	log, err := logger.New(io.Discard, logger.Config{})
	if err != nil {
		panic(err)
	}
	srv, err := httpserver.New(httpserver.Config{
		Address:      "127.0.0.1:0",
		BodyLimit:    benchkit.BodyLimit,
		ReadTimeout:  15 * time.Second,
		WriteTimeout: 30 * time.Second,
		IdleTimeout:  60 * time.Second,
	}, log)
	if err != nil {
		panic(err)
	}
	r := srv.Group("")
	r.Get("/orders/{id}", func(c *httpserver.Ctx) error {
		id := c.Param("id")
		if id == "0" {
			return fault.New(errOrderNotFound, "orderID", id)
		}
		return c.JSON(http.StatusOK, order{ID: id, Customer: "Ada Lovelace", Status: "open", Total: 125000, Currency: "USD"})
	})
	r.Get("/orders/count", func(c *httpserver.Ctx) error {
		return c.JSON(http.StatusOK, map[string]int{"count": 7})
	})
	r.Post("/orders", func(c *httpserver.Ctx) error {
		var in newOrder
		if err := c.Decode(&in); err != nil {
			return err
		}
		return c.JSON(http.StatusCreated, created{ID: "1001", newOrder: in})
	})
	r.Get("/echo/{v}", func(c *httpserver.Ctx) error {
		return c.JSON(http.StatusOK, c.Param("v"))
	})
	r.Get("/keep/{v}", func(c *httpserver.Ctx) error {
		benchkit.Keep(c.Param("v"), c.Query("q"), c.Header("X-K"))
		return c.JSON(http.StatusOK, "kept")
	})
	r.Get("/panic", func(*httpserver.Ctx) error { panic("boom") })
	r.Get("/slow", func(c *httpserver.Ctx) error {
		ms := 5000
		if v, err := strconv.Atoi(c.Query("ms")); err == nil {
			ms = v
		}
		timer := time.NewTimer(time.Duration(ms) * time.Millisecond)
		defer timer.Stop()
		select {
		case <-timer.C:
			return c.JSON(http.StatusOK, "done")
		case <-c.Context().Done():
			benchkit.SlowEnded()
			return c.JSON(http.StatusOK, "canceled")
		}
	})
	return server{srv}
}
