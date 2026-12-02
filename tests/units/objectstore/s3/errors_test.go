package s3_test

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/objectstore"
	"go.g3deon.com/pkgs/objectstore/s3"
)

// call is one Store method, reduced to its error, with the request the fake sees for it.
type call struct {
	name string
	// target is what to intercept: the request that call makes, never the Open's bucket HEAD.
	target func(r request) bool
	// run makes the call.
	run func(ctx context.Context, s *s3.Store) error
	// pair is the pair that names what the call was about.
	pair string
}

func isObject(method string) func(request) bool {
	return func(r request) bool {
		return r.Method == method && r.Path == "/"+fakeBucket+"/k" && !r.Query.Has("uploadId")
	}
}

// recordOf is the part of an incoming request that call.target looks at.
func recordOf(r *http.Request) request {
	return request{Method: r.Method, Path: strings.TrimSuffix(r.URL.Path, "/"), Query: r.URL.Query()}
}

var calls = []call{
	{"Stat", isObject(http.MethodHead), func(ctx context.Context, s *s3.Store) error {
		_, err := s.Stat(ctx, "k")
		return err
	}, "key=k"},
	{"Get", isObject(http.MethodGet), func(ctx context.Context, s *s3.Store) error {
		rc, _, err := s.Get(ctx, "k")
		if rc != nil {
			_ = rc.Close()
		}
		return err
	}, "key=k"},
	{"Put", isObject(http.MethodPut), func(ctx context.Context, s *s3.Store) error {
		_, err := s.Put(ctx, "k", strings.NewReader("data"), objectstore.PutOptions{})
		return err
	}, "key=k"},
	{"Delete", isObject(http.MethodDelete), func(ctx context.Context, s *s3.Store) error {
		return s.Delete(ctx, "k")
	}, "key=k"},
	{"List", func(r request) bool {
		return r.Method == http.MethodGet && strings.TrimSuffix(r.Path, "/") == "/"+fakeBucket && r.Query.Get("list-type") == "2"
	}, func(ctx context.Context, s *s3.Store) error {
		for _, err := range s.List(ctx, "k") {
			return err
		}
		return nil
	}, "prefix=k"},
}

func TestErrors_Mapping(t *testing.T) {
	t.Parallel()
	all := []string{"Stat", "Get", "Put", "Delete", "List"}
	tests := []struct {
		name string
		// answer is the store's answer to the call: status and S3 error code, or a closed connection.
		giveStatus int
		giveCode   string
		giveDrop   bool
		ops        []string
		want       fault.Code
		// wantRequests is how many requests the call makes before it gives up; wantMore, when set, is the
		// most it may make (see "closed connection").
		wantRequests int
		wantMore     int
		wantPairs    []string
	}{
		{name: "NoSuchKey", giveStatus: 404, giveCode: "NoSuchKey", ops: []string{"Stat", "Get"}, want: objectstore.ErrNotFound, wantRequests: 1},
		{name: "404 without a code", giveStatus: 404, ops: []string{"Stat", "Get"}, want: objectstore.ErrNotFound, wantRequests: 1},
		{name: "AccessDenied", giveStatus: 403, giveCode: "AccessDenied", ops: all, want: objectstore.ErrAccessDenied, wantRequests: 1},
		{name: "SignatureDoesNotMatch", giveStatus: 403, giveCode: "SignatureDoesNotMatch", ops: all, want: objectstore.ErrAccessDenied, wantRequests: 1},
		{name: "InvalidAccessKeyId", giveStatus: 403, giveCode: "InvalidAccessKeyId", ops: all, want: objectstore.ErrAccessDenied, wantRequests: 1},
		{name: "401 without a code", giveStatus: 401, ops: all, want: objectstore.ErrAccessDenied, wantRequests: 1},
		{name: "SlowDown", giveStatus: 503, giveCode: "SlowDown", ops: all, want: objectstore.ErrUnavailable, wantRequests: 3},
		{name: "InternalError", giveStatus: 500, giveCode: "InternalError", ops: all, want: objectstore.ErrUnavailable, wantRequests: 3},
		// Go's transport itself replays an idempotent request once, unseen by the library, when a reused
		// connection is closed before any answer: the first attempt after Open may reach the fake twice.
		{name: "closed connection", giveDrop: true, ops: all, want: objectstore.ErrUnavailable, wantRequests: 3, wantMore: 4},
		{
			// A HEAD has no body, so the library knows no code there: Stat sees only the status.
			name: "XMinioInvalidObjectName", giveStatus: 400, giveCode: "XMinioInvalidObjectName", ops: []string{"Get", "Put", "Delete", "List"},
			want: objectstore.ErrInvalidKey, wantRequests: 1, wantPairs: []string{"reason=Refused by the store"},
		},
		{
			name: "WeirdCode", giveStatus: 400, giveCode: "WeirdCode", ops: []string{"Get", "Put", "Delete", "List"},
			want: objectstore.ErrStorage, wantRequests: 1, wantPairs: []string{"errorCode=WeirdCode", "status=400"},
		},
		{
			name: "400 on a HEAD", giveStatus: 400, ops: []string{"Stat"},
			want: objectstore.ErrStorage, wantRequests: 1, wantPairs: []string{"status=400"},
		},
		{
			name: "NoSuchBucket after Open", giveStatus: 404, giveCode: "NoSuchBucket", ops: []string{"Put", "List"},
			want: objectstore.ErrStorage, wantRequests: 1, wantPairs: []string{"errorCode=NoSuchBucket", "status=404"},
		},
	}
	for _, tt := range tests {
		for _, c := range calls {
			if !contains(tt.ops, c.name) {
				continue
			}
			t.Run(c.name+"/"+tt.name, func(t *testing.T) {
				t.Parallel()
				f := newFakeS3(t)
				store := openFake(t, f)
				f.Intercept = func(w http.ResponseWriter, r *http.Request) bool {
					if !c.target(recordOf(r)) {
						return false
					}
					if tt.giveDrop {
						dropConnection(w)
					} else {
						writeError(w, tt.giveStatus, tt.giveCode, "A message from the store")
					}
					return true
				}

				err := c.run(context.Background(), store)

				if !fault.Is(err, tt.want) {
					t.Fatalf("%s error = %v, want %v", c.name, err, tt.want)
				}
				if tt.want != objectstore.ErrInvalidKey && fault.CodeOf(err) != tt.want {
					t.Errorf("%s error code = %v, want the outermost fault to be %v", c.name, fault.CodeOf(err), tt.want)
				}
				text := err.Error()
				head, _, _ := strings.Cut(text, ": ")
				// What the text says before the cause: ErrNotFound names the key, ErrInvalidKey the argument
				// and the reason, every other call fault the op and what the call was about.
				var wantPairs []string
				switch tt.want {
				case objectstore.ErrNotFound:
					wantPairs = []string{c.pair}
				case objectstore.ErrInvalidKey:
					wantPairs = append([]string{"argument=" + strings.Split(c.pair, "=")[0]}, tt.wantPairs...)
				default:
					wantPairs = append([]string{"op=" + c.name, c.pair}, tt.wantPairs...)
				}
				for _, pair := range wantPairs {
					if !strings.Contains(head, " "+pair) {
						t.Errorf("%s error = %q, want the pair %q", c.name, head, pair)
					}
				}
				got, most := f.Count("", c.target), max(tt.wantRequests, tt.wantMore)
				if got < tt.wantRequests || got > most {
					t.Errorf("%s made %d requests, want %d to %d", c.name, got, tt.wantRequests, most)
				}
			})
		}
	}
}

