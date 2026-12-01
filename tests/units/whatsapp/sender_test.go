package whatsapp_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"testing"
	"unsafe"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/notify"
	"go.g3deon.com/pkgs/notify/whatsapp"
)

// validTemplate is the smallest template Validate accepts.
func validTemplate() notify.Template {
	return notify.Template{To: "+5215512345678", Name: "order_ready", Language: "es_MX"}
}

func TestSendTemplate_Request(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		give     notify.Template
		wantJSON string
	}{
		{
			name: "positional parameters",
			give: notify.Template{
				To: "+5215512345678", Name: "order_ready", Language: "es_MX",
				Body: []notify.Parameter{{Text: "Ana"}, {Text: "A-1042"}},
			},
			wantJSON: `{"messaging_product":"whatsapp","recipient_type":"individual","to":"+5215512345678","type":"template",
				"template":{"name":"order_ready","language":{"code":"es_MX"},"components":[
					{"type":"body","parameters":[{"type":"text","text":"Ana"},{"type":"text","text":"A-1042"}]}]}}`,
		},
		{
			name: "named parameters",
			give: notify.Template{
				To: "+5215512345678", Name: "order_ready", Language: "en_US",
				Body: []notify.Parameter{{Name: "customer", Text: "Ana"}, {Name: "order", Text: "A-1042"}},
			},
			wantJSON: `{"messaging_product":"whatsapp","recipient_type":"individual","to":"+5215512345678","type":"template",
				"template":{"name":"order_ready","language":{"code":"en_US"},"components":[
					{"type":"body","parameters":[
						{"type":"text","parameter_name":"customer","text":"Ana"},
						{"type":"text","parameter_name":"order","text":"A-1042"}]}]}}`,
		},
		{
			name: "authentication template: body and button 0",
			give: notify.Template{
				To: "+442071838750", Name: "sign_in_code", Language: "en",
				Body:    []notify.Parameter{{Text: "482913"}},
				Buttons: []notify.URLButton{{Index: 0, Text: "482913"}},
			},
			wantJSON: `{"messaging_product":"whatsapp","recipient_type":"individual","to":"+442071838750","type":"template",
				"template":{"name":"sign_in_code","language":{"code":"en"},"components":[
					{"type":"body","parameters":[{"type":"text","text":"482913"}]},
					{"type":"button","sub_type":"url","index":"0","parameters":[{"type":"text","text":"482913"}]}]}}`,
		},
		{
			name: "button at index 3 without a body",
			give: notify.Template{
				To: "+5215512345678", Name: "track_order", Language: "es_MX",
				Buttons: []notify.URLButton{{Index: 3, Text: "orders/A-1042"}},
			},
			wantJSON: `{"messaging_product":"whatsapp","recipient_type":"individual","to":"+5215512345678","type":"template",
				"template":{"name":"track_order","language":{"code":"es_MX"},"components":[
					{"type":"button","sub_type":"url","index":"3","parameters":[{"type":"text","text":"orders/A-1042"}]}]}}`,
		},
		{
			name: "no parameters: no components key",
			give: validTemplate(),
			wantJSON: `{"messaging_product":"whatsapp","recipient_type":"individual","to":"+5215512345678","type":"template",
				"template":{"name":"order_ready","language":{"code":"es_MX"}}}`,
		},
		{
			name: "text that JSON must escape",
			give: notify.Template{
				To: "+5215512345678", Name: "order_ready", Language: "es_MX",
				Body: []notify.Parameter{{Text: "a \"quoted\" <b>&</b>\nline\\two"}},
			},
			wantJSON: `{"messaging_product":"whatsapp","recipient_type":"individual","to":"+5215512345678","type":"template",
				"template":{"name":"order_ready","language":{"code":"es_MX"},"components":[
					{"type":"body","parameters":[{"type":"text","text":"a \"quoted\" <b>&</b>\nline\\two"}]}]}}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			g := newFakeGraph(t, nil)
			s := newSender(t, g, testConfig())

			if _, err := s.SendTemplate(context.Background(), tt.give); err != nil {
				t.Fatalf("SendTemplate: %v", err)
			}
			reqs := g.Requests()
			if len(reqs) != 1 {
				t.Fatalf("the fake saw %d requests, want 1", len(reqs))
			}
			got := reqs[0]
			if got.Method != "POST" {
				t.Errorf("method = %s, want POST", got.Method)
			}
			if want := "/v27.0/" + testPhoneNumberID + "/messages"; got.RequestURI != want {
				// Equal to the whole target: no query, so the token is not in the URL either.
				t.Errorf("request target = %q, want %q", got.RequestURI, want)
			}
			if got.Proto != "HTTP/2.0" {
				t.Errorf("protocol = %s, want HTTP/2.0, the one a real send negotiates", got.Proto)
			}
			if auth := got.Header.Values("Authorization"); len(auth) != 1 || auth[0] != "Bearer "+testToken {
				t.Errorf("Authorization = %q, want exactly the bearer token", auth)
			}
			for name, values := range got.Header {
				if name == "Authorization" {
					continue
				}
				for _, v := range values {
					if strings.Contains(v, testToken) {
						t.Errorf("header %s holds the token", name)
					}
				}
			}
			if bytes.Contains(got.Body, []byte(testToken)) {
				t.Errorf("the body holds the token: %s", got.Body)
			}
			if got.Header.Get("Content-Type") != "application/json" {
				t.Errorf("Content-Type = %q, want application/json", got.Header.Get("Content-Type"))
			}

			var gotBody, wantBody any
			if err := json.Unmarshal(got.Body, &gotBody); err != nil {
				t.Fatalf("the body is not JSON: %v: %s", err, got.Body)
			}
			if err := json.Unmarshal([]byte(tt.wantJSON), &wantBody); err != nil {
				t.Fatalf("the test's JSON is wrong: %v", err)
			}
			if !reflect.DeepEqual(gotBody, wantBody) {
				t.Errorf("body = %s\nwant   %s", got.Body, tt.wantJSON)
			}
		})
	}
}

func TestSendTemplate_Receipt(t *testing.T) {
	t.Parallel()

	g := newFakeGraph(t, answer(200, successBody))
	s := newSender(t, g, testConfig())

	got, err := s.SendTemplate(context.Background(), validTemplate())
	if err != nil {
		t.Fatalf("SendTemplate: %v", err)
	}
	if got.ID != successID {
		t.Errorf("Receipt.ID = %q, want %q", got.ID, successID)
	}
}

func TestSendTemplate_InvalidNeverSends(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		give notify.Template
	}{
		{"phone without plus", notify.Template{To: "5215512345678", Name: "n", Language: "es"}},
		{"empty name", notify.Template{To: "+5215512345678", Language: "es"}},
		{"mixed parameters", notify.Template{
			To: "+5215512345678", Name: "n", Language: "es",
			Body: []notify.Parameter{{Name: "a", Text: "x"}, {Text: "y"}},
		}},
		{"button out of range", notify.Template{
			To: "+5215512345678", Name: "n", Language: "es",
			Buttons: []notify.URLButton{{Index: 10, Text: "x"}},
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			g := newFakeGraph(t, nil)
			s := newSender(t, g, testConfig())

			_, err := s.SendTemplate(context.Background(), tt.give)
			if !fault.Is(err, notify.ErrInvalidMessage) {
				t.Errorf("err = %v, want ErrInvalidMessage", err)
			}
			if n := g.Count(); n != 0 {
				t.Errorf("the fake saw %d requests, want none", n)
			}
		})
	}
}

func TestSendTemplate_Concurrent(t *testing.T) {
	t.Parallel()

	const goroutines, sends = 16, 20
	g := newFakeGraph(t, nil)
	s := newSender(t, g, testConfig())

	var wg sync.WaitGroup
	for range goroutines {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range sends {
				receipt, err := s.SendTemplate(context.Background(), validTemplate())
				if err != nil {
					t.Errorf("SendTemplate: %v", err)
					return
				}
				if receipt.ID != successID {
					t.Errorf("Receipt.ID = %q, want %q", receipt.ID, successID)
					return
				}
			}
		}()
	}
	wg.Wait()

	if n := g.Count(); n != goroutines*sends {
		t.Errorf("the fake saw %d requests, want %d", n, goroutines*sends)
	}
}

// TestNew_BaseURLTrailingSlashes: the endpoint is built from the parsed URL, so slashes at the end of
// the base never double the one before the version.
func TestNew_BaseURLTrailingSlashes(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name, giveSuffix, wantPrefix string
	}{
		{"none", "", ""},
		{"one", "/", ""},
		{"several", "///", ""},
		{"after a path", "/proxy//", "/proxy"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			g := newFakeGraph(t, nil)
			s, err := whatsapp.New(testConfig(), whatsapp.WithBaseURL(g.URL+tt.giveSuffix), whatsapp.WithRootCAs(g.Pool))
			if err != nil {
				t.Fatalf("New: %v", err)
			}
			if _, err := s.SendTemplate(context.Background(), validTemplate()); err != nil {
				t.Fatalf("SendTemplate: %v", err)
			}
			want := tt.wantPrefix + "/v27.0/" + testPhoneNumberID + "/messages"
			if got := g.Requests()[0].RequestURI; got != want {
				t.Errorf("request target = %q, want %q", got, want)
			}
		})
	}
}

// TestSendTemplate_TransportTimersDoNotPreemptTimeout: the send's context is the only clock. A
// transport timer shorter than Config.Timeout (net/http's default has a 10s TLS handshake limit)
// would end a stalled handshake as a transport error before the Timeout the caller set. The
// settings are read by reflection because a 10s test is too slow for the suite.
func TestSendTemplate_TransportTimersDoNotPreemptTimeout(t *testing.T) {
	t.Parallel()

	s := newSender(t, newFakeGraph(t, nil), testConfig())
	field := reflect.ValueOf(s).Elem().FieldByName("client")
	client := *(**http.Client)(unsafe.Pointer(field.UnsafeAddr()))
	tr, ok := client.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("transport is %T, want *http.Transport", client.Transport)
	}
	if tr.TLSHandshakeTimeout != 0 {
		t.Errorf("TLSHandshakeTimeout = %s, want 0 so the context bounds the handshake", tr.TLSHandshakeTimeout)
	}
	if client.Timeout != 0 {
		t.Errorf("client.Timeout = %s, want 0 so the context bounds the send", client.Timeout)
	}
}
