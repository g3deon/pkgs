package messaging_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"

	"go.g3deon.com/pkgs/messaging"
	"go.g3deon.com/pkgs/messaging/messagingtest"
)

func ExampleRecorder() {
	// A use case asks for a messaging.Publisher; its test gives it a Recorder and reads back what it sent.
	payOrder := func(ctx context.Context, events messaging.Publisher, orderID string) error {
		body := fmt.Sprintf(`{"orderID":%q}`, orderID)
		return events.Publish(ctx, messaging.Message{ID: "evt-1", Topic: "order.paid", Body: []byte(body)})
	}

	var events messagingtest.Recorder
	if err := payOrder(context.Background(), &events, "7"); err != nil {
		fmt.Println(err)
		return
	}
	sent := events.Messages()[0]
	fmt.Println(sent.Topic, sent.ID, string(sent.Body))
	// Output: order.paid evt-1 {"orderID":"7"}
}

func TestRecorder_Keeps(t *testing.T) {
	t.Parallel()
	var r messagingtest.Recorder
	first := messaging.Message{ID: "evt-1", Topic: "order.paid", Body: []byte("one"), Headers: map[string]string{"k": "v"}}
	second := messaging.Message{ID: "evt-2", Topic: "order.shipped", Body: []byte("two")}
	for _, msg := range []messaging.Message{first, second} {
		if err := r.Publish(context.Background(), msg); err != nil {
			t.Fatalf("Publish(%s) error = %v", msg.ID, err)
		}
	}

	got := r.Messages()
	if len(got) != 2 || got[0].ID != "evt-1" || got[1].ID != "evt-2" {
		t.Fatalf("Messages() = %+v, want evt-1 then evt-2", got)
	}
	if got[0].Topic != "order.paid" || string(got[0].Body) != "one" || got[0].Headers["k"] != "v" {
		t.Errorf("Messages()[0] = %+v, want the published fields", got[0])
	}

	// A copy: a caller changing what it got, or what it published, changes nothing the recorder kept.
	got[0].Body[0] = 'X'
	got[0].Headers["k"] = "changed"
	first.Body[1] = 'Y'
	first.Headers["k"] = "changed too"
	again := r.Messages()
	if string(again[0].Body) != "one" || again[0].Headers["k"] != "v" {
		t.Errorf("Messages()[0] after mutations = %+v, want body %q and header %q", again[0], "one", "v")
	}
}

func TestRecorder_Err(t *testing.T) {
	t.Parallel()
	errBroken := errors.New("broker is down")
	r := messagingtest.Recorder{Err: errBroken}

	err := r.Publish(context.Background(), messaging.Message{ID: "evt-1", Topic: "order.paid"})
	if !errors.Is(err, errBroken) {
		t.Fatalf("Publish() error = %v, want %v", err, errBroken)
	}
	if got := r.Messages(); len(got) != 0 {
		t.Errorf("Messages() = %+v, want nothing kept", got)
	}
}

func TestRecorder_Concurrent(t *testing.T) {
	t.Parallel()
	const publishers = 50
	var r messagingtest.Recorder
	var wg sync.WaitGroup
	for i := range publishers {
		wg.Go(func() {
			msg := messaging.Message{ID: fmt.Sprintf("evt-%d", i), Topic: "order.paid"}
			if err := r.Publish(context.Background(), msg); err != nil {
				t.Errorf("Publish(%s) error = %v", msg.ID, err)
			}
			_ = r.Messages()
		})
	}
	wg.Wait()

	got := r.Messages()
	if len(got) != publishers {
		t.Fatalf("len(Messages()) = %d, want %d", len(got), publishers)
	}
	seen := make(map[string]bool, publishers)
	for _, msg := range got {
		seen[msg.ID] = true
	}
	if len(seen) != publishers {
		t.Errorf("distinct IDs = %d, want %d", len(seen), publishers)
	}
}
