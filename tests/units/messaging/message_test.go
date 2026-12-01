package messaging_test

import (
	"bytes"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"testing"

	"go.g3deon.com/pkgs/messaging"
)

var generatedID = regexp.MustCompile(`^[0-9a-f]{32}$`)

func TestHeaderNames(t *testing.T) {
	t.Parallel()
	tests := []struct {
		give string
		want string
	}{
		{messaging.HeaderTopic, "x-messaging-topic"},
		{messaging.HeaderAttempt, "x-messaging-attempt"},
		{messaging.HeaderReason, "x-messaging-reason"},
		{messaging.HeaderError, "x-messaging-error"},
		{messaging.HeaderQueue, "x-messaging-queue"},
	}
	for _, tt := range tests {
		if tt.give != tt.want {
			t.Errorf("header = %q, want %q", tt.give, tt.want)
		}
	}
}

func TestPrepareMessage_FillsID(t *testing.T) {
	t.Parallel()
	give := messaging.Message{Topic: "order.paid", Body: []byte("x")}
	first, err := messaging.PrepareMessage(give)
	if err != nil {
		t.Fatalf("PrepareMessage() error = %v", err)
	}
	second, err := messaging.PrepareMessage(give)
	if err != nil {
		t.Fatalf("PrepareMessage() error = %v", err)
	}
	for _, id := range []string{first.ID, second.ID} {
		if !generatedID.MatchString(id) {
			t.Errorf("generated ID = %q, want 32 lowercase hex characters", id)
		}
	}
	if first.ID == second.ID {
		t.Errorf("two calls gave the same ID %q", first.ID)
	}
	if give.ID != "" {
		t.Errorf("the argument's ID = %q, want it untouched", give.ID)
	}
}

func TestPrepareMessage_KeepsTheGivenID(t *testing.T) {
	t.Parallel()
	got, err := messaging.PrepareMessage(messaging.Message{ID: "evt-1", Topic: "order.paid"})
	if err != nil {
		t.Fatalf("PrepareMessage() error = %v", err)
	}
	if got.ID != "evt-1" {
		t.Errorf("ID = %q, want %q", got.ID, "evt-1")
	}
}

func TestPrepareMessage_Refusals(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		give       messaging.Message
		wantField  string
		wantReason string
	}{
		{"topic empty", messaging.Message{Topic: ""}, "Topic", "empty"},
		{"topic empty segment", messaging.Message{Topic: "a..b"}, "Topic", "malformed"},
		{"topic leading dot", messaging.Message{Topic: ".a"}, "Topic", "malformed"},
		{"topic trailing dot", messaging.Message{Topic: "a."}, "Topic", "malformed"},
		{"topic with a space", messaging.Message{Topic: "a b"}, "Topic", "malformed"},
		{"topic with a star", messaging.Message{Topic: "order.*"}, "Topic", "wildcard"},
		{"topic with a hash", messaging.Message{Topic: "order.#"}, "Topic", "wildcard"},
		{"topic with a star inside a segment", messaging.Message{Topic: "order.*x"}, "Topic", "wildcard"},
		{"topic with a hash inside a segment", messaging.Message{Topic: "or#der.paid"}, "Topic", "wildcard"},
		{"topic with a wildcard and an empty segment", messaging.Message{Topic: "a..*"}, "Topic", "wildcard"},
		{"topic of 201 bytes", messaging.Message{Topic: strings.Repeat("a", 201)}, "Topic", "too long"},
		{"id of 256 bytes", messaging.Message{ID: strings.Repeat("a", 256), Topic: "a"}, "ID", "too long"},
		{"id with a space", messaging.Message{ID: "a b", Topic: "a"}, "ID", "not printable ASCII"},
		{"id with DEL", messaging.Message{ID: "\x7f", Topic: "a"}, "ID", "not printable ASCII"},
		{"id with a non-ASCII byte", messaging.Message{ID: "é", Topic: "a"}, "ID", "not printable ASCII"},
		{"body of 1048577 bytes", messaging.Message{Topic: "a", Body: make([]byte, 1048577)}, "Body", "too large"},
		{"header key empty", messaging.Message{Topic: "a", Headers: map[string]string{"": "v"}}, "Headers", "empty"},
		{"header key reserved", messaging.Message{Topic: "a", Headers: map[string]string{"x-messaging-attempt": "9"}}, "Headers", "reserved prefix"},
		{"header key reserved in capitals", messaging.Message{Topic: "a", Headers: map[string]string{"X-Messaging-Foo": "v"}}, "Headers", "reserved prefix"},
		{"header key x-death", messaging.Message{Topic: "a", Headers: map[string]string{"x-death": "v"}}, "Headers", "reserved prefix"},
		{"header key x-death in capitals", messaging.Message{Topic: "a", Headers: map[string]string{"X-Death": "v"}}, "Headers", "reserved prefix"},
		{"header key x-first-death-", messaging.Message{Topic: "a", Headers: map[string]string{"x-first-death-queue": "v"}}, "Headers", "reserved prefix"},
		{"header key x-last-death- in capitals", messaging.Message{Topic: "a", Headers: map[string]string{"X-Last-Death-Reason": "v"}}, "Headers", "reserved prefix"},
		{"header key of 256 bytes", messaging.Message{Topic: "a", Headers: map[string]string{strings.Repeat("k", 256): "v"}}, "Headers", "too long"},
		{"headers of 65537 bytes", messaging.Message{Topic: "a", Headers: map[string]string{"k": strings.Repeat("v", 65536)}}, "Headers", "too large"},
		{"headers of 65537 bytes in many keys", messaging.Message{Topic: "a", Headers: manyHeaders(65537)}, "Headers", "too large"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, err := messaging.PrepareMessage(tt.give)
			requireRefusal(t, err, messaging.ErrInvalidMessage, "field", tt.wantField, tt.wantReason)
		})
	}
}

