// Blind tests: written from the package's public header (go doc), docs/ERRORS.md and
// docs/CONVENTIONS.md only, never from the code. Each test asserts what the header promises;
// a failure means the code and its documented contract disagree.
package whatsapp_test

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/notify"
	"go.g3deon.com/pkgs/notify/whatsapp"
)

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

const (
	blindToken   = "EAAGblindTOKENmarker7781"
	blindPhoneID = "104201234567890"
	blindTo      = "+5215512345678"
	blindOKBody  = `{"messaging_product":"whatsapp","contacts":[{"input":"5215512345678","wa_id":"5215512345678"}],"messages":[{"id":"wamid.HBgM"}]}`
	blindWatch   = 4 * time.Second
)

// blindKeys are the pair keys a fault of module 912 may carry; a pair's value ends where the next
// one (or the cause, after ": ") begins.
var blindKeys = []string{"setting", "reason", "status", "metaCode", "fbtraceID", "stage", "field", "index", "enhanced"}

// blindPair reads one pair from a fault's text ("<code> <message> key=value ...: cause").
func blindPair(err error, key string) (string, bool) {
	text := err.Error()
	i := strings.Index(text, " "+key+"=")
	if i < 0 {
		return "", false
	}
	rest := text[i+len(key)+2:]
	end := len(rest)
	for _, k := range blindKeys {
		if j := strings.Index(rest, " "+k+"="); j >= 0 && j < end {
			end = j
		}
	}
	if j := strings.Index(rest, ": "); j >= 0 && j < end {
		end = j
	}
	return rest[:end], true
}

// blindExpect checks the outermost code, the pairs that must be there with their values, and the
// pairs that must not be there at all.
func blindExpect(t *testing.T, err error, code fault.Code, pairs map[string]string, absent ...string) {
	t.Helper()
	if err == nil {
		t.Fatalf("err = nil, want %v", code)
	}
	if got := fault.CodeOf(err); got != code {
		t.Fatalf("code = %v, want %v (err: %v)", got, code, err)
	}
	for k, want := range pairs {
		got, ok := blindPair(err, k)
		if !ok {
			t.Errorf("pair %s missing, want %q (err: %v)", k, want, err)
			continue
		}
		if got != want {
			t.Errorf("pair %s = %q, want %q (err: %v)", k, got, want, err)
		}
	}
	for _, k := range absent {
		if v, ok := blindPair(err, k); ok {
			t.Errorf("pair %s = %q present, want absent (err: %v)", k, v, err)
		}
	}
}

// blindExpectReason is blindExpect for a reason that may be one of a few closed words, where the
// header lists the words but not which one a case gives.
func blindExpectReason(t *testing.T, err error, allowed ...string) {
	t.Helper()
	got, ok := blindPair(err, "reason")
	if !ok {
		t.Fatalf("pair reason missing, want one of %q (err: %v)", allowed, err)
	}
	for _, a := range allowed {
		if got == a {
			return
		}
	}
	t.Fatalf("reason = %q, want one of %q (err: %v)", got, allowed, err)
}

// blindNoLeak checks that none of the markers appears in the error's text, its %+v, or a JSON slog
// line that logs it.
func blindNoLeak(t *testing.T, err error, markers ...string) {
	t.Helper()
	if err == nil {
		return
	}
	var buf bytes.Buffer
	slog.New(slog.NewJSONHandler(&buf, nil)).Error("send failed", "err", err)
	views := map[string]string{
		"Error()": err.Error(),
		"%+v":     fmt.Sprintf("%+v", err),
		"%#v":     fmt.Sprintf("%#v", err),
		"slog":    buf.String(),
	}
	for name, view := range views {
		for _, m := range markers {
			if m == "" {
				continue
			}
			if strings.Contains(view, m) {
				t.Errorf("%s holds %q: %s", name, m, view)
			}
		}
	}
}

type blindRequest struct {
	Method string
	Path   string
	Auth   string
	CType  string
	Body   []byte
}

// blindRecorder counts and keeps every request a fake server got.
type blindRecorder struct {
	mu   sync.Mutex
	reqs []blindRequest
}

func (r *blindRecorder) wrap(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		body, _ := io.ReadAll(req.Body)
		r.mu.Lock()
		r.reqs = append(r.reqs, blindRequest{
			Method: req.Method, Path: req.URL.Path, Auth: req.Header.Get("Authorization"),
			CType: req.Header.Get("Content-Type"), Body: body,
		})
		r.mu.Unlock()
		h(w, req)
	}
}

func (r *blindRecorder) all() []blindRequest {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]blindRequest(nil), r.reqs...)
}

func blindQuietLog() *log.Logger { return log.New(io.Discard, "", 0) }

// blindTLSServer starts an httptest TLS server whose requests are recorded, and the pool that
// trusts it.
func blindTLSServer(t *testing.T, h http.HandlerFunc) (*httptest.Server, *x509.CertPool, *blindRecorder) {
	t.Helper()
	rec := &blindRecorder{}
	srv := httptest.NewUnstartedServer(rec.wrap(h))
	srv.Config.ErrorLog = blindQuietLog()
	srv.StartTLS()
	t.Cleanup(srv.Close)
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	return srv, pool, rec
}

func blindReply(status int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}
}

func blindConfig() whatsapp.Config {
	return whatsapp.Config{Token: blindToken, PhoneNumberID: blindPhoneID}
}

func blindSender(t *testing.T, cfg whatsapp.Config, opts ...whatsapp.Option) *whatsapp.Sender {
	t.Helper()
	s, err := whatsapp.New(cfg, opts...)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return s
}

func blindSenderFor(t *testing.T, srv *httptest.Server, pool *x509.CertPool) *whatsapp.Sender {
	t.Helper()
	return blindSender(t, blindConfig(), whatsapp.WithBaseURL(srv.URL), whatsapp.WithRootCAs(pool))
}

func blindTemplate() notify.Template {
	return notify.Template{
		To:       blindTo,
		Name:     "sign_in_code",
		Language: "es_MX",
		Body:     []notify.Parameter{{Text: "482913"}},
		Buttons:  []notify.URLButton{{Index: 0, Text: "482913"}},
	}
}

// blindSend runs SendTemplate under a watchdog, so a broken promise fails instead of hanging for
// the default 15s.
func blindSend(t *testing.T, s *whatsapp.Sender, ctx context.Context, msg notify.Template) (notify.Receipt, error) {
	t.Helper()
	type result struct {
		r   notify.Receipt
		err error
	}
	done := make(chan result, 1)
	go func() {
		r, err := s.SendTemplate(ctx, msg)
		done <- result{r, err}
	}()
	select {
	case res := <-done:
		return res.r, res.err
	case <-time.After(blindWatch):
		t.Fatalf("SendTemplate did not return within %v", blindWatch)
		return notify.Receipt{}, nil
	}
}

// blindStallListener accepts connections and never answers; each accepted connection is sent on
// the channel after its first bytes (the ClientHello) were read.
func blindStallListener(t *testing.T) (string, <-chan net.Conn) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	conns := make(chan net.Conn, 16)
	var mu sync.Mutex
	var all []net.Conn
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			all = append(all, c)
			mu.Unlock()
			go func() {
				buf := make([]byte, 1)
				_ = c.SetReadDeadline(time.Now().Add(blindWatch))
				if _, err := c.Read(buf); err == nil {
					_ = c.SetReadDeadline(time.Time{})
					conns <- c
				}
			}()
		}
	}()
	t.Cleanup(func() {
		_ = l.Close()
		mu.Lock()
		defer mu.Unlock()
		for _, c := range all {
			_ = c.Close()
		}
	})
	return "https://" + l.Addr().String(), conns
}

// blindHijack answers a request with raw bytes and closes the connection.
func blindHijack(raw string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		hj, ok := w.(http.Hijacker)
		if !ok {
			panic("no hijacker")
		}
		c, bw, err := hj.Hijack()
		if err != nil {
			return
		}
		_, _ = bw.WriteString(raw)
		_ = bw.Flush()
		_ = c.Close()
	}
}

type blindCA struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
}

