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
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/notify"
	"go.g3deon.com/pkgs/notify/whatsapp"
)

// The values a Meta error body may echo back: none of them may reach a fault or a log line.
const (
	leakPhone = "+5215599999999"
	leakToken = "leak-token"
	leakParam = "leak-param"
)

// metaError is Meta's error body for code, with message and details quoting what the request held.
func metaError(code int, fbtraceID string) string {
	return fmt.Sprintf(`{"error":{"message":"(#%d) leak %s %s","type":"OAuthException","code":%d,`+
		`"error_data":{"messaging_product":"whatsapp","details":%q},"fbtrace_id":%q}}`,
		code, leakPhone, leakToken, code, leakParam, fbtraceID)
}

// assertNoLeak checks the error's text and the JSON line a program would log for it.
func assertNoLeak(t *testing.T, err error, extra ...string) {
	t.Helper()
	var line bytes.Buffer
	slog.New(slog.NewJSONHandler(&line, nil)).Error("send failed", slog.Any("err", err))
	for _, text := range []string{err.Error(), line.String()} {
		for _, secret := range append([]string{leakPhone, leakToken, leakParam, testToken, "5215512345678", "+5215512345678"}, extra...) {
			if strings.Contains(text, secret) {
				t.Errorf("%q holds %q", text, secret)
			}
		}
	}
}

// stallAfterBody is a handler that, as the fake reads the whole request first, answers nothing until
// the client gives up or the test ends. Register it after newFakeGraph: cleanups run last in, first
// out, so the handler is released before the server's Close waits for it.
func stallAfterBody(t *testing.T) http.HandlerFunc {
	t.Helper()
	release := make(chan struct{})
	var once sync.Once
	t.Cleanup(func() { once.Do(func() { close(release) }) })
	return func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}
}

// silentListener accepts TCP connections and never speaks: a TLS handshake started on it never
// completes. It returns the base URL for it.
func silentListener(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	var (
		mu    sync.Mutex
		conns []net.Conn
		wg    sync.WaitGroup
	)
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			conns = append(conns, c)
			mu.Unlock()
		}
	}()
	t.Cleanup(func() {
		ln.Close()
		wg.Wait()
		mu.Lock()
		defer mu.Unlock()
		for _, c := range conns {
			c.Close()
		}
	})
	return "https://" + ln.Addr().String()
}

// senderAt builds a sender for baseURL with no trust added: only the listeners that never
// handshake use it.
func senderAt(t *testing.T, baseURL string, cfg whatsapp.Config) *whatsapp.Sender {
	t.Helper()
	s, err := whatsapp.New(cfg, whatsapp.WithBaseURL(baseURL))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return s
}

// wantFault checks the code and that every word of wantText is in the error's text.
func wantFault(t *testing.T, err error, code fault.Code, wantText ...string) {
	t.Helper()
	if err == nil {
		t.Fatalf("SendTemplate succeeded, want %v", code)
	}
	if !fault.Is(err, code) {
		t.Errorf("err = %v, want code %v", err, code)
	}
	for _, w := range wantText {
		if !strings.Contains(err.Error(), w) {
			t.Errorf("err = %q, want it to hold %q", err, w)
		}
	}
}

func TestSendTemplate_MetaCodes(t *testing.T) {
	t.Parallel()

	tests := []struct {
		giveCode int
		want     fault.Code
	}{
		{0, notify.ErrUnauthorized},
		{190, notify.ErrUnauthorized},
		{3, notify.ErrUnauthorized},
		{10, notify.ErrUnauthorized},
		{200, notify.ErrUnauthorized},
		{299, notify.ErrUnauthorized},
		{131005, notify.ErrUnauthorized},
		{4, notify.ErrRateLimited},
		{80007, notify.ErrRateLimited},
		{130429, notify.ErrRateLimited},
		{131048, notify.ErrRateLimited},
		{131056, notify.ErrRateLimited},
		// Meta's page: 2 "Temporary due to downtime or due to being overloaded", 133004 "Server is
		// temporarily unavailable", 131000 "Try again", 131016 "A service is temporarily unavailable".
		{2, notify.ErrUnavailable},
		{133004, notify.ErrUnavailable},
		{131000, notify.ErrUnavailable},
		{131016, notify.ErrUnavailable},
		{131057, notify.ErrUnavailable},
		{131021, notify.ErrRecipientRefused},
		{131026, notify.ErrRecipientRefused},
		{100, notify.ErrRejected},
		{132001, notify.ErrRejected},
		{368, notify.ErrRejected},
		{999999, notify.ErrRejected},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprint(tt.giveCode), func(t *testing.T) {
			t.Parallel()
			g := newFakeGraph(t, answer(400, metaError(tt.giveCode, "AbC_12-x")))
			s := newSender(t, g, testConfig())

			_, err := s.SendTemplate(context.Background(), validTemplate())
			wantFault(t, err, tt.want,
				"status=400", fmt.Sprintf("metaCode=%d", tt.giveCode), "fbtraceID=AbC_12-x")
			if strings.Contains(err.Error(), "stage=") {
				t.Errorf("err = %q, an answer carries no stage", err)
			}
			assertNoLeak(t, err)
			if n := g.Count(); n != 1 {
				t.Errorf("the fake saw %d requests, want 1 (no retries)", n)
			}
		})
	}
}

