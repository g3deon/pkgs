package s3_test

import (
	"bytes"
	"crypto/md5"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	fakeBucket = "uploads"
	// maxRecordedBody bounds what the fake keeps of a request's body for the tests that look at it.
	maxRecordedBody = 64 << 10
)

// request is what the fake saw of one HTTP request.
type request struct {
	Method string
	Path   string // decoded
	Query  url.Values
	Header http.Header
	Body   []byte // at most maxRecordedBody bytes
}

// fakeObject is a stored object.
type fakeObject struct {
	data        []byte
	contentType string
	etag        string
	modified    time.Time
}

type fakeUpload struct {
	key         string
	contentType string
	parts       map[int][]byte
}

// fakeS3 speaks the part of the S3 protocol the driver uses, path style, on an httptest.Server: the
// bucket's HEAD, an object's PUT, GET, HEAD and DELETE, ListObjectsV2 in pages of two keys, and
// multipart uploads. It records every request. Intercept, set before the first request, lets a test
// answer a request its own way.
type fakeS3 struct {
	URL string

	// Intercept sees every request first and reports whether it answered.
	Intercept func(w http.ResponseWriter, r *http.Request) bool

	mu       sync.Mutex
	objects  map[string]*fakeObject
	uploads  map[string]*fakeUpload
	requests []request
	aborted  int
	nextID   int
}

func newFakeS3(t *testing.T) *fakeS3 {
	t.Helper()
	f := &fakeS3{objects: map[string]*fakeObject{}, uploads: map[string]*fakeUpload{}}
	srv := httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(srv.Close)
	f.URL = srv.URL
	return f
}

// Host is the fake's host and port.
func (f *fakeS3) Host() string {
	u, _ := url.Parse(f.URL)
	return u.Host
}

// Requests is a copy of what the fake has seen so far.
func (f *fakeS3) Requests() []request {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.requests)
}

// Count is how many requests have this method ("" for any) and match.
func (f *fakeS3) Count(method string, match func(request) bool) int {
	n := 0
	for _, r := range f.Requests() {
		if (method == "" || r.Method == method) && (match == nil || match(r)) {
			n++
		}
	}
	return n
}

// Aborted is how many multipart uploads were aborted.
func (f *fakeS3) Aborted() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.aborted
}

// Stored is the object under key, or nil.
func (f *fakeS3) Stored(key string) *fakeObject {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.objects[key]
}

// Open uploads that were started and neither completed nor aborted.
func (f *fakeS3) OpenUploads() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.uploads)
}

func (f *fakeS3) serve(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	// An upload over plain HTTP may be signed chunk by chunk (aws-chunked); the fake stores the bytes.
	if strings.HasPrefix(r.Header.Get("X-Amz-Content-Sha256"), "STREAMING-") {
		body = decodeChunked(body)
	}
	f.mu.Lock()
	rec := request{Method: r.Method, Path: r.URL.Path, Query: r.URL.Query(), Header: r.Header.Clone()}
	rec.Body = body[:min(len(body), maxRecordedBody)]
	f.requests = append(f.requests, rec)
	f.mu.Unlock()
	r.Body = io.NopCloser(bytes.NewReader(body))

	if f.Intercept != nil && f.Intercept(w, r) {
		return
	}
	bucket, key, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
	switch {
	case bucket != fakeBucket:
		writeError(w, http.StatusNotFound, "NoSuchBucket", "The specified bucket does not exist")
	case key == "":
		f.serveBucket(w, r)
	default:
		f.serveObject(w, r, key, body)
	}
}

func (f *fakeS3) serveBucket(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	switch {
	case r.Method == http.MethodHead:
		w.WriteHeader(http.StatusOK)
	case r.Method == http.MethodGet && q.Get("list-type") == "2":
		f.list(w, q)
	default:
		writeError(w, http.StatusNotImplemented, "NotImplemented", "not in the fake")
	}
}

const listPageSize = 2

type listResult struct {
	XMLName               xml.Name `xml:"ListBucketResult"`
	Name                  string
	Prefix                string
	KeyCount              int
	MaxKeys               int
	EncodingType          string
	IsTruncated           bool
	NextContinuationToken string `xml:",omitempty"`
	Contents              []listEntry
}