func blindSerial(t *testing.T) *big.Int {
	t.Helper()
	n, err := rand.Int(rand.Reader, big.NewInt(1<<62))
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func blindNewCA(t *testing.T, cn string) blindCA {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          blindSerial(t),
		Subject:               pkix.Name{CommonName: cn, Organization: []string{cn}},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return blindCA{cert: cert, key: key}
}

func blindLeaf(t *testing.T, ca blindCA, cn string, dns []string, ips []net.IP, notBefore, notAfter time.Time) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: blindSerial(t),
		Subject:      pkix.Name{CommonName: cn},
		DNSNames:     dns,
		IPAddresses:  ips,
		NotBefore:    notBefore,
		NotAfter:     notAfter,
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, ca.cert, &key.PublicKey, ca.key)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der, ca.cert.Raw}, PrivateKey: key}
}

func blindServerWithCert(t *testing.T, cert tls.Certificate, rec *blindRecorder) *httptest.Server {
	t.Helper()
	srv := httptest.NewUnstartedServer(rec.wrap(blindReply(200, blindOKBody)))
	srv.Config.ErrorLog = blindQuietLog()
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{cert}}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	return srv
}

// blindDecode decodes a request body into a generic JSON value.
func blindDecode(t *testing.T, body []byte) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(body, &m); err != nil {
		t.Fatalf("request body is not JSON: %v: %s", err, body)
	}
	return m
}

func blindComponents(t *testing.T, m map[string]any) []map[string]any {
	t.Helper()
	tpl, ok := m["template"].(map[string]any)
	if !ok {
		t.Fatalf("no template object in %v", m)
	}
	raw, _ := tpl["components"].([]any)
	var out []map[string]any
	for _, c := range raw {
		if cm, ok := c.(map[string]any); ok {
			out = append(out, cm)
		}
	}
	return out
}

func blindParams(c map[string]any) []map[string]any {
	raw, _ := c["parameters"].([]any)
	var out []map[string]any
	for _, p := range raw {
		if pm, ok := p.(map[string]any); ok {
			out = append(out, pm)
		}
	}
	return out
}

// ---------------------------------------------------------------------------
// New and the request it builds
// ---------------------------------------------------------------------------

// "one POST to {base}/{version}/{phoneNumberID}/messages with a bearer token and a JSON body"
// "New fills the defaults (APIVersion v27.0, Timeout 15s), validates the settings and builds the
// client. It makes no request."
// "A nil error from SendTemplate means Meta accepted the message and the Receipt carries its ID"
func TestBlindNewDefaultsAndRequestShape(t *testing.T) {
	srv, pool, rec := blindTLSServer(t, blindReply(200, blindOKBody))
	s := blindSenderFor(t, srv, pool)
	if n := len(rec.all()); n != 0 {
		t.Fatalf("New made %d requests, want none", n)
	}

	receipt, err := blindSend(t, s, context.Background(), blindTemplate())
	if err != nil {
		t.Fatalf("SendTemplate: %v", err)
	}
	if receipt.ID != "wamid.HBgM" {
		t.Errorf("Receipt.ID = %q, want wamid.HBgM", receipt.ID)
	}

	reqs := rec.all()
	if len(reqs) != 1 {
		t.Fatalf("requests = %d, want 1", len(reqs))
	}
	r := reqs[0]
	if r.Method != http.MethodPost {
		t.Errorf("method = %s, want POST", r.Method)
	}
	if want := "/v27.0/" + blindPhoneID + "/messages"; r.Path != want {
		t.Errorf("path = %q, want %q", r.Path, want)
	}
	if want := "Bearer " + blindToken; r.Auth != want {
		t.Errorf("Authorization = %q, want %q", r.Auth, want)
	}
	if !strings.HasPrefix(r.CType, "application/json") {
		t.Errorf("Content-Type = %q, want application/json", r.CType)
	}

	m := blindDecode(t, r.Body)
	if m["messaging_product"] != "whatsapp" {
		t.Errorf("messaging_product = %v, want whatsapp", m["messaging_product"])
	}
	if m["type"] != "template" {
		t.Errorf("type = %v, want template", m["type"])
	}
	if to, _ := m["to"].(string); strings.TrimPrefix(to, "+") != strings.TrimPrefix(blindTo, "+") {
		t.Errorf("to = %v, want %s", m["to"], blindTo)
	}
	tpl, _ := m["template"].(map[string]any)
	if tpl["name"] != "sign_in_code" {
		t.Errorf("template.name = %v, want sign_in_code", tpl["name"])
	}
	if lang, _ := tpl["language"].(map[string]any); lang["code"] != "es_MX" {
		t.Errorf("template.language = %v, want code es_MX", tpl["language"])
	}

	var body, button map[string]any
	for _, c := range blindComponents(t, m) {
		switch c["type"] {
		case "body":
			body = c
		case "button":
			button = c
		}
	}
	if body == nil {
		t.Fatalf("no body component in %s", r.Body)
	}
	if ps := blindParams(body); len(ps) != 1 || ps[0]["text"] != "482913" || ps[0]["type"] != "text" {
		t.Errorf("body parameters = %v, want one text 482913", ps)
	}
	if button == nil {
		t.Fatalf("no button component in %s", r.Body)
	}
	if button["sub_type"] != "url" || fmt.Sprint(button["index"]) != "0" {
		t.Errorf("button = %v, want sub_type url, index 0", button)
	}
	if ps := blindParams(button); len(ps) != 1 || ps[0]["text"] != "482913" {
		t.Errorf("button parameters = %v, want one text 482913", ps)
	}
}

// "APIVersion (WHATSAPP_API_VERSION): the Graph API version ... a program may pin another one with
// APIVersion." "{base}/{version}/{phoneNumberID}/messages"
func TestBlindNewUsesConfiguredVersionAndBase(t *testing.T) {
	srv, pool, rec := blindTLSServer(t, blindReply(200, blindOKBody))
	cfg := blindConfig()
	cfg.APIVersion = "v23.0"
	s := blindSender(t, cfg, whatsapp.WithBaseURL(srv.URL+"/graph"), whatsapp.WithRootCAs(pool))
	if _, err := blindSend(t, s, context.Background(), blindTemplate()); err != nil {
		t.Fatalf("SendTemplate: %v", err)
	}
	reqs := rec.all()
	if len(reqs) != 1 {
		t.Fatalf("requests = %d, want 1", len(reqs))
	}
	if want := "/graph/v23.0/" + blindPhoneID + "/messages"; reqs[0].Path != want {
		t.Errorf("path = %q, want %q", reqs[0].Path, want)
	}
}

// "Body's text parameters, positional ({{1}}) or named, and the dynamic part of URL buttons"
func TestBlindSendTemplateParameters(t *testing.T) {
	cases := []struct {
		name  string
		body  []notify.Parameter
		named bool
	}{
		{"positional in order", []notify.Parameter{{Text: "uno"}, {Text: "dos"}, {Text: "tres"}}, false},
		{"named", []notify.Parameter{{Name: "first_name", Text: "Ana"}, {Name: "code", Text: "4829"}}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv, pool, rec := blindTLSServer(t, blindReply(200, blindOKBody))
			s := blindSenderFor(t, srv, pool)
			msg := blindTemplate()
			msg.Body = tc.body
			msg.Buttons = []notify.URLButton{{Index: 0, Text: "a1"}, {Index: 1, Text: "b2"}}
			if _, err := blindSend(t, s, context.Background(), msg); err != nil {
				t.Fatalf("SendTemplate: %v", err)
			}
			reqs := rec.all()
			if len(reqs) != 1 {
				t.Fatalf("requests = %d, want 1", len(reqs))
			}
			m := blindDecode(t, reqs[0].Body)
			var gotBody []map[string]any
			buttons := map[string]string{}
			for _, c := range blindComponents(t, m) {
				switch c["type"] {
				case "body":
					gotBody = blindParams(c)
				case "button":
					ps := blindParams(c)
					if len(ps) == 1 {
						buttons[fmt.Sprint(c["index"])], _ = ps[0]["text"].(string)
					}
				}
			}
			if len(gotBody) != len(tc.body) {
				t.Fatalf("body parameters = %v, want %d", gotBody, len(tc.body))
			}
			for i, p := range tc.body {
				if gotBody[i]["text"] != p.Text {
					t.Errorf("body[%d].text = %v, want %q", i, gotBody[i]["text"], p.Text)
				}
				if tc.named && gotBody[i]["parameter_name"] != p.Name {
					t.Errorf("body[%d].parameter_name = %v, want %q", i, gotBody[i]["parameter_name"], p.Name)
				}
			}
			if buttons["0"] != "a1" || buttons["1"] != "b2" {
				t.Errorf("url buttons = %v, want 0:a1 1:b2", buttons)
			}
		})
	}
}

