package email_test

import (
	"context"
	"fmt"

	"go.g3deon.com/pkgs/notify"
	"go.g3deon.com/pkgs/notify/email"
)

func Example() {
	// A local catcher stands in for the provider: Mailpit in development listens on 127.0.0.1:1025.
	srv, err := startFakeSMTP(fakeOptions{})
	if err != nil {
		panic(err)
	}
	defer srv.close()
	port := srv.port()

	sender, err := email.New(email.Config{
		Host:     "127.0.0.1",
		Port:     port,
		Security: "none",
		From:     "no-reply@example.com",
		FromName: "Example",
	})
	if err != nil {
		fmt.Println(err)
		return
	}

	_, err = sender.SendEmail(context.Background(), notify.Email{
		To:      []notify.Address{{Name: "Ana Pérez", Email: "ana@example.com"}},
		Subject: "Your sign-in code",
		Text:    "Your code is 482913.",
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println("ok")
	// Output: ok
}