func TestSendTemplate_StatusFallback(t *testing.T) {
	t.Parallel()

	bodies := map[string]string{
		"not JSON":        `<html>Bad gateway for ` + leakPhone + `</html>`,
		"empty body":      ``,
		"no error object": `{"messages":[]}`,
		"no code":         `{"error":{"message":"(#1) leak ` + leakToken + `","fbtrace_id":"AbC"}}`,
		"code as text":    `{"error":{"code":"131026","message":"leak ` + leakToken + `"}}`,
		"code fractional": `{"error":{"code":131026.5}}`,
	}
	statuses := []struct {
		give int
		want fault.Code
	}{
		{401, notify.ErrUnauthorized},
		{403, notify.ErrUnauthorized},
		{429, notify.ErrRateLimited},
		{500, notify.ErrUnavailable},
		{503, notify.ErrUnavailable},
		{404, notify.ErrRejected},
		{400, notify.ErrRejected},
	}
	for name, body := range bodies {
		for _, st := range statuses {
			t.Run(fmt.Sprintf("%s %d", name, st.give), func(t *testing.T) {
				t.Parallel()
				g := newFakeGraph(t, answer(st.give, body))
				s := newSender(t, g, testConfig())

				_, err := s.SendTemplate(context.Background(), validTemplate())
				wantFault(t, err, st.want, fmt.Sprintf("status=%d", st.give))
				if strings.Contains(err.Error(), "metaCode=") {
					t.Errorf("err = %q, want no metaCode: the body has no usable code", err)
				}
				assertNoLeak(t, err)
			})
		}
	}
}

func TestSendTemplate_FbtraceIDOnlyWhenSafe(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name, give string
		wantKept   bool
	}{
		{"64 bytes", strings.Repeat("a", 64), true},
		{"all allowed characters", "AbC_12-x", true},
		{"65 bytes", strings.Repeat("a", 65), false},
		{"empty", "", false},
		{"a space", "ab cd", false},
		{"an angle bracket", "<script>", false},
		{"a newline", `ab\ncd`, false},
		{"non-ASCII", "abñ", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			g := newFakeGraph(t, answer(400, fmt.Sprintf(`{"error":{"code":100,"fbtrace_id":"%s"}}`, tt.give)))
			s := newSender(t, g, testConfig())

			_, err := s.SendTemplate(context.Background(), validTemplate())
			wantFault(t, err, notify.ErrRejected, "metaCode=100")
			if kept := strings.Contains(err.Error(), "fbtraceID="); kept != tt.wantKept {
				t.Errorf("err = %q, fbtraceID kept = %v, want %v", err, kept, tt.wantKept)
			}
			if tt.wantKept && !strings.Contains(err.Error(), "fbtraceID="+tt.give) {
				t.Errorf("err = %q, want the ID unchanged", err)
			}
		})
	}
}

func TestSendTemplate_RedirectNotFollowed(t *testing.T) {
	t.Parallel()

	other := newFakeGraph(t, nil)
	g := newFakeGraph(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/v27.0/"+testPhoneNumberID+"/messages", http.StatusFound)
	})
	s := newSender(t, g, testConfig())

	_, err := s.SendTemplate(context.Background(), validTemplate())
	wantFault(t, err, notify.ErrProtocol, "status=302", "reason=redirect")
	if n := other.Count(); n != 0 {
		t.Errorf("the redirect target saw %d requests, want none: %+v", n, other.Requests())
	}
	assertNoLeak(t, err)
}

// streamBytes answers status and then writes n bytes of filler after prefix, in chunks, stopping at
// the first failed write (the client closed).
func streamBytes(status int, prefix, suffix string, n int) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		io.WriteString(w, prefix)
		chunk := bytes.Repeat([]byte("a"), 32<<10)
		for sent := 0; sent < n; sent += len(chunk) {
			if _, err := w.Write(chunk); err != nil {
				return
			}
		}
		io.WriteString(w, suffix)
	}
}