// "New refuses a setting that cannot work with ErrInvalidConfig, whose "setting" pair is Token,
// PhoneNumberID, APIVersion, Timeout or BaseURL ... and whose "reason" pair is one of: ...
// The value is never in the fault."
// "WithBaseURL replaces https://graph.facebook.com, for tests. http:// is accepted only for a
// loopback host."
func TestBlindNewRefusesSettings(t *testing.T) {
	const marker = "MARKERcfg"
	cases := []struct {
		name    string
		mutate  func(*whatsapp.Config)
		base    string
		setting string
		reasons []string
		leak    string
	}{
		{"token empty", func(c *whatsapp.Config) { c.Token = "" }, "", "Token", []string{"required"}, ""},
		{"token space", func(c *whatsapp.Config) { c.Token = marker + " tok" }, "", "Token", []string{"not visible ASCII"}, marker},
		{"token non ASCII", func(c *whatsapp.Config) { c.Token = marker + "ñ" }, "", "Token", []string{"not visible ASCII"}, marker},
		{"token newline", func(c *whatsapp.Config) { c.Token = marker + "\nX" }, "", "Token", []string{"not visible ASCII"}, marker},
		{"token NUL", func(c *whatsapp.Config) { c.Token = marker + "\x00" }, "", "Token", []string{"not visible ASCII"}, marker},
		// Empty: the header lists both "required" and "not 1 to 32 digits"; either fits.
		{"phone empty", func(c *whatsapp.Config) { c.PhoneNumberID = "" }, "", "PhoneNumberID", []string{"required", "not 1 to 32 digits"}, ""},
		{"phone letters", func(c *whatsapp.Config) { c.PhoneNumberID = "1042" + marker }, "", "PhoneNumberID", []string{"not 1 to 32 digits"}, marker},
		{"phone plus", func(c *whatsapp.Config) { c.PhoneNumberID = "+104201234567890" }, "", "PhoneNumberID", []string{"not 1 to 32 digits"}, "+104201234567890"},
		{"phone 33 digits", func(c *whatsapp.Config) { c.PhoneNumberID = strings.Repeat("7", 33) }, "", "PhoneNumberID", []string{"not 1 to 32 digits"}, strings.Repeat("7", 33)},
		{"phone path", func(c *whatsapp.Config) { c.PhoneNumberID = "123/../456" }, "", "PhoneNumberID", []string{"not 1 to 32 digits"}, "123/../456"},
		{"version no v", func(c *whatsapp.Config) { c.APIVersion = "27.0" }, "", "APIVersion", []string{"not a version"}, ""},
		{"version word", func(c *whatsapp.Config) { c.APIVersion = marker }, "", "APIVersion", []string{"not a version"}, marker},
		{"version path", func(c *whatsapp.Config) { c.APIVersion = "v27.0/../x" }, "", "APIVersion", []string{"not a version"}, "v27.0/../x"},
		{"timeout negative", func(c *whatsapp.Config) { c.Timeout = -time.Second }, "", "Timeout", []string{"negative"}, ""},
		{"base not a URL", nil, "https://[::1" + marker, "BaseURL", []string{"not a URL"}, marker},
		{"base ftp", nil, "ftp://" + marker + ".example", "BaseURL", []string{"scheme must be https"}, marker},
		{"base no host", nil, "https://", "BaseURL", []string{"no host"}, ""},
		{"base credentials", nil, "https://user:" + marker + "@graph.example", "BaseURL", []string{"credentials"}, marker},
		{"base query", nil, "https://graph.example/?k=" + marker, "BaseURL", []string{"query or fragment"}, marker},
		{"base fragment", nil, "https://graph.example/#" + marker, "BaseURL", []string{"query or fragment"}, marker},
		// http to a host that is not loopback: "needs https" reads as this case; "scheme must be
		// https" would fit too.
		{"base http not loopback", nil, "http://" + marker + ".example", "BaseURL", []string{"needs https", "scheme must be https"}, marker},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := blindConfig()
			if tc.mutate != nil {
				tc.mutate(&cfg)
			}
			var opts []whatsapp.Option
			if tc.base != "" {
				opts = append(opts, whatsapp.WithBaseURL(tc.base))
			}
			s, err := whatsapp.New(cfg, opts...)
			if err == nil {
				t.Fatalf("New = %v, nil; want ErrInvalidConfig", s)
			}
			blindExpect(t, err, notify.ErrInvalidConfig, map[string]string{"setting": tc.setting})
			blindExpectReason(t, err, tc.reasons...)
			if fault.CodeOf(err).Kind() != fault.InvalidArgument {
				t.Errorf("kind = %v, want InvalidArgument", fault.CodeOf(err).Kind())
			}
			blindNoLeak(t, err, tc.leak, blindToken)
		})
	}
}

// "PhoneNumberID ... 1 to 32 digits." "New applies the same defaults to a literal Config"
// "http:// is accepted only for a loopback host."
func TestBlindNewAcceptsLimitsAndDefaults(t *testing.T) {
	for _, id := range []string{"1", strings.Repeat("9", 32)} {
		cfg := blindConfig()
		cfg.PhoneNumberID = id
		if _, err := whatsapp.New(cfg); err != nil {
			t.Errorf("New with PhoneNumberID of %d digits: %v", len(id), err)
		}
	}
	cfg := blindConfig()
	cfg.Timeout = 0
	cfg.APIVersion = ""
	s, err := whatsapp.New(cfg)
	if err != nil {
		t.Fatalf("New with zero Timeout and empty APIVersion: %v", err)
	}
	text := fmt.Sprintf("%v", s)
	if !strings.Contains(text, "15s") {
		t.Errorf("Sender %%v = %q, want the default timeout 15s", text)
	}
	if !strings.Contains(text, "v27.0") {
		t.Errorf("Sender %%v = %q, want the default version v27.0", text)
	}

	// A plain-http fake on a loopback address works end to end.
	rec := &blindRecorder{}
	plain := httptest.NewUnstartedServer(rec.wrap(blindReply(200, blindOKBody)))
	plain.Config.ErrorLog = blindQuietLog()
	plain.Start()
	t.Cleanup(plain.Close)
	hs := blindSender(t, blindConfig(), whatsapp.WithBaseURL(plain.URL))
	r, err := blindSend(t, hs, context.Background(), blindTemplate())
	if err != nil {
		t.Fatalf("SendTemplate over loopback http: %v", err)
	}
	if r.ID != "wamid.HBgM" || len(rec.all()) != 1 {
		t.Errorf("receipt %q, requests %d; want wamid.HBgM and 1", r.ID, len(rec.all()))
	}
}

// ---------------------------------------------------------------------------
// Redaction
// ---------------------------------------------------------------------------

var blindVerbs = []string{"%v", "%+v", "%#v", "%s", "%q", "%x", "%X", "%d", "%10s", "%-20v", "%t", "%e"}

// blindTokenForms are the token and its hex forms, which %x and %X would print.
func blindTokenForms(token string) []string {
	h := hex.EncodeToString([]byte(token))
	return []string{token, h, strings.ToUpper(h)}
}

