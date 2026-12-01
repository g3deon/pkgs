// Package whatsapp sends WhatsApp template messages through Meta's WhatsApp Cloud API, as a
// notify.TemplateSender. A program that depends on the port never imports this package except where
// it wires the driver, once, in its composition root.
//
// It speaks the Graph API over HTTPS with the standard library only: one POST to
// {base}/{version}/{phoneNumberID}/messages with a bearer token and a JSON body. TLS is 1.2 or
// later, there is no setting to skip verification, a redirect is never followed (so the token never
// goes to another host), and at most 64 KiB of Meta's answer is read.
//
// # Settings
//
// Config holds four settings, which config fills from the environment and the stage's file:
//
//   - Token (WHATSAPP_TOKEN): the system user's access token. It is a secret: keep it in the
//     environment or sealed in the stage file. Config and Sender print it as [redacted] with every
//     fmt verb, and Config does so for slog too.
//   - PhoneNumberID (WHATSAPP_PHONE_NUMBER_ID): the business phone number's ID, 1 to 32 digits.
//   - APIVersion (WHATSAPP_API_VERSION): the Graph API version, v27.0 by default.
//   - Timeout (WHATSAPP_TIMEOUT): the limit of one send, 15s by default.
//
// New refuses a setting that cannot work with ErrInvalidConfig, whose setting and reason pairs name
// what is wrong and never its value.
//
// # Versions
//
// Meta publishes a Graph API version every three to six months and keeps each for about two years,
// so the default moves forward with a release of this module and a program may pin another one with
// APIVersion. The default is v27.0, the newest on 2026-12-01 (released 2026-11-04).
//
// # Accepted is not delivered
//
// A nil error from SendTemplate means Meta accepted the message and the Receipt carries its ID
// ("wamid..."). Whether the person received or read it arrives later, by webhook, which is outside
// this package.
//
// # What a template may fill
//
// The body's text parameters, positional ({{1}}) or named, and the dynamic part of URL buttons: an
// authentication template's code goes in the body and in button 0. Header media and quick-reply
// payloads are not supported. Meta's own rules (how many placeholders a template has, which
// characters a parameter's name may hold) are not repeated here: Meta's refusal comes back as a fault.
//
// # Usage
//
// Build the Sender once, in the composition root, and pass it where a notify.TemplateSender is
// asked for:
//
//	sender, err := whatsapp.New(cfg.WhatsApp) // config filled it from WHATSAPP_TOKEN and the rest
//	if err != nil {
//		panic(err)
//	}
//
//	var port notify.TemplateSender = sender
//	receipt, err := port.SendTemplate(ctx, notify.Template{
//		To:       "+5215512345678",
//		Name:     "sign_in_code",
//		Language: "es_MX",
//		Body:     []notify.Parameter{{Text: "482913"}},
//		Buttons:  []notify.URLButton{{Index: 0, Text: "482913"}},
//	})
//
// Neither a logger nor a retry is built in: a failure is returned to the caller, which decides, and
// a success is the caller's event. Tests use WithBaseURL and WithRootCAs to point a Sender at an
// httptest server, and notifytest.Recorder where no HTTP is wanted at all.
//
// Runnable example: tests/units/whatsapp/example_test.go.
package whatsapp