func TestSendTemplate_BoundedResponse(t *testing.T) {
	t.Parallel()

	const tenMiB = 10 << 20
	t.Run("a 200 of 10 MiB", func(t *testing.T) {
		t.Parallel()
		g := newFakeGraph(t, streamBytes(200, `{"messages":[{"id":"wamid.X"}],"pad":"`, `"}`, tenMiB))
		s := newSender(t, g, testConfig())

		_, err := s.SendTemplate(context.Background(), validTemplate())
		wantFault(t, err, notify.ErrProtocol, "status=200", "reason=response too large")
	})
	t.Run("a 400 of 10 MiB falls back to the status", func(t *testing.T) {
		t.Parallel()
		// The code at the front is in the first 64 KiB, but a body that is over the bound is not
		// parsed at all: the status decides, as for any body that is not usable.
		g := newFakeGraph(t, streamBytes(400, `{"error":{"code":131026,"pad":"`, `"}}`, tenMiB))
		s := newSender(t, g, testConfig())

		_, err := s.SendTemplate(context.Background(), validTemplate())
		wantFault(t, err, notify.ErrRejected, "status=400")
		if fault.Is(err, notify.ErrRecipientRefused) || strings.Contains(err.Error(), "metaCode=") {
			t.Errorf("err = %q, want the status alone: the body was over the bound", err)
		}
	})
	t.Run("a 500 of 10 MiB falls back to the status", func(t *testing.T) {
		t.Parallel()
		g := newFakeGraph(t, streamBytes(500, "", "", tenMiB))
		s := newSender(t, g, testConfig())

		_, err := s.SendTemplate(context.Background(), validTemplate())
		wantFault(t, err, notify.ErrUnavailable, "status=500")
	})
}

// TestSendTemplate_BoundedResponseHeaders: "at most 64 KiB of Meta's answer is read" holds for the
// headers too. An answer whose headers are over the bound cannot be used, and as the request's
// headers were written Meta may have the message, so it is ErrMaybeSent, whatever the status; the
// header's text (it can quote anything) is not in the fault. Over HTTP/2 and over HTTP/1.1.
func TestSendTemplate_BoundedResponseHeaders(t *testing.T) {
	t.Parallel()

	withHeader := func(size int) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("X-Padding", leakToken+strings.Repeat("a", size))
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, successBody)
		}
	}
	servers := map[string]func(t *testing.T, h http.HandlerFunc) *whatsapp.Sender{
		"HTTP/2": func(t *testing.T, h http.HandlerFunc) *whatsapp.Sender {
			return newSender(t, newFakeGraph(t, h), testConfig())
		},
		"HTTP/1.1": func(t *testing.T, h http.HandlerFunc) *whatsapp.Sender {
			url, pool := startTLS(t, httptest.NewUnstartedServer(h))
			return senderTrusting(t, url, pool, testConfig())
		},
	}
	for name, start := range servers {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			t.Run("headers of 128 KiB", func(t *testing.T) {
				t.Parallel()
				s := start(t, withHeader(128<<10))

				_, err := s.SendTemplate(context.Background(), validTemplate())
				wantFault(t, err, notify.ErrMaybeSent, "stage=response", "reason=connection broken")
				assertNoLeak(t, err)
			})
			t.Run("headers of 32 KiB are fine", func(t *testing.T) {
				t.Parallel()
				s := start(t, withHeader(32<<10))

				receipt, err := s.SendTemplate(context.Background(), validTemplate())
				if err != nil || receipt.ID != successID {
					t.Errorf("SendTemplate = %q, %v; want %q", receipt.ID, err, successID)
				}
			})
		})
	}
}

func TestSendTemplate_BadSuccessBodies(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name, give string
	}{
		{"empty object", `{}`},
		{"no messages", `{"messages":[]}`},
		{"empty ID", `{"messages":[{"id":""}]}`},
		{"ID of 257 bytes", `{"messages":[{"id":"` + strings.Repeat("a", 257) + `"}]}`},
		{"ID with a space", `{"messages":[{"id":"wamid .X"}]}`},
		{"ID with a control character", `{"messages":[{"id":"wamid.\u0007X"}]}`},
		{"ID that is a number", `{"messages":[{"id":7}]}`},
		{"not JSON", `not json ` + leakPhone},
		{"empty body", ``},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			g := newFakeGraph(t, answer(200, tt.give))
			s := newSender(t, g, testConfig())

			_, err := s.SendTemplate(context.Background(), validTemplate())
			wantFault(t, err, notify.ErrProtocol, "status=200", "reason=")
			assertNoLeak(t, err)
		})
	}
	t.Run("ID of 256 bytes is accepted", func(t *testing.T) {
		t.Parallel()
		id := strings.Repeat("a", 256)
		g := newFakeGraph(t, answer(200, `{"messages":[{"id":"`+id+`"}]}`))
		s := newSender(t, g, testConfig())

		got, err := s.SendTemplate(context.Background(), validTemplate())
		if err != nil || got.ID != id {
			t.Errorf("SendTemplate = %q, %v, want the ID", got.ID, err)
		}
	})
}