// "Sender prints no token with any fmt verb, in any position. Config prints it as [redacted]
// with every fmt verb when it is a value, a pointer or an exported field"
// "Format prints the same text for every verb it is called for, with the token as [redacted]
// when it is set"
func TestBlindConfigFormatRedacts(t *testing.T) {
	cfg := blindConfig()
	cfg.APIVersion = "v27.0"
	cfg.Timeout = 15 * time.Second
	type exported struct{ WhatsApp whatsapp.Config }
	type exportedPtr struct{ WhatsApp *whatsapp.Config }
	positions := map[string]any{
		"value":            cfg,
		"pointer":          &cfg,
		"exported field":   exported{cfg},
		"exported pointer": exportedPtr{&cfg},
		"slice":            []whatsapp.Config{cfg},
		"map":              map[string]whatsapp.Config{"wa": cfg},
	}
	for name, v := range positions {
		for _, verb := range blindVerbs {
			out := fmt.Sprintf(verb, v)
			for _, form := range blindTokenForms(blindToken) {
				if strings.Contains(out, form) {
					t.Errorf("%s with %s prints the token: %s", name, verb, out)
				}
			}
			if !strings.Contains(out, "[redacted]") {
				t.Errorf("%s with %s = %q, want the token as [redacted]", name, verb, out)
			}
		}
	}

	first := fmt.Sprintf("%v", cfg)
	for _, verb := range []string{"%+v", "%#v", "%s", "%q", "%x", "%d"} {
		if got := fmt.Sprintf(verb, cfg); got != first {
			t.Errorf("Config %s = %q, want the same text as %%v (%q)", verb, got, first)
		}
		if got := fmt.Sprintf(verb, &cfg); got != first {
			t.Errorf("*Config %s = %q, want the same text as %%v (%q)", verb, got, first)
		}
	}

	empty := cfg
	empty.Token = ""
	if out := fmt.Sprintf("%v", empty); strings.Contains(out, "[redacted]") {
		t.Errorf("Config without a token = %q, want no [redacted]", out)
	}
}

// "Config prints it as [redacted] ... and through slog and encoding/json, which cover a
// configuration struct that is logged or marshaled." "LogValue covers slog's handlers"
// "MarshalJSON writes the view LogValue gives ... The keys are the yaml tags'."
func TestBlindConfigSlogAndJSONRedact(t *testing.T) {
	cfg := blindConfig()
	type app struct {
		Name     string
		WhatsApp whatsapp.Config
	}
	type appPtr struct{ WhatsApp *whatsapp.Config }

	for _, handler := range []string{"json", "text"} {
		for name, v := range map[string]any{"value": cfg, "pointer": &cfg, "struct": app{"a", cfg}, "struct pointer": appPtr{&cfg}} {
			var buf bytes.Buffer
			var h slog.Handler = slog.NewJSONHandler(&buf, nil)
			if handler == "text" {
				h = slog.NewTextHandler(&buf, nil)
			}
			slog.New(h).Info("config", "cfg", v)
			for _, form := range blindTokenForms(blindToken) {
				if strings.Contains(buf.String(), form) {
					t.Errorf("slog %s of %s prints the token: %s", handler, name, buf.String())
				}
			}
		}
	}

	if strings.Contains(cfg.LogValue().Resolve().String(), blindToken) {
		t.Errorf("LogValue holds the token: %v", cfg.LogValue())
	}

	for name, v := range map[string]any{"value": cfg, "pointer": &cfg, "struct": app{"a", cfg}, "struct pointer": appPtr{&cfg}} {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatalf("json.Marshal %s: %v", name, err)
		}
		if strings.Contains(string(b), blindToken) {
			t.Errorf("json of %s prints the token: %s", name, b)
		}
	}

	b, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	var obj map[string]any
	if err := json.Unmarshal(b, &obj); err != nil {
		t.Fatalf("Config's JSON is not an object: %v: %s", err, b)
	}
	allowed := map[string]bool{"token": true, "phoneNumberID": true, "apiVersion": true, "timeout": true}
	for k := range obj {
		if !allowed[k] {
			t.Errorf("JSON key %q is not a yaml tag of Config (%s)", k, b)
		}
	}
	for _, k := range []string{"phoneNumberID", "apiVersion", "timeout"} {
		if _, ok := obj[k]; !ok {
			t.Errorf("JSON lacks key %q (%s)", k, b)
		}
	}
	if obj["phoneNumberID"] != blindPhoneID {
		t.Errorf("phoneNumberID = %v, want %s", obj["phoneNumberID"], blindPhoneID)
	}
}

// "Sender prints no token with any fmt verb, in any position."
// "Format prints the endpoint's parts and the timeout, with the token as [redacted], for every
// verb. It has a value receiver so the value and the pointer are both covered."
func TestBlindSenderFormatRedacts(t *testing.T) {
	s := blindSender(t, blindConfig())
	type exported struct{ S *whatsapp.Sender }
	type exportedValue struct{ S whatsapp.Sender }
	type unexported struct{ s whatsapp.Sender }
	type unexportedPtr struct{ s *whatsapp.Sender }

	direct := map[string]any{"value": *s, "pointer": s}
	for name, v := range direct {
		for _, verb := range blindVerbs {
			out := fmt.Sprintf(verb, v)
			if !strings.Contains(out, "[redacted]") {
				t.Errorf("Sender %s with %s = %q, want the token as [redacted]", name, verb, out)
			}
			if !strings.Contains(out, blindPhoneID) {
				t.Errorf("Sender %s with %s = %q, want the endpoint's phone number ID", name, verb, out)
			}
		}
	}

	positions := map[string]any{
		"value":            *s,
		"pointer":          s,
		"exported field":   exported{s},
		"exported value":   exportedValue{*s},
		"unexported value": unexported{*s},
		"unexported ptr":   unexportedPtr{s},
		"slice":            []whatsapp.Sender{*s},
		"slice of ptrs":    []*whatsapp.Sender{s},
		"map":              map[string]any{"s": *s},
	}
	verbs := append([]string{"%p"}, blindVerbs...)
	for name, v := range positions {
		for _, verb := range verbs {
			out := fmt.Sprintf(verb, v)
			for _, form := range blindTokenForms(blindToken) {
				if strings.Contains(out, form) {
					t.Errorf("Sender as %s with %s prints the token: %s", name, verb, out)
				}
			}
		}
	}
}

// ---------------------------------------------------------------------------
// Before any I/O
// ---------------------------------------------------------------------------

// "A driver validates before any I/O, so a message it would refuse is never dialed." (notify)
func TestBlindSendTemplateValidatesBeforeIO(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*notify.Template)
		field  string
		reason string
		leak   string
	}{
		{"to empty", func(m *notify.Template) { m.To = "" }, "To", "required", ""},
		{"to not E.164", func(m *notify.Template) { m.To = "MARKERto5512" }, "To", "not E.164", "MARKERto5512"},
		{"name empty", func(m *notify.Template) { m.Name = "" }, "Name", "required", ""},
		{"language empty", func(m *notify.Template) { m.Language = "" }, "Language", "required", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv, pool, rec := blindTLSServer(t, blindReply(200, blindOKBody))
			s := blindSenderFor(t, srv, pool)
			msg := blindTemplate()
			tc.mutate(&msg)
			_, err := blindSend(t, s, context.Background(), msg)
			blindExpect(t, err, notify.ErrInvalidMessage, map[string]string{"field": tc.field, "reason": tc.reason})
			if n := len(rec.all()); n != 0 {
				t.Errorf("requests = %d, want none", n)
			}
			blindNoLeak(t, err, tc.leak, blindToken)
		})
	}
}

// "A context that had ended before the call gives ErrCanceled or ErrTimeout with no stage, and
// nothing is dialed."
func TestBlindContextEndedBeforeCallDialsNothing(t *testing.T) {
	cases := []struct {
		name string
		ctx  func() context.Context
		code fault.Code
		want error
	}{
		{"canceled", func() context.Context {
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			return ctx
		}, notify.ErrCanceled, context.Canceled},
		{"deadline", func() context.Context {
			ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
			t.Cleanup(cancel)
			return ctx
		}, notify.ErrTimeout, context.DeadlineExceeded},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			l, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer l.Close()
			s := blindSender(t, blindConfig(), whatsapp.WithBaseURL("https://"+l.Addr().String()), whatsapp.WithRootCAs(x509.NewCertPool()))
			_, err = blindSend(t, s, tc.ctx(), blindTemplate())
			blindExpect(t, err, tc.code, nil, "stage")
			if !errors.Is(err, tc.want) {
				t.Errorf("err does not wrap %v: %v", tc.want, err)
			}
			_ = l.(*net.TCPListener).SetDeadline(time.Now().Add(100 * time.Millisecond))
			if c, aerr := l.Accept(); aerr == nil {
				_ = c.Close()
				t.Errorf("a connection was dialed after the context had ended")
			}
		})
	}
}

// ---------------------------------------------------------------------------
// Meta's answer
// ---------------------------------------------------------------------------