func TestErrors_DeleteOfAMissingKeyIsNil(t *testing.T) {
	t.Parallel()
	f := newFakeS3(t)
	store := openFake(t, f)
	f.Intercept = func(w http.ResponseWriter, r *http.Request) bool {
		if r.Method != http.MethodDelete {
			return false
		}
		writeError(w, http.StatusNotFound, "NoSuchKey", "The specified key does not exist.")
		return true
	}

	if err := store.Delete(context.Background(), "k"); err != nil {
		t.Errorf("Delete() error = %v, want nil for a key the store says is not there", err)
	}
}

// A body that is not S3's XML (a proxy's HTML page, which may echo the request's headers) never
// reaches the fault: minio-go would put up to 1 KiB of it in the error's text and the status line in the
// code, so the fault says the status and a fixed text instead.
func TestErrors_NonXMLAnswerIsNotQuoted(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		giveStatus int
		want       fault.Code
	}{
		{"400", http.StatusBadRequest, objectstore.ErrStorage},
		{"502", http.StatusBadGateway, objectstore.ErrUnavailable},
	}
	for _, tt := range tests {
		for _, c := range calls {
			if c.name == "Stat" {
				continue // a HEAD has no body to quote
			}
			t.Run(c.name+"/"+tt.name, func(t *testing.T) {
				t.Parallel()
				f := newFakeS3(t)
				store := openFake(t, f)
				f.Intercept = func(w http.ResponseWriter, r *http.Request) bool {
					if !c.target(recordOf(r)) {
						return false
					}
					w.Header().Set("Content-Type", "text/html")
					w.WriteHeader(tt.giveStatus)
					fmt.Fprintf(w, "<html><body>BODYTEXT bad request, headers: %s</body></html>", r.Header.Get("Authorization"))
					return true
				}

				err := c.run(context.Background(), store)

				if !fault.Is(err, tt.want) {
					t.Fatalf("%s error = %v, want %v", c.name, err, tt.want)
				}
				text := err.Error()
				head, _, _ := strings.Cut(text, ": ")
				if want := fmt.Sprintf(" status=%d", tt.giveStatus); !strings.Contains(head, want) {
					t.Errorf("%s error = %q, want the pair %q", c.name, head, want)
				}
				if strings.Contains(head, "errorCode") {
					t.Errorf("%s error = %q, want no errorCode: the answer had none", c.name, head)
				}
				for _, never := range []string{"BODYTEXT", "<html", "Credential", "Authorization", "Bad Request", "Bad Gateway", accessKeyID, secretMark} {
					for form, shown := range map[string]string{"Error()": text, "%+v": fmt.Sprintf("%+v", err)} {
						if strings.Contains(shown, never) {
							t.Errorf("%s of the %s fault shows %q", form, c.name, never)
						}
					}
				}
			})
		}
	}
}