func TestSendTemplate_StallAfterRequest_MaybeSent(t *testing.T) {
	t.Parallel()

	t.Run("the timeout", func(t *testing.T) {
		t.Parallel()
		g := newFakeGraph(t, nil)
		g.SetHandler(stallAfterBody(t))
		cfg := testConfig()
		cfg.Timeout = 200 * time.Millisecond
		s := newSender(t, g, cfg)

		_, err := s.SendTemplate(context.Background(), validTemplate())
		wantFault(t, err, notify.ErrMaybeSent, "stage=response")
		if fault.Is(err, notify.ErrTimeout) || fault.Is(err, notify.ErrCanceled) {
			t.Errorf("err = %v, want ErrMaybeSent and not a timeout or cancellation", err)
		}
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("err = %v, want it to wrap the context's error", err)
		}
		assertNoLeak(t, err)
		if n := g.Count(); n != 1 {
			t.Errorf("the fake saw %d requests, want 1 (no retries)", n)
		}
	})
	t.Run("the caller cancels", func(t *testing.T) {
		t.Parallel()
		g := newFakeGraph(t, nil)
		g.SetHandler(stallAfterBody(t))
		s := newSender(t, g, testConfig())

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		go func() {
			for g.Count() == 0 {
				time.Sleep(time.Millisecond)
			}
			cancel()
		}()
		_, err := s.SendTemplate(ctx, validTemplate())
		wantFault(t, err, notify.ErrMaybeSent, "stage=response")
		if fault.Is(err, notify.ErrCanceled) || !errors.Is(err, context.Canceled) {
			t.Errorf("err = %v, want ErrMaybeSent wrapping context.Canceled", err)
		}
	})
	t.Run("the caller's deadline", func(t *testing.T) {
		t.Parallel()
		g := newFakeGraph(t, nil)
		g.SetHandler(stallAfterBody(t))
		s := newSender(t, g, testConfig())

		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		defer cancel()
		_, err := s.SendTemplate(ctx, validTemplate())
		wantFault(t, err, notify.ErrMaybeSent, "stage=response")
		if fault.Is(err, notify.ErrTimeout) {
			t.Errorf("err = %v, want ErrMaybeSent and not ErrTimeout", err)
		}
	})
	t.Run("the answer starts and stalls", func(t *testing.T) {
		t.Parallel()
		// A 200 whose body never arrives: Meta accepted the message, so the outcome is not a failure
		// of the request, and the ID is unknown.
		g := newFakeGraph(t, nil)
		release := stallAfterBody(t)
		g.SetHandler(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
			w.(http.Flusher).Flush()
			release(w, r)
		})
		cfg := testConfig()
		cfg.Timeout = 200 * time.Millisecond
		s := newSender(t, g, cfg)

		_, err := s.SendTemplate(context.Background(), validTemplate())
		wantFault(t, err, notify.ErrMaybeSent, "stage=response")
	})
	t.Run("the connection drops after the request", func(t *testing.T) {
		t.Parallel()
		g := newFakeGraph(t, nil)
		g.SetHandler(func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) })
		s := newSender(t, g, testConfig())

		_, err := s.SendTemplate(context.Background(), validTemplate())
		wantFault(t, err, notify.ErrMaybeSent, "stage=response")
		assertNoLeak(t, err)
	})
}

func TestSendTemplate_StallBeforeRequest_Timeout(t *testing.T) {
	t.Parallel()

	cfg := testConfig()
	cfg.Timeout = 200 * time.Millisecond
	s := senderAt(t, silentListener(t), cfg)

	start := time.Now()
	_, err := s.SendTemplate(context.Background(), validTemplate())
	wantFault(t, err, notify.ErrTimeout, "stage=request")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v, want it to wrap the context's error", err)
	}
	if fault.Is(err, notify.ErrMaybeSent) {
		t.Errorf("err = %v, nothing was written, so it is not ErrMaybeSent", err)
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("took %s, the timeout was 200ms", took)
	}
	assertNoLeak(t, err)
}

func TestSendTemplate_Canceled(t *testing.T) {
	t.Parallel()

	s := senderAt(t, silentListener(t), testConfig())
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(100*time.Millisecond, cancel)

	_, err := s.SendTemplate(ctx, validTemplate())
	wantFault(t, err, notify.ErrCanceled, "stage=request")
	if !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want it to wrap context.Canceled", err)
	}
}