func blindMetaError(code int, trace string) string {
	return fmt.Sprintf(`{"error":{"message":"(#%d) x","type":"OAuthException","code":%d,"fbtrace_id":%q}}`, code, code, trace)
}

// "Any status other than 2xx carries the pairs status (HTTP), metaCode and fbtraceID, and no
// stage. ... a known code decides before the status does" and the list of codes.
func TestBlindMetaCodeDecides(t *testing.T) {
	cases := []struct {
		code int
		want fault.Code
	}{
		{0, notify.ErrUnauthorized}, {190, notify.ErrUnauthorized}, {3, notify.ErrUnauthorized},
		{10, notify.ErrUnauthorized}, {200, notify.ErrUnauthorized}, {250, notify.ErrUnauthorized},
		{299, notify.ErrUnauthorized}, {131005, notify.ErrUnauthorized},
		{4, notify.ErrRateLimited}, {80007, notify.ErrRateLimited}, {130429, notify.ErrRateLimited},
		{131048, notify.ErrRateLimited}, {131056, notify.ErrRateLimited},
		{2, notify.ErrUnavailable}, {133004, notify.ErrUnavailable}, {131000, notify.ErrUnavailable},
		{131016, notify.ErrUnavailable}, {131057, notify.ErrUnavailable},
		{131021, notify.ErrRecipientRefused}, {131026, notify.ErrRecipientRefused},
		{1, notify.ErrRejected}, {100, notify.ErrRejected}, {199, notify.ErrRejected},
		{300, notify.ErrRejected}, {132000, notify.ErrRejected}, {131047, notify.ErrRejected},
		{131004, notify.ErrRejected}, {131006, notify.ErrRejected}, {133005, notify.ErrRejected},
	}
	// Every status disagrees with some codes: the code still decides.
	statuses := []int{400, 401, 429, 500, 503}
	for _, tc := range cases {
		for _, status := range statuses {
			t.Run(fmt.Sprintf("code %d status %d", tc.code, status), func(t *testing.T) {
				srv, pool, rec := blindTLSServer(t, blindReply(status, blindMetaError(tc.code, "AbC-_9xyz")))
				s := blindSenderFor(t, srv, pool)
				_, err := blindSend(t, s, context.Background(), blindTemplate())
				blindExpect(t, err, tc.want, map[string]string{
					"status":    strconv.Itoa(status),
					"metaCode":  strconv.Itoa(tc.code),
					"fbtraceID": "AbC-_9xyz",
				}, "stage", "index")
				if n := len(rec.all()); n != 1 {
					t.Errorf("requests = %d, want 1 (nothing is retried)", n)
				}
			})
		}
	}
}

// "When the body has no usable code (it is not JSON, has no error.code, or is over 64 KiB), the
// HTTP status decides: 401 and 403 are ErrUnauthorized, 429 ErrRateLimited, 5xx ErrUnavailable
// and any other 4xx ErrRejected."
func TestBlindStatusDecidesWithoutUsableCode(t *testing.T) {
	big := `{"error":{"code":131021,"fbtrace_id":"Ab1","message":"` + strings.Repeat("a", 70*1024) + `"}}`
	bodies := map[string]string{
		"not JSON":      "<html>MARKERhtml</html>",
		"no error.code": `{"error":{"message":"MARKERhtml","fbtrace_id":"Ab1"}}`,
		"empty":         "",
		"over 64 KiB":   big,
	}
	statuses := []struct {
		status int
		want   fault.Code
	}{
		{401, notify.ErrUnauthorized}, {403, notify.ErrUnauthorized},
		{429, notify.ErrRateLimited},
		{500, notify.ErrUnavailable}, {502, notify.ErrUnavailable}, {503, notify.ErrUnavailable}, {599, notify.ErrUnavailable},
		{400, notify.ErrRejected}, {404, notify.ErrRejected}, {409, notify.ErrRejected}, {422, notify.ErrRejected}, {499, notify.ErrRejected},
	}
	for bname, body := range bodies {
		for _, st := range statuses {
			t.Run(fmt.Sprintf("%s %d", bname, st.status), func(t *testing.T) {
				srv, pool, rec := blindTLSServer(t, blindReply(st.status, body))
				s := blindSenderFor(t, srv, pool)
				_, err := blindSend(t, s, context.Background(), blindTemplate())
				blindExpect(t, err, st.want, map[string]string{"status": strconv.Itoa(st.status)}, "stage")
				if n := len(rec.all()); n != 1 {
					t.Errorf("requests = %d, want 1", n)
				}
				blindNoLeak(t, err, "MARKERhtml", strings.Repeat("a", 64))
			})
		}
	}
}

// "fbtraceID is kept when it is 1 to 64 bytes of [A-Za-z0-9_-], so Meta's support can find the
// request."
func TestBlindFbtraceIDKeptOnlyWhenSafe(t *testing.T) {
	cases := []struct {
		trace string
		kept  bool
	}{
		{"A", true},
		{"AbC-_09zZ", true},
		{strings.Repeat("x", 64), true},
		{strings.Repeat("y", 65), false},
		{"has space", false},
		{"dot.ted", false},
		{"MARKER<script>", false},
		{"MARKERnl\nfbtraceID=evil", false},
		{"ñandú", false},
	}
	for _, tc := range cases {
		t.Run(fmt.Sprintf("%.20q", tc.trace), func(t *testing.T) {
			srv, pool, _ := blindTLSServer(t, blindReply(400, blindMetaError(100, tc.trace)))
			s := blindSenderFor(t, srv, pool)
			_, err := blindSend(t, s, context.Background(), blindTemplate())
			if tc.kept {
				blindExpect(t, err, notify.ErrRejected, map[string]string{"fbtraceID": tc.trace, "metaCode": "100", "status": "400"})
				return
			}
			blindExpect(t, err, notify.ErrRejected, map[string]string{"metaCode": "100", "status": "400"})
			if got, ok := blindPair(err, "fbtraceID"); ok && got != "" {
				t.Errorf("fbtraceID = %q kept, want it dropped", got)
			}
			blindNoLeak(t, err, tc.trace, "MARKER", "evil")
		})
	}
}

// "a redirect is never followed (so the token never goes to another host)"
// "A 3xx is ErrProtocol with reason "redirect" and is never followed"
func TestBlindRedirectNeverFollowed(t *testing.T) {
	for _, status := range []int{300, 301, 302, 303, 304, 307, 308} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			other, _, otherRec := blindTLSServer(t, blindReply(200, blindOKBody))
			srv, pool, rec := blindTLSServer(t, func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Location", other.URL+"/v27.0/"+blindPhoneID+"/messages")
				w.WriteHeader(status)
			})
			// Trust both servers so that following the redirect would succeed if it were tried.
			pool.AddCert(other.Certificate())
			s := blindSenderFor(t, srv, pool)
			_, err := blindSend(t, s, context.Background(), blindTemplate())
			blindExpect(t, err, notify.ErrProtocol, map[string]string{"reason": "redirect", "status": strconv.Itoa(status)}, "stage")
			if n := len(rec.all()); n != 1 {
				t.Errorf("requests to Meta = %d, want 1", n)
			}
			if n := len(otherRec.all()); n != 0 {
				t.Errorf("requests to the redirect's host = %d, want 0 (token: %q)", n, otherRec.all()[0].Auth)
			}
		})
	}
}

