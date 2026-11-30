package httpserver_test

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/httpserver"
	"go.g3deon.com/pkgs/logger"
)

type newOrder struct {
	Item string `json:"item"`
	Qty  int    `json:"qty"`
}

// caller is the project's principal.
type caller struct{}

func (caller) Can(string) bool { return true }

func Example() {
	log, err := logger.New(io.Discard, logger.Config{})
	if err != nil {
		panic(err)
	}
	srv, err := httpserver.New(httpserver.Config{Address: ":8080"}, log,
		httpserver.WithAuthenticator(func(c *httpserver.Ctx) (httpserver.Principal, error) {
			if c.Header("Authorization") == "Bearer secret" {
				return caller{}, nil
			}
			return nil, nil // anonymous: a guard decides whether that is allowed
		}))
	if err != nil {
		panic(err)
	}
	api := srv.Group("/api/v1", httpserver.Authenticated())
	api.Post("/orders", func(c *httpserver.Ctx) error {
		var in newOrder
		if err := c.Decode(&in); err != nil {
			return err
		}
		return c.JSON(201, in)
	})

	// A program calls srv.Run(ctx); a test drives the same chain in memory.
	for _, token := range []string{"", "Bearer secret"} {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/orders", strings.NewReader(`{"item":"tea","qty":2}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", token)
		res, err := srv.Test(req)
		if err != nil {
			panic(err)
		}
		body, _ := io.ReadAll(res.Body)
		res.Body.Close()
		fmt.Println(res.StatusCode, string(body))
	}
	// Output:
	// 401 {"data":null,"error":{"code":90104,"message":"Authentication required"}}
	// 201 {"data":{"item":"tea","qty":2},"error":null}
}

// A fault of the caller's own making is answered with its code and message; anything else leaves
// only its kind's number and message, so what went wrong inside never reaches a client.
func Example_error() {
	log, err := logger.New(io.Discard, logger.Config{})
	if err != nil {
		panic(err)
	}
	srv, err := httpserver.New(httpserver.Config{}, log)
	if err != nil {
		panic(err)
	}
	routes := srv.Group("")
	routes.Get("/orders/{id}", func(c *httpserver.Ctx) error {
		return fault.New(errOrderNotFound, "id", c.Param("id"))
	})
	routes.Get("/report", func(c *httpserver.Ctx) error {
		return fault.New(errUpstream, "host", "db.internal")
	})

	for _, target := range []string{"/orders/7", "/report"} {
		res, err := srv.Test(httptest.NewRequest(http.MethodGet, target, nil))
		if err != nil {
			panic(err)
		}
		body, _ := io.ReadAll(res.Body)
		res.Body.Close()
		fmt.Println(res.StatusCode, string(body))
	}
	// Output:
	// 404 {"data":null,"error":{"code":30101,"message":"Order not found"}}
	// 503 {"data":null,"error":{"code":10,"message":"Unavailable"}}
}

type patchAddress struct {
	City string `json:"city"`
	Zip  string `json:"zip"`
}

// patchOrder nests Ship as a value, so it is always there, and Bill as a pointer, which is where the
// nil-parent rule bites.
type patchOrder struct {
	Ship patchAddress  `json:"ship"`
	Bill *patchAddress `json:"bill"`
}

// A mask that names a path under a pointer the body did not send covers it and leaves the pointer
// nil: the client asked to set it and gave no parent, which AIP-134 reads as "clear". A handler
// reading under a pointer checks for nil first; a value struct needs no check.
func Example_updateMask() {
	log, err := logger.New(io.Discard, logger.Config{})
	if err != nil {
		panic(err)
	}
	srv, err := httpserver.New(httpserver.Config{}, log)
	if err != nil {
		panic(err)
	}
	srv.Group("").Patch("/orders/{id}", func(c *httpserver.Ctx) error {
		var in patchOrder
		if err := c.Decode(&in); err != nil {
			return err
		}
		mask, err := c.UpdateMask(&in)
		if err != nil {
			return err
		}
		return c.JSON(200, map[string]any{
			"kept":           in,
			"coversBillCity": mask.Covers("bill.city"),
		})
	})

	body := `{"ship":{"city":"Lima","zip":"15001"}}`
	req := httptest.NewRequest(http.MethodPatch, "/orders/7?updateMask=ship.city,bill.city", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	res, err := srv.Test(req)
	if err != nil {
		panic(err)
	}
	out, _ := io.ReadAll(res.Body)
	res.Body.Close()
	fmt.Println(res.StatusCode, string(out))
	// Output:
	// 200 {"data":{"coversBillCity":true,"kept":{"ship":{"city":"Lima","zip":""},"bill":null}},"error":null}
}
