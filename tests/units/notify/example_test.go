package notify_test

import (
	"context"
	"fmt"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/notify"
	"go.g3deon.com/pkgs/notify/notifytest"
)

// sendWelcome is a use case: it depends on the port, not on SMTP.
func sendWelcome(ctx context.Context, sender notify.EmailSender, name, address string) error {
	_, err := sender.SendEmail(ctx, notify.Email{
		To:      []notify.Address{{Name: name, Email: address}},
		Subject: "Welcome",
		Text:    "Hello " + name,
	})
	return err
}

func Example() {
	var recorder notifytest.Recorder

	if err := sendWelcome(context.Background(), &recorder, "Ana", "ana@example.com"); err != nil {
		fmt.Println(err)
		return
	}

	sent := recorder.Emails()
	fmt.Println(sent[0].Subject, len(sent[0].To))
	// Output: Welcome 1
}

func Example_failWith() {
	var recorder notifytest.Recorder
	recorder.FailWith(fault.New(notify.ErrUnavailable))

	err := sendWelcome(context.Background(), &recorder, "Ana", "ana@example.com")
	fmt.Println(fault.CodeOf(err).Number())
	// Output: 91205
}