// "a 2xx whose body is over 64 KiB, is not JSON, or has no usable messages[0].id is ErrProtocol
// with status and reason "response too large", "not JSON", "no message ID" or "bad message ID"."
// "at most 64 KiB of Meta's answer is read"
func TestBlindTwoHundredWithoutUsableBody(t *testing.T) {
	padTo := func(n int) string {
		head := `{"messages":[{"id":"wamid.PAD"}],"pad":"`
		tail := `"}`
		return head + strings.Repeat("p", n-len(head)-len(tail)) + tail
	}
	cases := []struct {
		name    string
		status  int
		body    string
		reasons []string
	}{
		{"over 64 KiB", 200, padTo(64*1024 + 1), []string{"response too large"}},
		{"far over 64 KiB", 200, padTo(1024 * 1024), []string{"response too large"}},
		{"not JSON", 200, "MARKERbody not json", []string{"not JSON"}},
		{"empty body", 200, "", []string{"not JSON", "no message ID"}},
		{"no messages", 200, `{"messaging_product":"whatsapp"}`, []string{"no message ID"}},
		{"empty messages", 200, `{"messages":[]}`, []string{"no message ID"}},
		{"message without id", 200, `{"messages":[{}]}`, []string{"no message ID"}},
		// An empty ID is unusable; the header does not say whether it is "no" or "bad".
		{"empty id", 200, `{"messages":[{"id":""}]}`, []string{"no message ID", "bad message ID"}},
		{"control characters in id", 200, `{"messages":[{"id":"wamid.MARKERid\n\u0000<x>"}]}`, []string{"bad message ID"}},
		{"201 not JSON", 201, "MARKERbody", []string{"not JSON"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv, pool, rec := blindTLSServer(t, blindReply(tc.status, tc.body))
			s := blindSenderFor(t, srv, pool)
			r, err := blindSend(t, s, context.Background(), blindTemplate())
			if err == nil {
				t.Fatalf("SendTemplate = %+v, nil; want ErrProtocol", r)
			}
			blindExpect(t, err, notify.ErrProtocol, map[string]string{"status": strconv.Itoa(tc.status)}, "stage")
			blindExpectReason(t, err, tc.reasons...)
			if n := len(rec.all()); n != 1 {
				t.Errorf("requests = %d, want 1", n)
			}
			blindNoLeak(t, err, "MARKERbody", "MARKERid", strings.Repeat("p", 64))
		})
	}

	t.Run("exactly 64 KiB is read", func(t *testing.T) {
		srv, pool, _ := blindTLSServer(t, blindReply(200, padTo(64*1024)))
		s := blindSenderFor(t, srv, pool)
		r, err := blindSend(t, s, context.Background(), blindTemplate())
		if err != nil {
			t.Fatalf("SendTemplate with a 65536-byte answer: %v", err)
		}
		if r.ID != "wamid.PAD" {
			t.Errorf("Receipt.ID = %q, want wamid.PAD", r.ID)
		}
	})

	t.Run("201 accepted", func(t *testing.T) {
		srv, pool, _ := blindTLSServer(t, blindReply(201, blindOKBody))
		s := blindSenderFor(t, srv, pool)
		r, err := blindSend(t, s, context.Background(), blindTemplate())
		if err != nil || r.ID != "wamid.HBgM" {
			t.Fatalf("SendTemplate on 201 = %q, %v; want wamid.HBgM, nil", r.ID, err)
		}
	})
}

// "A status below 200 or over 599 is ErrProtocol with its number and reason "unexpected status"."
func TestBlindUnexpectedStatus(t *testing.T) {
	for _, status := range []int{101, 600, 799, 999} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			srv, pool, _ := blindTLSServer(t, blindReply(status, blindOKBody))
			s := blindSenderFor(t, srv, pool)
			_, err := blindSend(t, s, context.Background(), blindTemplate())
			blindExpect(t, err, notify.ErrProtocol, map[string]string{"status": strconv.Itoa(status), "reason": "unexpected status"}, "stage")
		})
	}
}

// "Every failure is a fault of module 912 ...; none holds a phone number, a token, a parameter or
// any text of Meta's answer, which can quote them."
func TestBlindFailuresHoldNoPersonalData(t *testing.T) {
	const (
		param  = "MARKERparam"
		button = "MARKERbutton"
		name   = "marker_template_name"
		quote  = "MARKERmeta"
	)
	answer := `{"error":{"message":"(#100) ` + quote + ` ` + blindTo + ` ` + blindToken + ` ` + param + `",` +
		`"type":"OAuthException","code":131026,"error_data":{"messaging_product":"whatsapp","details":"` + quote + ` ` + param + `"},` +
		`"error_subcode":2494010,"error_user_msg":"` + quote + `","fbtrace_id":"AbcDEF123"}}`
	for _, status := range []int{400, 403, 500} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			srv, pool, _ := blindTLSServer(t, func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("WWW-Authenticate", `Bearer error="`+quote+`"`)
				blindReply(status, answer)(w, nil)
			})
			s := blindSenderFor(t, srv, pool)
			msg := blindTemplate()
			msg.Name = name
			msg.Body = []notify.Parameter{{Text: param}}
			msg.Buttons = []notify.URLButton{{Index: 0, Text: button}}
			_, err := blindSend(t, s, context.Background(), msg)
			blindExpect(t, err, notify.ErrRecipientRefused, map[string]string{"status": strconv.Itoa(status), "metaCode": "131026"})
			if got := fault.CodeOf(err).Number() / 100; got != 912 {
				t.Errorf("module = %d, want 912", got)
			}
			blindNoLeak(t, err, param, button, name, quote, blindToken, strings.TrimPrefix(blindTo, "+"), "2494010")
		})
	}
}

// "a failure is returned as it is: nothing is retried and nothing is logged here."
// "Neither a logger nor a retry is built in"
func TestBlindNoRetryNoLog(t *testing.T) {
	var logged bytes.Buffer
	oldSlog, oldWriter, oldFlags := slog.Default(), log.Writer(), log.Flags()
	slog.SetDefault(slog.New(slog.NewTextHandler(&blindSyncWriter{w: &logged}, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() {
		slog.SetDefault(oldSlog)
		log.SetOutput(oldWriter)
		log.SetFlags(oldFlags)
	})

	for _, h := range []struct {
		name string
		h    http.HandlerFunc
	}{
		{"503", blindReply(503, blindMetaError(2, "Ab1"))},
		{"429", blindReply(429, blindMetaError(130429, "Ab1"))},
		{"500 not JSON", blindReply(500, "oops")},
		{"dropped", blindHijack("")},
		{"ok", blindReply(200, blindOKBody)},
	} {
		srv, pool, rec := blindTLSServer(t, h.h)
		s := blindSenderFor(t, srv, pool)
		_, _ = blindSend(t, s, context.Background(), blindTemplate())
		if n := len(rec.all()); n != 1 {
			t.Errorf("%s: requests = %d, want 1 (nothing is retried)", h.name, n)
		}
	}
	if logged.Len() != 0 {
		t.Errorf("the driver logged: %s", logged.String())
	}
}

type blindSyncWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (b *blindSyncWriter) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.w.Write(p)
}

// ---------------------------------------------------------------------------
// No answer: stage=request
// ---------------------------------------------------------------------------

// "ErrUnavailable with reason "connection failed" otherwise" (stage=request)
func TestBlindConnectionFailed(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	_ = l.Close()
	s := blindSender(t, blindConfig(), whatsapp.WithBaseURL("https://"+addr), whatsapp.WithRootCAs(x509.NewCertPool()))
	_, err = blindSend(t, s, context.Background(), blindTemplate())
	blindExpect(t, err, notify.ErrUnavailable, map[string]string{"stage": "request", "reason": "connection failed"}, "status")
	blindNoLeak(t, err, blindToken)
}

// "ErrTLS with reason "certificate name mismatch", "unknown authority", "certificate invalid"
// (the server's certificate was refused) or "handshake failed""
// "A certificate error is never wrapped, nor is an error around one: an x509 error quotes the
// certificate's DNS names and its authority's name ... so the fault holds only the closed reason."
// "TLS is 1.2 or later, there is no setting to skip verification"
func TestBlindTLSRefusals(t *testing.T) {
	const (
		caName   = "MARKERca\nInjected-Line"
		leafName = "MARKERleaf"
		dnsName  = "markerdns.invalid"
	)
	ca := blindNewCA(t, caName)
	impostor := blindNewCA(t, caName) // same name, other key: x509 names it as the candidate
	now := time.Now()
	loop := []net.IP{net.IPv4(127, 0, 0, 1)}

	trusted := x509.NewCertPool()
	trusted.AddCert(ca.cert)
	impostorPool := x509.NewCertPool()
	impostorPool.AddCert(impostor.cert)

	cases := []struct {
		name   string
		leaf   tls.Certificate
		pool   *x509.CertPool
		host   string // replaces 127.0.0.1 in the URL when set
		reason string
	}{
		{"unknown authority", blindLeaf(t, ca, leafName, []string{dnsName}, loop, now.Add(-time.Hour), now.Add(time.Hour)), impostorPool, "", "unknown authority"},
		{"unknown authority, empty pool", blindLeaf(t, ca, leafName, []string{dnsName}, loop, now.Add(-time.Hour), now.Add(time.Hour)), x509.NewCertPool(), "", "unknown authority"},
		{"name mismatch", blindLeaf(t, ca, leafName, []string{dnsName}, nil, now.Add(-time.Hour), now.Add(time.Hour)), trusted, "localhost", "certificate name mismatch"},
		{"expired", blindLeaf(t, ca, leafName, []string{dnsName}, loop, now.Add(-48*time.Hour), now.Add(-24*time.Hour)), trusted, "", "certificate invalid"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := &blindRecorder{}
			srv := blindServerWithCert(t, tc.leaf, rec)
			base := srv.URL
			if tc.host != "" {
				_, port, _ := net.SplitHostPort(srv.Listener.Addr().String())
				base = "https://" + net.JoinHostPort(tc.host, port)
			}
			s := blindSender(t, blindConfig(), whatsapp.WithBaseURL(base), whatsapp.WithRootCAs(tc.pool))
			_, err := blindSend(t, s, context.Background(), blindTemplate())
			blindExpect(t, err, notify.ErrTLS, map[string]string{"stage": "request", "reason": tc.reason}, "status")
			blindNoLeak(t, err, "MARKER", "Injected-Line", dnsName, blindToken)
			blindNoCertError(t, err)
			if n := len(rec.all()); n != 0 {
				t.Errorf("requests = %d, want 0", n)
			}
		})
	}

	t.Run("TLS 1.1 server: handshake failed", func(t *testing.T) {
		rec := &blindRecorder{}
		srv := httptest.NewUnstartedServer(rec.wrap(blindReply(200, blindOKBody)))
		srv.Config.ErrorLog = blindQuietLog()
		srv.TLS = &tls.Config{MinVersion: tls.VersionTLS10, MaxVersion: tls.VersionTLS11}
		srv.StartTLS()
		t.Cleanup(srv.Close)
		pool := x509.NewCertPool()
		pool.AddCert(srv.Certificate())
		s := blindSenderFor(t, srv, pool)
		_, err := blindSend(t, s, context.Background(), blindTemplate())
		blindExpect(t, err, notify.ErrTLS, map[string]string{"stage": "request", "reason": "handshake failed"}, "status")
		if n := len(rec.all()); n != 0 {
			t.Errorf("requests = %d, want 0", n)
		}
	})

	t.Run("plain HTTP server: handshake failed", func(t *testing.T) {
		rec := &blindRecorder{}
		plain := httptest.NewUnstartedServer(rec.wrap(blindReply(200, blindOKBody)))
		plain.Config.ErrorLog = blindQuietLog()
		plain.Start()
		t.Cleanup(plain.Close)
		base := "https://" + plain.Listener.Addr().String()
		s := blindSender(t, blindConfig(), whatsapp.WithBaseURL(base), whatsapp.WithRootCAs(x509.NewCertPool()))
		_, err := blindSend(t, s, context.Background(), blindTemplate())
		blindExpect(t, err, notify.ErrTLS, map[string]string{"stage": "request", "reason": "handshake failed"}, "status")
		if n := len(rec.all()); n != 0 {
			t.Errorf("requests = %d, want 0", n)
		}
	})
}