func TestSendTemplate_EndedContextNeverSends(t *testing.T) {
	t.Parallel()

	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	expired, cancel2 := context.WithTimeout(context.Background(), time.Nanosecond)
	defer cancel2()
	<-expired.Done()

	tests := []struct {
		name string
		give context.Context
		want fault.Code
	}{
		{"canceled", canceled, notify.ErrCanceled},
		{"past its deadline", expired, notify.ErrTimeout},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			g := newFakeGraph(t, nil)
			s := newSender(t, g, testConfig())

			_, err := s.SendTemplate(tt.give, validTemplate())
			wantFault(t, err, tt.want)
			if strings.Contains(err.Error(), "stage=") {
				t.Errorf("err = %q, nothing started, so there is no stage", err)
			}
			if n := g.Count(); n != 0 {
				t.Errorf("the fake saw %d requests, want none", n)
			}
		})
	}
}

func TestSendTemplate_ServerDown(t *testing.T) {
	t.Parallel()

	g := newFakeGraph(t, nil)
	s := newSender(t, g, testConfig())
	g.Close()

	_, err := s.SendTemplate(context.Background(), validTemplate())
	wantFault(t, err, notify.ErrUnavailable, "stage=request")
	for _, secret := range []string{testToken, testPhoneNumberID, "v27.0", "/messages"} {
		if strings.Contains(err.Error(), secret) {
			t.Errorf("err = %q holds %q", err, secret)
		}
	}
	assertNoLeak(t, err)
}

func TestSendTemplate_UntrustedCertificate(t *testing.T) {
	t.Parallel()

	g := newFakeGraph(t, nil)
	s, err := whatsapp.New(testConfig(), whatsapp.WithBaseURL(g.URL)) // no WithRootCAs
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	_, err = s.SendTemplate(context.Background(), validTemplate())
	wantFault(t, err, notify.ErrTLS, "stage=request", "reason=unknown authority")
	assertNoCertificateError(t, err)
	if n := g.Count(); n != 0 {
		t.Errorf("the fake saw %d requests: the token went to a host that was not trusted", n)
	}
	assertNoLeak(t, err)
}

// Markers in the certificate's own text: whoever presents a certificate (an on-path attacker, a
// corporate proxy) chooses its names, newlines included, and x509's errors quote them.
const (
	leakSAN  = "leak-san.example"
	leakLine = "leak-line-two"
	leakCN   = "leak-ca-name"
)

// assertNoCertificateError checks that nothing a certificate wrote is reachable from err: no x509
// error, no *tls.CertificateVerificationError, and no *url.Error or *net.OpError around either.
func assertNoCertificateError(t *testing.T, err error) {
	t.Helper()
	var (
		verify  *tls.CertificateVerificationError
		unknown x509.UnknownAuthorityError
		invalid x509.CertificateInvalidError
		host    x509.HostnameError
		urlErr  *url.Error
		opErr   *net.OpError
	)
	for name, found := range map[string]bool{
		"*tls.CertificateVerificationError": errors.As(err, &verify),
		"x509.UnknownAuthorityError":        errors.As(err, &unknown),
		"x509.CertificateInvalidError":      errors.As(err, &invalid),
		"x509.HostnameError":                errors.As(err, &host),
		"*url.Error":                        errors.As(err, &urlErr),
		"*net.OpError":                      errors.As(err, &opErr),
	} {
		if found {
			t.Errorf("err = %v, want it to wrap no %s", err, name)
		}
	}
	if strings.ContainsAny(err.Error(), "\r\n") {
		t.Errorf("err = %q, want one line", err)
	}
}

// certAndKey makes a self-signed CA certificate that is also the server's leaf, for host names dns
// and the subject's common name cn. ski is the subject key ID: two certificates with the same one
// and subject but other keys make x509 quote the candidate's name as its hint.
func certAndKey(t *testing.T, cn string, ski []byte, dns ...string) (tls.Certificate, *x509.Certificate) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("key: %v", err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: cn},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
		DNSNames:              dns,
		SubjectKeyId:          ski,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("certificate: %v", err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, cert
}

// localhostURL is the base URL of srv with the name localhost: x509 names the certificate's DNS
// names in a mismatch only when the host asked for is a name, not an address.
func localhostURL(t *testing.T, srv *httptest.Server) string {
	t.Helper()
	_, port, err := net.SplitHostPort(strings.TrimPrefix(srv.URL, "https://"))
	if err != nil {
		t.Fatalf("server URL %q: %v", srv.URL, err)
	}
	return "https://localhost:" + port
}

