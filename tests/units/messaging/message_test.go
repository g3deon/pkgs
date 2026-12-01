package messaging_test

import (
	"bytes"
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
		{"topic of 201 bytes", messaging.Message{Topic: strings.Repeat("a", 201)}, "Topic", "too long"},
		{"id of 256 bytes", messaging.Message{ID: strings.Repeat("a", 256), Topic: "a"}, "ID", "too long"},
		{"id with a space", messaging.Message{ID: "a b", Topic: "a"}, "ID", "not printable ASCII"},
		{"id with DEL", messaging.Message{ID: "\x7f", Topic: "a"}, "ID", "not printable ASCII"},
		{"id with a non-ASCII byte", messaging.Message{ID: "é", Topic: "a"}, "ID", "not printable ASCII"},
		{"body of 1048577 bytes", messaging.Message{Topic: "a", Body: make([]byte, 1048577)}, "Body", "too large"},
		{"header key empty", messaging.Message{Topic: "a", Headers: map[string]string{"": "v"}}, "Headers", "empty"},
		{"header key reserved", messaging.Message{Topic: "a", Headers: map[string]string{"x-messaging-attempt": "9"}}, "Headers", "reserved prefix"},
		{"header key reserved in capitals", messaging.Message{Topic: "a", Headers: map[string]string{"X-Messaging-Foo": "v"}}, "Headers", "reserved prefix"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, err := messaging.PrepareMessage(tt.give)
			requireRefusal(t, err, messaging.ErrInvalidMessage, "field", tt.wantField, tt.wantReason)
		})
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