func blindNoCertError(t *testing.T, err error) {
	t.Helper()
	var ua x509.UnknownAuthorityError
	var hn x509.HostnameError
	var ci x509.CertificateInvalidError
	var cv *tls.CertificateVerificationError
	switch {
	case errors.As(err, &ua):
		t.Errorf("fault wraps an x509.UnknownAuthorityError: %v", err)
	case errors.As(err, &hn):
		t.Errorf("fault wraps an x509.HostnameError: %v", err)
	case errors.As(err, &ci):
		t.Errorf("fault wraps an x509.CertificateInvalidError: %v", err)
	case errors.As(err, &cv):
		t.Errorf("fault wraps a tls.CertificateVerificationError: %v", err)
	}
}

// "The dial and the TLS handshake are bounded by Timeout too, so a stalled handshake leaves no
// goroutine or socket behind after ErrTimeout."
// "stage=request ...: ErrCanceled or ErrTimeout when the context ended (they wrap its error) ...
// ErrTimeout for a timer of the connection's own"
func TestBlindStalledHandshake(t *testing.T) {
	t.Run("Timeout setting", func(t *testing.T) {
		base, conns := blindStallListener(t)
		cfg := blindConfig()
		cfg.Timeout = 300 * time.Millisecond
		s := blindSender(t, cfg, whatsapp.WithBaseURL(base), whatsapp.WithRootCAs(x509.NewCertPool()))
		start := time.Now()
		_, err := blindSend(t, s, context.Background(), blindTemplate())
		blindExpect(t, err, notify.ErrTimeout, map[string]string{"stage": "request"}, "status")
		if took := time.Since(start); took > 2*time.Second {
			t.Errorf("SendTemplate took %v, want about the 300ms Timeout", took)
		}
		blindSocketsClosed(t, conns)
	})

	// When the context ends first, the header bounds what is left behind by Timeout ("bounded by
	// Timeout too"), not by the context: the socket must be gone within Timeout (800ms here).
	t.Run("context deadline", func(t *testing.T) {
		base, conns := blindStallListener(t)
		cfg := blindConfig()
		cfg.Timeout = 800 * time.Millisecond
		s := blindSender(t, cfg, whatsapp.WithBaseURL(base), whatsapp.WithRootCAs(x509.NewCertPool()))
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		defer cancel()
		_, err := blindSend(t, s, ctx, blindTemplate())
		blindExpect(t, err, notify.ErrTimeout, map[string]string{"stage": "request"}, "status")
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("err does not wrap context.DeadlineExceeded: %v", err)
		}
		blindSocketsClosed(t, conns)
	})

	t.Run("context canceled", func(t *testing.T) {
		base, conns := blindStallListener(t)
		cfg := blindConfig()
		cfg.Timeout = 800 * time.Millisecond
		s := blindSender(t, cfg, whatsapp.WithBaseURL(base), whatsapp.WithRootCAs(x509.NewCertPool()))
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		stalled := make(chan net.Conn, 1)
		go func() {
			select {
			case c := <-conns:
				stalled <- c
				cancel()
			case <-time.After(blindWatch):
			}
		}()
		_, err := blindSend(t, s, ctx, blindTemplate())
		blindExpect(t, err, notify.ErrCanceled, map[string]string{"stage": "request"}, "status")
		if !errors.Is(err, context.Canceled) {
			t.Errorf("err does not wrap context.Canceled: %v", err)
		}
		blindSocketsClosed(t, stalled)
	})
}

// blindSocketsClosed checks that every stalled connection was closed by the client: a read on the
// server's side ends with EOF or a reset, not with its own deadline.
func blindSocketsClosed(t *testing.T, conns <-chan net.Conn) {
	t.Helper()
	select {
	case c := <-conns:
		_ = c.SetReadDeadline(time.Now().Add(2 * time.Second))
		buf := make([]byte, 4096)
		for {
			_, err := c.Read(buf)
			if err == nil {
				continue
			}
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				t.Errorf("the client left the stalled socket open")
			}
			return
		}
	case <-time.After(time.Second):
		t.Errorf("no stalled connection was seen")
	}
}

// ---------------------------------------------------------------------------
// No answer: stage=response
// ---------------------------------------------------------------------------

// blindBlockingServer answers nothing until the test ends; got is signaled once per request,
// after the body was read.
func blindBlockingServer(t *testing.T, h2 bool) (*httptest.Server, *x509.CertPool, <-chan struct{}) {
	t.Helper()
	release := make(chan struct{})
	got := make(chan struct{}, 4)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		got <- struct{}{}
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	srv.Config.ErrorLog = blindQuietLog()
	srv.EnableHTTP2 = h2
	srv.StartTLS()
	// Cleanups run last-in first-out: release the handler before Close waits for it.
	t.Cleanup(srv.Close)
	t.Cleanup(func() { close(release) })
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	return srv, pool, got
}