// manyHeaders is headers whose keys and values add up to total bytes: keys of 100 bytes (an index
// padded with zeros) and values of up to 500, the last one making up the rest. total must leave
// 100 bytes or more after whole steps of 600, as 65536 and 65537 do.
func manyHeaders(total int) map[string]string {
	headers := map[string]string{}
	for i := 0; total > 0; i++ {
		key := fmt.Sprintf("%0100d", i)
		value := min(total-len(key), 500)
		headers[key] = strings.Repeat("v", value)
		total -= len(key) + value
	}
	return headers
}

func TestManyHeaders(t *testing.T) {
	t.Parallel()
	for _, total := range []int{65536, 65537} {
		sum := 0
		for k, v := range manyHeaders(total) {
			sum += len(k) + len(v)
		}
		if sum != total {
			t.Errorf("manyHeaders(%d) adds up to %d bytes", total, sum)
		}
	}
}

func TestPrepareMessage_AttemptIsReset(t *testing.T) {
	t.Parallel()
	got, err := messaging.PrepareMessage(messaging.Message{Topic: "a", Attempt: 7})
	if err != nil {
		t.Fatalf("PrepareMessage() error = %v", err)
	}
	if got.Attempt != 0 {
		t.Errorf("Attempt = %d, want 0: the broker sets it, not the caller", got.Attempt)
	}
}

func TestPrepareMessage_Accepts(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		give messaging.Message
	}{
		{"topic of 200 bytes", messaging.Message{Topic: strings.Repeat("a", 200)}},
		{"id of 255 bytes", messaging.Message{ID: strings.Repeat("~", 255), Topic: "a"}},
		{"id with every printable symbol", messaging.Message{ID: "!~#/:@", Topic: "a"}},
		{"body of 1048576 bytes", messaging.Message{Topic: "a", Body: make([]byte, 1048576)}},
		{"empty body", messaging.Message{Topic: "a"}},
		{"correlation header", messaging.Message{Topic: "a", Headers: map[string]string{"x-correlation-id": "c1"}}},
		{"header close to the reserved prefix", messaging.Message{Topic: "a", Headers: map[string]string{"x-messaging": "v", "x-message-id": "v"}}},
		{"header key x-death-like but not reserved", messaging.Message{Topic: "a", Headers: map[string]string{"x-deaths": "v", "x-death-": "v", "x-first-death": "v", "x-last-death": "v"}}},
		{"header key of 255 bytes", messaging.Message{Topic: "a", Headers: map[string]string{strings.Repeat("k", 255): "v"}}},
		{"headers of 65536 bytes", messaging.Message{Topic: "a", Headers: map[string]string{"k": strings.Repeat("v", 65535)}}},
		{"headers of 65536 bytes in many keys", messaging.Message{Topic: "a", Headers: manyHeaders(65536)}},
		{"camel case topic", messaging.Message{Topic: "user.emailUpdated"}},
		{"topic with dash and underscore", messaging.Message{Topic: "my-svc.order_paid"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := messaging.PrepareMessage(tt.give)
			if err != nil {
				t.Fatalf("PrepareMessage() error = %v", err)
			}
			if got.Topic != tt.give.Topic || !bytes.Equal(got.Body, tt.give.Body) {
				t.Errorf("PrepareMessage() = topic %q, %d body bytes; want the input's", got.Topic, len(got.Body))
			}
		})
	}
}

// A topic or a header key could hold anything a caller put there, a secret included, so a refusal
// names the field and a reason and never the value.
func TestPrepareMessage_NeverQuotesValues(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		give messaging.Message
	}{
		{"topic", messaging.Message{Topic: "s3cr3t*"}},
		{"topic malformed", messaging.Message{Topic: "s3cr3t..x"}},
		{"id", messaging.Message{ID: "s3cr3t id", Topic: "a"}},
		{"header key", messaging.Message{Topic: "a", Headers: map[string]string{"x-messaging-s3cr3t": "v"}}},
		{"header value", messaging.Message{Topic: "a", Headers: map[string]string{"": "s3cr3t"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, err := messaging.PrepareMessage(tt.give)
			if err == nil {
				t.Fatal("PrepareMessage() error = nil, want a refusal")
			}
			if strings.Contains(err.Error(), "s3cr3t") {
				t.Errorf("error text = %q, must not hold the value", err.Error())
			}
			var buf bytes.Buffer
			slog.New(slog.NewJSONHandler(&buf, nil)).Error("refused", "error", err)
			if strings.Contains(buf.String(), "s3cr3t") {
				t.Errorf("log line = %s, must not hold the value", buf.String())
			}
		})
	}
}