// TestSendTemplate_CertificateTextNeverReachesTheFault: x509's errors quote the certificate's DNS
// names and its authority's name, text the server's side chooses. No such error is wrapped, and the
// reason is one of three closed words.
func TestSendTemplate_CertificateTextNeverReachesTheFault(t *testing.T) {
	t.Parallel()

	sanWithNewline := leakSAN + "\n" + leakLine
	// x509 checks the host name before the chain, so a case about the chain must serve the right one.
	names := []string{"localhost", sanWithNewline}
	cnWithNewline := leakCN + "\n" + leakLine
	ski := []byte{1, 2, 3, 4}

	tests := []struct {
		name       string
		serverCert func(t *testing.T) tls.Certificate
		roots      func(t *testing.T, served tls.Certificate) *x509.CertPool
		wantReason string
	}{
		{
			name: "name mismatch",
			serverCert: func(t *testing.T) tls.Certificate {
				c, _ := certAndKey(t, "server", ski, sanWithNewline)
				return c
			},
			roots: func(t *testing.T, served tls.Certificate) *x509.CertPool {
				pool := x509.NewCertPool()
				leaf, err := x509.ParseCertificate(served.Certificate[0])
				if err != nil {
					t.Fatalf("parse: %v", err)
				}
				pool.AddCert(leaf)
				return pool
			},
			wantReason: "certificate name mismatch",
		},
		{
			name: "unknown authority",
			serverCert: func(t *testing.T) tls.Certificate {
				c, _ := certAndKey(t, "server", ski, names...)
				return c
			},
			roots:      func(*testing.T, tls.Certificate) *x509.CertPool { return x509.NewCertPool() },
			wantReason: "unknown authority",
		},
		{
			// A trusted authority with the served certificate's name and key ID but another key: x509
			// says "possibly because of ... while trying to verify candidate authority certificate",
			// and quotes that certificate's common name.
			name: "unknown authority with a hint naming the candidate",
			serverCert: func(t *testing.T) tls.Certificate {
				c, _ := certAndKey(t, cnWithNewline, ski, names...)
				return c
			},
			roots: func(t *testing.T, _ tls.Certificate) *x509.CertPool {
				_, impostor := certAndKey(t, cnWithNewline, ski, names...)
				pool := x509.NewCertPool()
				pool.AddCert(impostor)
				return pool
			},
			wantReason: "unknown authority",
		},
		{
			name: "expired",
			serverCert: func(t *testing.T) tls.Certificate {
				return expiredCert(t, cnWithNewline, sanWithNewline)
			},
			roots: func(t *testing.T, served tls.Certificate) *x509.CertPool {
				pool := x509.NewCertPool()
				leaf, err := x509.ParseCertificate(served.Certificate[0])
				if err != nil {
					t.Fatalf("parse: %v", err)
				}
				pool.AddCert(leaf)
				return pool
			},
			wantReason: "certificate invalid",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			served := tt.serverCert(t)
			srv := httptest.NewUnstartedServer(http.NotFoundHandler())
			srv.TLS = &tls.Config{Certificates: []tls.Certificate{served}}
			startTLS(t, srv)
			s := senderTrusting(t, localhostURL(t, srv), tt.roots(t, served), testConfig())

			_, err := s.SendTemplate(context.Background(), validTemplate())
			wantFault(t, err, notify.ErrTLS, "stage=request", "reason="+tt.wantReason)
			assertNoCertificateError(t, err)
			assertNoLeak(t, err, leakSAN, leakLine, leakCN, "valid for", "unknown authority (")
		})
	}
}

// expiredCert is a self-signed certificate that stopped being valid an hour ago.
func expiredCert(t *testing.T, cn string, dns ...string) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("key: %v", err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(2),
		Subject:               pkix.Name{CommonName: cn},
		NotBefore:             time.Now().Add(-2 * time.Hour),
		NotAfter:              time.Now().Add(-time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
		DNSNames:              append([]string{"localhost"}, dns...),
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("certificate: %v", err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

func TestSendTemplate_WrongProtocol(t *testing.T) {
	t.Parallel()

	// A plain HTTP server where https was configured: the TLS handshake fails, which is not the
	// service being down.
	plain := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(plain.Close)
	s := senderAt(t, "https://"+strings.TrimPrefix(plain.URL, "http://"), testConfig())

	_, err := s.SendTemplate(context.Background(), validTemplate())
	wantFault(t, err, notify.ErrTLS, "stage=request", "reason=handshake failed")
	assertNoLeak(t, err)
}

// TestSendTemplate_StatusOutsideHTTP: a status that is no HTTP answer (over 599) is ErrProtocol with
// its number and the reason "unexpected status", never a guess from the number.
func TestSendTemplate_StatusOutsideHTTP(t *testing.T) {
	t.Parallel()

	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		conn, buf, err := w.(http.Hijacker).Hijack()
		if err != nil {
			return
		}
		defer conn.Close()
		buf.WriteString("HTTP/1.1 700 " + leakToken + "\r\nContent-Length: 0\r\n\r\n")
		buf.Flush()
	}))
	url, pool := startTLS(t, srv) // HTTP/1.1 only: a hijack needs it
	s := senderTrusting(t, url, pool, testConfig())

	_, err := s.SendTemplate(context.Background(), validTemplate())
	wantFault(t, err, notify.ErrProtocol, "status=700", "reason=unexpected status")
	assertNoLeak(t, err)
}