type listEntry struct {
	Key          string
	LastModified string
	ETag         string
	Size         int
	StorageClass string
}

func (f *fakeS3) list(w http.ResponseWriter, q url.Values) {
	prefix, token := q.Get("prefix"), q.Get("continuation-token")
	f.mu.Lock()
	var keys []string
	for k := range f.objects {
		// The token is the last key of the previous page.
		if strings.HasPrefix(k, prefix) && k > token {
			keys = append(keys, k)
		}
	}
	slices.Sort(keys)
	res := listResult{Name: fakeBucket, Prefix: prefix, MaxKeys: 1000, EncodingType: q.Get("encoding-type")}
	if len(keys) > listPageSize {
		keys = keys[:listPageSize]
		res.IsTruncated = true
		res.NextContinuationToken = keys[len(keys)-1]
	}
	for _, k := range keys {
		o := f.objects[k]
		name := k
		if res.EncodingType == "url" {
			name = url.QueryEscape(k)
		}
		res.Contents = append(res.Contents, listEntry{
			Key: name, LastModified: o.modified.Format("2006-01-02T15:04:05.000Z"),
			ETag: `"` + o.etag + `"`, Size: len(o.data), StorageClass: "STANDARD",
		})
	}
	f.mu.Unlock()
	res.KeyCount = len(res.Contents)
	w.Header().Set("Content-Type", "application/xml")
	_, _ = io.WriteString(w, xml.Header)
	_ = xml.NewEncoder(w).Encode(res)
}

func (f *fakeS3) serveObject(w http.ResponseWriter, r *http.Request, key string, body []byte) {
	q := r.URL.Query()
	switch {
	case r.Method == http.MethodPost && q.Has("uploads"):
		f.initiate(w, key, r.Header.Get("Content-Type"))
	case r.Method == http.MethodPut && q.Has("uploadId"):
		f.putPart(w, q, body)
	case r.Method == http.MethodPost && q.Has("uploadId"):
		f.complete(w, key, q.Get("uploadId"), body)
	case r.Method == http.MethodDelete && q.Has("uploadId"):
		f.abort(w, q.Get("uploadId"))
	case r.Method == http.MethodPut:
		f.put(w, key, r.Header.Get("Content-Type"), body)
	case r.Method == http.MethodGet || r.Method == http.MethodHead:
		f.get(w, r, key)
	case r.Method == http.MethodDelete:
		f.mu.Lock()
		delete(f.objects, key)
		f.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	default:
		writeError(w, http.StatusNotImplemented, "NotImplemented", "not in the fake")
	}
}

func (f *fakeS3) store(key, contentType string, data []byte) string {
	sum := md5.Sum(data)
	etag := hex.EncodeToString(sum[:])
	f.mu.Lock()
	f.objects[key] = &fakeObject{data: data, contentType: contentType, etag: etag, modified: time.Now().UTC().Truncate(time.Second).Add(123 * time.Millisecond)}
	f.mu.Unlock()
	return etag
}

func (f *fakeS3) put(w http.ResponseWriter, key, contentType string, body []byte) {
	w.Header().Set("ETag", `"`+f.store(key, contentType, body)+`"`)
	w.WriteHeader(http.StatusOK)
}

