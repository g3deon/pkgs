package whatsapp_test

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"

	"go.g3deon.com/pkgs/notify"
	"go.g3deon.com/pkgs/notify/whatsapp"
)

// Example sends a sign-in code through a local server standing in for Meta. A real program leaves
// out WithBaseURL, and config fills the Config from WHATSAPP_TOKEN and WHATSAPP_PHONE_NUMBER_ID.
func Example() {
	meta := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		io.WriteString(w, `{"messaging_product":"whatsapp","messages":[{"id":"wamid.HBgM"}]}`)
	}))
	defer meta.Close()

	sender, err := whatsapp.New(
		whatsapp.Config{Token: "EAAG-example", PhoneNumberID: "104201234567890"},
		whatsapp.WithBaseURL(meta.URL), // http is accepted for a loopback host only
	)
	if err != nil {
		panic(err)
	}

	var port notify.TemplateSender = sender
	receipt, err := port.SendTemplate(context.Background(), notify.Template{
		To:       "+5215512345678",
		Name:     "sign_in_code",
		Language: "es_MX",
		Body:     []notify.Parameter{{Text: "482913"}},
		Buttons:  []notify.URLButton{{Index: 0, Text: "482913"}},
	})
	if err != nil {
		panic(err)
	}
	fmt.Println(receipt.ID)
	// Output: wamid.HBgM
}
