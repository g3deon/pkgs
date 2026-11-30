package httpserver_test

import (
	"context"
	"errors"
	"testing"

	"go.g3deon.com/pkgs/httpserver"
)

func TestHealth(t *testing.T) {
	srv, buf := newServer(t, httpserver.Config{})

	res := do(t, srv, "GET", "/health", "")

	if want := `{"data":{"status":"ok"},"error":null}`; res.Status != 200 || res.Body != want {
		t.Errorf("answer = %d %q, want 200 %q", res.Status, res.Body, want)
	}
	if line := oneLine(t, buf); line["level"] != "DEBUG" || line["route"] != "/health" {
		t.Errorf("level, route = %v, %v, want DEBUG, /health", line["level"], line["route"])
	}
}

func TestReady_ChecksInOrder(t *testing.T) {
	var called []string
	check := func(name string, err error) httpserver.Option {
		return httpserver.WithReadyCheck(name, func(context.Context) error {
			called = append(called, name)
			return err
		})
	}
	srv, buf := newServer(t, httpserver.Config{},
		check("db", nil), check("broker", errors.New("x")), check("cache", nil))

	res := do(t, srv, "GET", "/ready", "")

	wantCode(t, res, 503, 10)
	if len(called) != 2 || called[0] != "db" || called[1] != "broker" {
		t.Errorf("checks called = %v, want [db broker]: the first failure stops the rest", called)
	}
	line := oneLine(t, buf)
	if line["level"] != "ERROR" {
		t.Errorf("level = %v, want ERROR", line["level"])
	}
	e := group(t, line, "error")
	if e["code"] != 90107.0 || e["check"] != "broker" {
		t.Errorf("error.code, error.check = %v, %v, want 90107, broker", e["code"], e["check"])
	}
}

func TestReady_AllPass(t *testing.T) {
	srv, _ := newServer(t, httpserver.Config{},
		httpserver.WithReadyCheck("db", func(context.Context) error { return nil }))

	res := do(t, srv, "GET", "/ready", "")

	if want := `{"data":{"status":"ok"},"error":null}`; res.Status != 200 || res.Body != want {
		t.Errorf("answer = %d %q, want 200 %q", res.Status, res.Body, want)
	}
}