func TestErrors_NeverHoldTheSecret(t *testing.T) {
	t.Parallel()
	answers := []struct {
		name    string
		status  int
		code    string
		message string
		drop    bool
		// echo answers with an HTML page that repeats the request's Authorization header.
		echo bool
	}{
		{"denied", 403, "SignatureDoesNotMatch", "The request signature we calculated does not match", false, false},
		{"unknown access key", 403, "InvalidAccessKeyId", "The Access Key Id you provided does not exist in our records", false, false},
		{"unavailable", 503, "SlowDown", "Reduce your request rate", false, false},
		{"other", 400, "WeirdCode", "Something else", false, false},
		{"dropped", 0, "", "", true, false},
		{"not XML, echoing the request", 400, "", "", false, true},
	}
	for _, a := range answers {
		for _, c := range calls {
			t.Run(c.name+"/"+a.name, func(t *testing.T) {
				t.Parallel()
				f := newFakeS3(t)
				store := openFake(t, f)
				f.Intercept = func(w http.ResponseWriter, r *http.Request) bool {
					if !c.target(recordOf(r)) {
						return false
					}
					if a.drop {
						dropConnection(w)
					} else {
						writeError(w, a.status, a.code, a.message)
					}
					return true
				}

				err := c.run(context.Background(), store)

				if err == nil {
					t.Fatalf("%s error = nil, want a fault", c.name)
				}
				var logs bytes.Buffer
				slog.New(slog.NewJSONHandler(&logs, nil)).Error("call failed", "error", err)
				for form, shown := range map[string]string{
					"Error()": err.Error(), "%+v": fmt.Sprintf("%+v", err), "%#v": fmt.Sprintf("%#v", err), "slog JSON": logs.String(),
				} {
					for _, never := range []string{secretMark, accessKeyID} {
						if strings.Contains(shown, never) {
							t.Errorf("%s of the %s fault shows %q", form, c.name, never)
						}
					}
				}
			})
		}
	}
}

func TestGet_ReadFailureIsAFaultOfRead(t *testing.T) {
	t.Parallel()
	f := newFakeS3(t)
	store := openFake(t, f)
	if _, err := store.Put(context.Background(), "k", strings.NewReader("0123456789"), objectstore.PutOptions{}); err != nil {
		t.Fatal(err)
	}
	// The answer promises 100 bytes, gives 10 and drops the connection.
	f.Intercept = func(w http.ResponseWriter, r *http.Request) bool {
		if !isObject(http.MethodGet)(recordOf(r)) {
			return false
		}
		w.Header().Set("Content-Length", "100")
		w.Header().Set("Content-Type", "text/plain")
		w.Header().Set("ETag", `"abc"`)
		w.Header().Set("Last-Modified", time.Now().UTC().Format(http.TimeFormat))
		_, _ = io.WriteString(w, "0123456789")
		w.(http.Flusher).Flush()
		dropConnection(w)
		return true
	}

	rc, _, err := store.Get(context.Background(), "k")
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	defer rc.Close()
	_, err = io.ReadAll(rc)

	if !fault.Is(err, objectstore.ErrUnavailable) {
		t.Fatalf("Read error = %v, want ErrUnavailable", err)
	}
	if head, _, _ := strings.Cut(err.Error(), ": "); !strings.Contains(head, " op=Read") || !strings.Contains(head, " key=k") {
		t.Errorf("Read error = %q, want the pairs op=Read and key=k", head)
	}
}

func TestGet_ReadAfterContextEnds(t *testing.T) {
	t.Parallel()
	f := newFakeS3(t)
	store := openFake(t, f)
	if _, err := store.Put(context.Background(), "k", strings.NewReader("0123456789"), objectstore.PutOptions{}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	rc, _, err := store.Get(ctx, "k")
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	defer rc.Close()

	cancel()
	_, err = rc.Read(make([]byte, 4))

	if !fault.Is(err, objectstore.ErrCanceled) {
		t.Errorf("Read after cancel error = %v, want ErrCanceled", err)
	}
	if head, _, _ := strings.Cut(fmt.Sprint(err), ": "); !strings.Contains(head, " op=Read") || !strings.Contains(head, " key=k") {
		t.Errorf("Read error = %q, want the pairs op=Read and key=k", head)
	}
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
