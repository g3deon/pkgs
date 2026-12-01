package whatsapp_test

import (
	"context"
	"encoding/json"
	"reflect"
	"sync"
	"testing"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/notify"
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
			if want := "/v27.0/" + testPhoneNumberID + "/messages"; got.Path != want {
				t.Errorf("path = %q, want %q", got.Path, want)
			}
			if want := "Bearer " + testToken; got.Header.Get("Authorization") != want {
				t.Errorf("Authorization = %q, want the bearer token", got.Header.Get("Authorization"))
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