func (f *fakeS3) get(w http.ResponseWriter, r *http.Request, key string) {
	f.mu.Lock()
	o := f.objects[key]
	f.mu.Unlock()
	if o == nil {
		if r.Method == http.MethodHead {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		writeError(w, http.StatusNotFound, "NoSuchKey", "The specified key does not exist.")
		return
	}
	w.Header().Set("Content-Type", o.contentType)
	w.Header().Set("ETag", `"`+o.etag+`"`)
	http.ServeContent(w, r, "", o.modified, bytes.NewReader(o.data))
}

func (f *fakeS3) initiate(w http.ResponseWriter, key, contentType string) {
	f.mu.Lock()
	f.nextID++
	id := "upload-" + strconv.Itoa(f.nextID)
	f.uploads[id] = &fakeUpload{key: key, contentType: contentType, parts: map[int][]byte{}}
	f.mu.Unlock()
	w.Header().Set("Content-Type", "application/xml")
	fmt.Fprintf(w, `<?xml version="1.0" encoding="UTF-8"?><InitiateMultipartUploadResult><Bucket>%s</Bucket><Key>%s</Key><UploadId>%s</UploadId></InitiateMultipartUploadResult>`,
		fakeBucket, xmlEscape(key), id)
}

func (f *fakeS3) putPart(w http.ResponseWriter, q url.Values, body []byte) {
	n, _ := strconv.Atoi(q.Get("partNumber"))
	f.mu.Lock()
	up := f.uploads[q.Get("uploadId")]
	if up != nil {
		up.parts[n] = body
	}
	f.mu.Unlock()
	if up == nil {
		writeError(w, http.StatusNotFound, "NoSuchUpload", "The specified upload does not exist.")
		return
	}
	sum := md5.Sum(body)
	w.Header().Set("ETag", `"`+hex.EncodeToString(sum[:])+`"`)
	w.WriteHeader(http.StatusOK)
}

func (f *fakeS3) complete(w http.ResponseWriter, key, id string, body []byte) {
	var req struct {
		Parts []struct {
			PartNumber int
		} `xml:"Part"`
	}
	if err := xml.Unmarshal(body, &req); err != nil {
		writeError(w, http.StatusBadRequest, "MalformedXML", "bad complete request")
		return
	}
	f.mu.Lock()
	up := f.uploads[id]
	if up == nil {
		f.mu.Unlock()
		writeError(w, http.StatusNotFound, "NoSuchUpload", "The specified upload does not exist.")
		return
	}
	var data []byte
	for _, p := range req.Parts {
		data = append(data, up.parts[p.PartNumber]...)
	}
	delete(f.uploads, id)
	f.mu.Unlock()
	etag := f.store(key, up.contentType, data) + "-" + strconv.Itoa(len(req.Parts))
	w.Header().Set("Content-Type", "application/xml")
	fmt.Fprintf(w, `<?xml version="1.0" encoding="UTF-8"?><CompleteMultipartUploadResult><Bucket>%s</Bucket><Key>%s</Key><ETag>"%s"</ETag></CompleteMultipartUploadResult>`,
		fakeBucket, xmlEscape(key), etag)
}

func (f *fakeS3) abort(w http.ResponseWriter, id string) {
	f.mu.Lock()
	_, ok := f.uploads[id]
	delete(f.uploads, id)
	if ok {
		f.aborted++
	}
	f.mu.Unlock()
	w.WriteHeader(http.StatusNoContent)
}

// writeError answers with an S3 XML error.
func writeError(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(status)
	fmt.Fprintf(w, `<?xml version="1.0" encoding="UTF-8"?><Error><Code>%s</Code><Message>%s</Message><AWSAccessKeyId>%s</AWSAccessKeyId><RequestId>fake</RequestId></Error>`, code, message, accessKeyID)
}

// dropConnection closes the connection without an answer.
func dropConnection(w http.ResponseWriter) {
	conn, _, err := w.(http.Hijacker).Hijack()
	if err == nil {
		_ = conn.Close()
	}
}

func xmlEscape(s string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

// decodeChunked reads an aws-chunked body: "<hex size>;chunk-signature=...\r\n<bytes>\r\n" ... and a
// final empty chunk.
func decodeChunked(raw []byte) []byte {
	var out []byte
	for len(raw) > 0 {
		line, rest, ok := bytes.Cut(raw, []byte("\r\n"))
		if !ok {
			break
		}
		sizeText, _, _ := strings.Cut(string(line), ";")
		size, err := strconv.ParseInt(sizeText, 16, 64)
		if err != nil || size == 0 || int(size) > len(rest) {
			break
		}
		out = append(out, rest[:size]...)
		raw = rest[size:]
		raw = bytes.TrimPrefix(raw, []byte("\r\n"))
	}
	return out
}