// TestSendTemplate_NoGoroutineLeak: no goroutine outlives a send, on any path. The count is taken
// after the server and the listener are closed, because each Sender's transport keeps idle
// connections open until the other side goes away. It is not parallel: NumGoroutine is global, and
// the parallel tests wait until the serial ones are done.
func TestSendTemplate_NoGoroutineLeak(t *testing.T) {
	count := func() int {
		runtime.GC()
		return runtime.NumGoroutine()
	}
	before := count()

	// The servers, listeners and handlers are closed by the subtest's cleanups, which run before
	// t.Run returns.
	t.Run("sends", func(t *testing.T) {
		cfg := testConfig()
		cfg.Timeout = 100 * time.Millisecond

		ok := newFakeGraph(t, nil)
		bad := newFakeGraph(t, answer(400, metaError(100, "AbC")))
		stalled := newFakeGraph(t, nil)
		stalled.SetHandler(stallAfterBody(t))
		down := newFakeGraph(t, nil)
		down.Close()

		senders := map[string]*whatsapp.Sender{
			"ok":      newSender(t, ok, testConfig()),
			"bad":     newSender(t, bad, testConfig()),
			"stalled": newSender(t, stalled, cfg),
			"silent":  senderAt(t, silentListener(t), cfg),
			"down":    newSender(t, down, cfg),
		}
		for range 3 {
			for _, s := range senders {
				s.SendTemplate(context.Background(), validTemplate())
			}
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			senders["ok"].SendTemplate(ctx, validTemplate())
		}
	})

	deadline := time.Now().Add(5 * time.Second)
	for {
		after := count()
		if after <= before {
			return
		}
		if time.Now().After(deadline) {
			buf := make([]byte, 1<<16)
			t.Fatalf("goroutines: %d before, %d after the sends:\n%s", before, after, buf[:runtime.Stack(buf, true)])
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// startTLS starts srv, closes it when the test ends and returns its base URL and a pool that
// trusts it, for the tests that need a server the fake cannot be (no HTTP/2, a window of its own, a
// TLS version, a hijacked connection).
func startTLS(t *testing.T, srv *httptest.Server) (string, *x509.CertPool) {
	t.Helper()
	if srv.Config.ErrorLog == nil {
		srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	return srv.URL, pool
}

func senderTrusting(t *testing.T, baseURL string, pool *x509.CertPool, cfg whatsapp.Config) *whatsapp.Sender {
	t.Helper()
	s, err := whatsapp.New(cfg, whatsapp.WithBaseURL(baseURL), whatsapp.WithRootCAs(pool))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return s
}

// bigTemplate has a body of about 160 KiB: more than the 65535 bytes of an HTTP/2 stream window, so
// the client cannot finish writing it while the server does not read.
func bigTemplate() notify.Template {
	msg := validTemplate()
	for range 40 {
		msg.Body = append(msg.Body, notify.Parameter{Text: strings.Repeat("a", 4096)})
	}
	return msg
}

// TestSendTemplate_HeadersWrittenBodyStuck_MaybeSent: under HTTP/2 the writer goroutine can deliver
// the last DATA frame after RoundTrip returned, so only "no header byte left" proves Meta has
// nothing. Here the server's stream window is the protocol's default (no setting to race with the
// client's first frames) and it never reads the body, so the write of the body cannot finish: WroteRequest never fires, WroteHeaders did, and the outcome is unknown.
func TestSendTemplate_HeadersWrittenBodyStuck_MaybeSent(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		timeout time.Duration
		cancel  bool
	}{
		{"the timeout", 300 * time.Millisecond, false},
		{"the caller cancels", 0, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var headers sync.WaitGroup
			headers.Add(1)
			var once sync.Once
			srv := httptest.NewUnstartedServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
				once.Do(headers.Done)
				<-r.Context().Done() // the body is never read
			}))
			srv.EnableHTTP2 = true
			srv.Config.HTTP2 = &http.HTTP2Config{MaxReceiveBufferPerStream: 65535}
			url, pool := startTLS(t, srv)
			cfg := testConfig()
			if tt.timeout > 0 {
				cfg.Timeout = tt.timeout
			}
			s := senderTrusting(t, url, pool, cfg)

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if tt.cancel {
				go func() {
					headers.Wait()
					cancel()
				}()
			}
			_, err := s.SendTemplate(ctx, bigTemplate())
			wantFault(t, err, notify.ErrMaybeSent, "stage=response")
			for _, c := range []fault.Code{notify.ErrTimeout, notify.ErrCanceled, notify.ErrUnavailable} {
				if fault.Is(err, c) {
					t.Errorf("err = %v, headers were written: it is not %v", err, c)
				}
			}
			assertNoLeak(t, err)
		})
	}
}