// "stage=response, once the headers were written: ErrMaybeSent, whatever stopped the wait (a
// timeout, a cancellation or a dropped connection) ... so it is never ErrTimeout, ErrCanceled or
// ErrUnavailable"
func TestBlindAfterHeadersIsMaybeSent(t *testing.T) {
	for _, h2 := range []bool{false, true} {
		proto := "http1"
		if h2 {
			proto = "h2 offered"
		}
		t.Run(proto+" context deadline", func(t *testing.T) {
			srv, pool, got := blindBlockingServer(t, h2)
			s := blindSenderFor(t, srv, pool)
			ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
			defer cancel()
			_, err := blindSend(t, s, ctx, blindTemplate())
			blindReached(t, got)
			blindExpectMaybeSent(t, err)
		})

		t.Run(proto+" context canceled", func(t *testing.T) {
			srv, pool, got := blindBlockingServer(t, h2)
			s := blindSenderFor(t, srv, pool)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			go func() {
				select {
				case <-got:
					cancel()
				case <-time.After(blindWatch):
				}
			}()
			_, err := blindSend(t, s, ctx, blindTemplate())
			blindExpectMaybeSent(t, err)
		})

		t.Run(proto+" Timeout setting", func(t *testing.T) {
			srv, pool, got := blindBlockingServer(t, h2)
			cfg := blindConfig()
			cfg.Timeout = 400 * time.Millisecond
			s := blindSender(t, cfg, whatsapp.WithBaseURL(srv.URL), whatsapp.WithRootCAs(pool))
			_, err := blindSend(t, s, context.Background(), blindTemplate())
			blindReached(t, got)
			blindExpectMaybeSent(t, err)
		})
	}

	t.Run("dropped connection", func(t *testing.T) {
		srv, pool, rec := blindTLSServer(t, blindHijack(""))
		s := blindSenderFor(t, srv, pool)
		_, err := blindSend(t, s, context.Background(), blindTemplate())
		blindExpectMaybeSent(t, err)
		if n := len(rec.all()); n != 1 {
			t.Errorf("requests = %d, want 1 (nothing is retried)", n)
		}
	})

	// "A 2xx whose body breaks off is the same: the message was accepted and its ID is lost."
	t.Run("2xx body breaks off", func(t *testing.T) {
		srv, pool, _ := blindTLSServer(t, blindHijack(
			"HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: 500\r\n\r\n"+`{"messages":[{"id":"wamid.MARKERlost`))
		s := blindSenderFor(t, srv, pool)
		r, err := blindSend(t, s, context.Background(), blindTemplate())
		blindExpectMaybeSent(t, err)
		if r.ID != "" {
			t.Errorf("Receipt.ID = %q, want none", r.ID)
		}
		blindNoLeak(t, err, "MARKERlost")
	})

	// "So is an answer whose headers are over 64 KiB: ... the fault says reason "connection
	// broken"."
	t.Run("headers over 64 KiB", func(t *testing.T) {
		srv, pool, _ := blindTLSServer(t, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("X-Big", strings.Repeat("MARKERhdr", 80*1024/9))
			blindReply(200, blindOKBody)(w, nil)
		})
		s := blindSenderFor(t, srv, pool)
		_, err := blindSend(t, s, context.Background(), blindTemplate())
		blindExpectMaybeSent(t, err)
		blindExpect(t, err, notify.ErrMaybeSent, map[string]string{"reason": "connection broken"})
		blindNoLeak(t, err, "MARKERhdr")
	})

	// "Anything else net/http reports (its text can quote what the server wrote) is dropped, and
	// the fault says reason "connection broken" or "connection failed" instead."
	garbage := map[string]string{
		"malformed status line":  "MARKERgarbage not http\r\n\r\n",
		"malformed status code":  "HTTP/1.1 2x0 MARKERgarbage\r\n\r\n",
		"malformed header line":  "HTTP/1.1 200 OK\r\nMARKERgarbage no colon\r\n\r\n",
		"bad Content-Length":     "HTTP/1.1 200 OK\r\nContent-Length: MARKERgarbage\r\n\r\n",
		"bad Transfer-Encoding":  "HTTP/1.1 200 OK\r\nTransfer-Encoding: MARKERgarbage\r\n\r\n",
		"duplicate lengths":      "HTTP/1.1 200 OK\r\nContent-Length: 5\r\nContent-Length: 6MARKERgarbage\r\n\r\n",
		"bad chunk":              "HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\n\r\nMARKERgarbage\r\n",
		"bad version":            "HTTP/9.MARKERgarbage 200 OK\r\n\r\n",
		"status line only, eof":  "HTTP/1.1 200 OK\r\nX: MARKERgarbage",
		"header continuation":    "HTTP/1.1 200 OK\r\n MARKERgarbage\r\n\r\n",
		"oversized chunk length": "HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\n\r\nfffffffffffffffffffffMARKERgarbage\r\n",
	}
	for name, raw := range garbage {
		t.Run("garbage: "+name, func(t *testing.T) {
			srv, pool, rec := blindTLSServer(t, blindHijack(raw))
			s := blindSenderFor(t, srv, pool)
			_, err := blindSend(t, s, context.Background(), blindTemplate())
			blindExpectMaybeSent(t, err)
			blindNoLeak(t, err, "MARKERgarbage", blindToken)
			if n := len(rec.all()); n != 1 {
				t.Errorf("requests = %d, want 1", n)
			}
			// The cause is either one of the closed list (which net/http's own errors are not) or
			// gone, with reason "connection broken" in its place.
			if strings.Contains(err.Error(), "malformed") || strings.Contains(err.Error(), "net/http") {
				t.Errorf("fault keeps net/http's text: %v", err)
			}
		})
	}
}

// blindReached fails the test as a harness problem when the fake never got the request, so a slow
// machine is not reported as a broken contract.
func blindReached(t *testing.T, got <-chan struct{}) {
	t.Helper()
	select {
	case <-got:
	default:
		t.Fatalf("harness: the fake never received the request within the 400ms limit; the stage is unproven")
	}
}

func blindExpectMaybeSent(t *testing.T, err error) {
	t.Helper()
	blindExpect(t, err, notify.ErrMaybeSent, map[string]string{"stage": "response"}, "status")
	for _, not := range []fault.Code{notify.ErrTimeout, notify.ErrCanceled, notify.ErrUnavailable} {
		if fault.Is(err, not) {
			t.Errorf("err is also %v: %v", not, err)
		}
	}
	if fault.CodeOf(err).Kind() != fault.Unavailable {
		t.Errorf("kind = %v, want Unavailable", fault.CodeOf(err).Kind())
	}
	blindNoLeak(t, err, blindToken, "482913")
}

// ---------------------------------------------------------------------------
// Concurrency
// ---------------------------------------------------------------------------

// "Sender sends WhatsApp templates through Meta's Cloud API. It is safe for concurrent use."
func TestBlindConcurrentSends(t *testing.T) {
	// Each answer echoes the first body parameter, so a mixed-up answer shows.
	echo := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var m struct {
			Template struct {
				Components []struct {
					Type       string `json:"type"`
					Parameters []struct {
						Text string `json:"text"`
					} `json:"parameters"`
				} `json:"components"`
			} `json:"template"`
		}
		_ = json.Unmarshal(body, &m)
		id := "none"
		for _, c := range m.Template.Components {
			if c.Type == "body" && len(c.Parameters) > 0 {
				id = c.Parameters[0].Text
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"messages":[{"id":"wamid.%s"}]}`, id)
	}))
	echo.Config.ErrorLog = blindQuietLog()
	echo.StartTLS()
	t.Cleanup(echo.Close)
	echoPool := x509.NewCertPool()
	echoPool.AddCert(echo.Certificate())
	s := blindSenderFor(t, echo, echoPool)

	const n = 24
	var wg sync.WaitGroup
	var failures atomic.Int64
	errs := make(chan string, n)
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			msg := blindTemplate()
			msg.Body = []notify.Parameter{{Text: "p" + strconv.Itoa(i)}}
			r, err := s.SendTemplate(context.Background(), msg)
			if err != nil {
				failures.Add(1)
				errs <- err.Error()
				return
			}
			if want := "wamid.p" + strconv.Itoa(i); r.ID != want {
				failures.Add(1)
				errs <- fmt.Sprintf("receipt %q, want %q", r.ID, want)
			}
		}()
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Error(e)
	}
	if failures.Load() != 0 {
		t.Errorf("%d of %d concurrent sends failed", failures.Load(), n)
	}
}
