// Package whatsapp sends WhatsApp template messages through Meta's WhatsApp Cloud API, as a
// notify.TemplateSender. A program that depends on the port never imports this package except where
// it wires the driver, once, in its composition root.
//
// It speaks the Graph API over HTTPS with the standard library only: one POST to
// {base}/{version}/{phoneNumberID}/messages with a bearer token and a JSON body. TLS is 1.2 or
// later, there is no setting to skip verification, a redirect is never followed (so the token never
// goes to another host), and at most 64 KiB of Meta's answer is read: of its headers and of its body, each.
//
// # Settings
//
// Config holds four settings, which config fills from the environment and the stage's file:
//
//   - Token (WHATSAPP_TOKEN): the system user's access token. It is a secret: keep it in the
//     environment or sealed in the stage file. Sender prints no token with any fmt verb, in any
//     position. Config prints it as [redacted] with every fmt verb when it is a value, a pointer or
//     an exported field, and through slog and encoding/json, which cover a configuration struct
//     that is logged or marshaled. Two cases are beyond it, because fmt never calls Config's Format
//     there: %p of a Config value and a Config held in an unexported field. Keep a Config out of
//     both.
//   - PhoneNumberID (WHATSAPP_PHONE_NUMBER_ID): the business phone number's ID, 1 to 32 digits.
//   - APIVersion (WHATSAPP_API_VERSION): the Graph API version, v27.0 by default.
//   - Timeout (WHATSAPP_TIMEOUT): the limit of one send, 15s by default.
//
// New refuses a setting that cannot work with ErrInvalidConfig, whose "setting" pair is Token,
// PhoneNumberID, APIVersion, Timeout or BaseURL (the WithBaseURL option) and whose "reason" pair is
// one of: required, not visible ASCII, not 1 to 32 digits, not a version, negative, not a URL,
// scheme must be https, no host, credentials, query or fragment, or needs https. The value is
// never in the fault.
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
// # Failures
//
// Every failure is a fault of module 912 (see package notify); none holds a phone number, a token, a
// parameter or any text of Meta's answer, which can quote them. The pairs are numbers and closed
// words, and a failure is returned as it is: nothing is retried and nothing is logged here.
//
// Meta's answer. Any status other than 2xx carries the pairs status (HTTP), metaCode and fbtraceID,
// and no stage. Only error.code and error.fbtrace_id are read; fbtraceID is kept when it is 1 to 64
// bytes of [A-Za-z0-9_-], so Meta's support can find the request. Meta says to handle an error by
// its code, so a known code decides before the status does:
//
//   - 0, 190, 3, 10, 200 to 299 and 131005: ErrUnauthorized (token invalid or expired, permission
//     missing)
//   - 4, 80007, 130429, 131048 and 131056: ErrRateLimited (app, account, throughput, spam-rate or
//     per-recipient limits)
//   - 2, 133004, 131000, 131016 and 131057: ErrUnavailable (downtime or overload, server or service
//     temporarily unavailable, unknown failure to retry, maintenance; each is temporary on Meta's
//     page)
//   - 131021 and 131026: ErrRecipientRefused (the recipient is the sender, or cannot receive it)
//   - any other code: ErrRejected (parameters, template, account or policy)
//
// When the body has no usable code (it is not JSON, has no error.code, or is over 64 KiB), the HTTP
// status decides: 401 and 403 are ErrUnauthorized, 429 ErrRateLimited, 5xx ErrUnavailable and any
// other 4xx ErrRejected. A 3xx is ErrProtocol with reason "redirect" and is never followed; a 2xx
// whose body is over 64 KiB, is not JSON, or has no usable messages[0].id is ErrProtocol with status
// and reason "response too large", "not JSON", "no message ID" or "bad message ID". A status below
// 200 or over 599 is ErrProtocol with its number and reason "unexpected status". The one other
// ErrProtocol is stage=request with reason "encode", for a request body that cannot be written.
//
// No answer. The pair stage tells how far the request got:
//
//   - stage=request, before any byte of the request's headers was written (connecting, TLS):
//     ErrCanceled or ErrTimeout when the context ended (they wrap its error), ErrTLS with reason
//     "certificate name mismatch", "unknown authority", "certificate invalid" (the server's
//     certificate was refused) or "handshake failed", ErrTimeout for a timer of the connection's own, and
//     ErrUnavailable with reason "connection failed" otherwise.
//   - stage=response, once the headers were written: ErrMaybeSent, whatever stopped the wait (a
//     timeout, a cancellation or a dropped connection). Meta may have the message, since under HTTP/2
//     the body can reach it after the call returned, so it is never ErrTimeout, ErrCanceled or
//     ErrUnavailable, and a caller retries it only when a second message is harmless. A 2xx whose
//     body breaks off is the same: the message was accepted and its ID is lost. So is an answer whose
//     headers are over 64 KiB: it is an answer that cannot be read, the same as one that breaks off,
//     and the fault says reason "connection broken".
//
// What a fault wraps is a closed list: the context's errors, a failed dial, a TLS alert, a TLS record
// header error, a system error number, the end of a stream and http.ErrSchemeMismatch. Anything else net/http reports (its
// text can quote what the server wrote) is dropped, and the fault says reason "connection broken" or
// "connection failed" instead. A certificate error is never wrapped, nor is an error around one: an
// x509 error quotes the certificate's DNS names and its authority's name, text, newlines included,
// that whoever presents the certificate (an on-path attacker, a corporate proxy) chooses, so the
// fault holds only the closed reason. The dial and the TLS handshake are bounded by Timeout too:
// when the caller's context ends first, SendTemplate returns at once with ErrCanceled or ErrTimeout,
// and the socket of a stalled dial or handshake is closed later, by the transport's own timers:
// net/http runs the dial apart from the request's context, the dial is bounded by Timeout and the
// handshake by Timeout again from its start, so at worst twice Timeout after the send began. That
// holds with no proxy. A proxy from the environment adds its own: net/http gives an HTTP CONNECT
// exchange up to a minute (after a TLS handshake to an https:// proxy, bounded by Timeout too), and
// sets no limit on a SOCKS5 proxy's handshake, so a stalled SOCKS5 proxy keeps its socket until it
// hangs up (the send itself still returns at its deadline).
//
// A context that had ended before the call gives ErrCanceled or ErrTimeout with no stage, and
// nothing is dialed.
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
//	sender, err := whatsapp.New(
//		whatsapp.Config{Token: "EAAG-example", PhoneNumberID: "104201234567890"},
//		whatsapp.WithBaseURL(meta.URL), // tests only: http is accepted for a loopback host only
//	)
//	if err != nil {
//		panic(err)
//	}
//
//	var port notify.TemplateSender = sender
//	receipt, err := port.SendTemplate(context.Background(), notify.Template{
//		To:       "+5215512345678",
//		Name:     "sign_in_code",
//		Language: "es_MX",
//		Body:     []notify.Parameter{{Text: "482913"}},
//		Buttons:  []notify.URLButton{{Index: 0, Text: "482913"}},
//	})
//	if err != nil {
//		panic(err)
//	}
//	fmt.Println(receipt.ID)
//	// Output: wamid.HBgM
//
// A real program leaves out WithBaseURL and lets config fill the Config. Neither a logger nor a
// retry is built in: a failure is returned to the caller, which decides, and a success is the
// caller's event. Tests use WithBaseURL and WithRootCAs to point a Sender at an httptest server, and
// notifytest.Recorder where no HTTP is wanted at all.
//
// Runnable example: tests/units/whatsapp/example_test.go.
//
// # Sources
//
// Read on 2026-12-01:
//
//   - Graph API changelog: https://developers.facebook.com/docs/graph-api/changelog
//   - Send messages: https://developers.facebook.com/documentation/business-messaging/whatsapp/messages/send-messages.md
//   - Templates overview: https://developers.facebook.com/documentation/business-messaging/whatsapp/templates/overview.md
//   - Copy-code authentication templates: https://developers.facebook.com/documentation/business-messaging/whatsapp/templates/authentication-templates/copy-code-button-authentication-templates.md
//   - Cloud API error codes: https://developers.facebook.com/docs/whatsapp/cloud-api/support/error-codes
package whatsapp