// TestSendTemplate_RemoteTextNeverReachesTheFault: what a server writes where a status line was
// expected, and a connection that dies mid-answer, are not quoted: net/http's errors for them
// carry the bytes.
func TestSendTemplate_RemoteTextNeverReachesTheFault(t *testing.T) {
	t.Parallel()

	garbage := map[string]string{
		"a status code that is not a number": "HTTP/1.1 " + leakToken + " " + leakPhone + "\r\n\r\n",
		"no HTTP version":                    leakToken + " " + leakPhone + "\r\n\r\n",
		"a bad header line":                  "HTTP/1.1 200 OK\r\n" + leakToken + "\r\n\r\n",
		"a body that stops short":            "HTTP/1.1 200 OK\r\nContent-Length: 900\r\n\r\n" + leakToken,
		"a chunk size that is not hex":       "HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\n\r\n" + leakToken + "\r\n",
	}
	for name, raw := range garbage {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				io.Copy(io.Discard, r.Body)
				conn, buf, err := w.(http.Hijacker).Hijack()
				if err != nil {
					return
				}
				defer conn.Close()
				buf.WriteString(raw)
				buf.Flush()
			}))
			url, pool := startTLS(t, srv) // HTTP/1.1 only: a hijack needs it
			s := senderTrusting(t, url, pool, testConfig())

			_, err := s.SendTemplate(context.Background(), validTemplate())
			wantFault(t, err, notify.ErrMaybeSent, "stage=response")
			assertNoLeak(t, err, "malformed", "HTTP/1.1")
		})
	}
}

// TestSendTemplate_StalledHandshakeLeavesNoGoroutine: net/http runs the dial and the handshake on a
// context cut loose from the request, so a handshake that never completes would keep a goroutine and
// a socket after SendTemplate returned ErrTimeout, unless the transport has its own timer. The
// listener stays open while the goroutines are counted. Not parallel: NumGoroutine is global.
func TestSendTemplate_StalledHandshakeLeavesNoGoroutine(t *testing.T) {
	const timeout = 200 * time.Millisecond
	cfg := testConfig()
	cfg.Timeout = timeout
	s := senderAt(t, silentListener(t), cfg)

	runtime.GC()
	before := runtime.NumGoroutine()
	for range 3 {
		_, err := s.SendTemplate(context.Background(), validTemplate())
		wantFault(t, err, notify.ErrTimeout, "stage=request")
	}

	deadline := time.Now().Add(timeout + 2*time.Second)
	for {
		runtime.GC()
		after := runtime.NumGoroutine()
		if after <= before {
			return
		}
		if time.Now().After(deadline) {
			buf := make([]byte, 1<<16)
			t.Fatalf("goroutines: %d before, %d after, with the listener still open:\n%s", before, after, buf[:runtime.Stack(buf, true)])
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// TestSendTemplate_TLS11Server: a server that speaks TLS 1.1 at most is refused, which proves the
// floor of TLS 1.2. The server's own log says why it failed, so the test cannot pass for another
// reason.
func TestSendTemplate_TLS11Server(t *testing.T) {
	t.Parallel()

	var (
		mu     sync.Mutex
		logged bytes.Buffer
	)
	srv := httptest.NewUnstartedServer(http.NotFoundHandler())
	srv.TLS = &tls.Config{MinVersion: tls.VersionTLS10, MaxVersion: tls.VersionTLS11}
	srv.Config.ErrorLog = log.New(writerFunc(func(p []byte) (int, error) {
		mu.Lock()
		defer mu.Unlock()
		return logged.Write(p)
	}), "", 0)
	url, pool := startTLS(t, srv)
	s := senderTrusting(t, url, pool, testConfig())

	_, err := s.SendTemplate(context.Background(), validTemplate())
	wantFault(t, err, notify.ErrTLS, "stage=request", "reason=handshake failed")
	assertNoLeak(t, err)

	// The server logs its side after the client has the alert, so wait for it.
	for deadline := time.Now().Add(2 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		mu.Lock()
		got := logged.String()
		mu.Unlock()
		if strings.Contains(got, "unsupported versions") {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the server's log = %q, want it to say the client offered only unsupported versions", got)
		}
	}
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }
