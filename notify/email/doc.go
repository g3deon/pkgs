// Package email sends a notify.Email over SMTP submission (RFC 6409) to any server that speaks it:
// Postfix, Amazon SES's SMTP interface, Mailgun, Postmark, SendGrid, Gmail with an app password, or
// Mailpit in development. It targets the protocol, not a vendor, on the standard library's net/smtp,
// and a Sender satisfies notify.EmailSender.
//
// # Settings
//
// Config is the driver's section of a program's configuration: it has env, yaml, default and options
// tags, so config fills it (SMTP_HOST, SMTP_PORT, SMTP_SECURITY, SMTP_USERNAME, SMTP_PASSWORD,
// SMTP_FROM, SMTP_FROM_NAME, SMTP_HELO_NAME and SMTP_TIMEOUT). The password is a secret: it comes
// from the environment, or sealed in the stage file. A zero Port, Security, HeloName or Timeout takes
// the default: 587, starttls, localhost and 30s.
//
// New refuses a bad setting with notify.ErrInvalidConfig, whose "setting" pair names the field and
// whose "reason" pair is one of: "required", "invalid character", "out of range", "unknown mode",
// "needs TLS", "auth needs TLS", "not an address", "invalid name", "not a host name" or "negative".
// The fault never holds the value. For From and FromName it wraps the notify.ErrInvalidMessage that
// says which part of the address failed.
//
// A Config prints its password, and its username, as [redacted] when they are set (and as nothing when
// they are not) when it is printed directly or held in an exported field of a struct that is printed,
// with every fmt verb but %p; and through slog and encoding/json, which use Config's LogValue and
// MarshalJSON. Two things are not covered, because fmt cannot call a method there: a Config held in an
// unexported field, and %p on a Config value. Do not print those.
//
// A Sender prints keyed fields (host, port, security, username, password, from, heloName and timeout)
// in the shape of the WhatsApp Sender's, with the username and the password always [redacted], set or
// not, so its text does not tell whether it has credentials. It has no gaps: it keeps the credentials
// in a closure, as the WhatsApp Sender keeps its token, and the rest of its fields are not secret, so
// a Sender prints no credential with any verb, %p included, or held in an unexported field.
//
// # TLS and AUTH
//
// TLS is always on, 1.2 or later, and verifies the server's certificate against the host name. There
// is no setting to skip verification.
//
//   - starttls connects in clear, sends EHLO and requires the STARTTLS extension. Without it the send
//     stops with notify.ErrTLS and nothing else is written, not even AUTH. It is never opportunistic.
//   - tls dials TLS from the first byte, which is port 465 by custom.
//   - none sends no TLS at all, and is accepted only for a loopback host (localhost, 127.0.0.0/8, ::1)
//     with no username and no password, so a local catcher such as Mailpit works without a
//     certificate.
//
// In every mode a reply other than 250 to EHLO (the one after STARTTLS too) ends the send at stage
// "ehlo" with its status and enhanced code, and 421 is notify.ErrUnavailable: there is no fallback to
// HELO, which net/smtp would make on the same connection, because a submission server speaks ESMTP.
//
// AUTH runs only when a username is set, and only on a connection that is TLS at that moment, whatever
// the host: net/smtp's own PLAIN lets credentials through in clear to localhost, so this driver
// runs AUTH itself. It uses PLAIN when the server offers it and LOGIN otherwise; with neither the send
// fails with notify.ErrProtocol. CRAM-MD5 is never used. After a refusal the driver sends QUIT and no
// "*" (RFC 4954 allows it only in answer to a 334), so a server that never answers it cannot hold
// the failure until the deadline.
//
// # Sending
//
// Each SendEmail opens its own connection and sends one message, so a Sender holds no state and is
// safe for concurrent use. It runs the way every notify driver does: a context that has ended
// stops it before anything is dialed, notify.Email.Validate runs next, and the send is bounded by the
// earlier of the context's deadline and Timeout. There is no retry and no logger.
//
// MAIL FROM carries the message's From, or the configured one, as a bare "MAIL FROM:<address>": the
// driver never adds BODY=8BITMIME or SMTPUTF8, which net/smtp would when the server offers them, since
// the message is 7-bit ASCII. RCPT TO is sent for To and then Cc; there is no Bcc. The Receipt's ID is
// the Message-ID the driver wrote, without its angle brackets.
//
// The message is built by the driver with the standard library. An ASCII display name or subject
// that holds "=?" is encoded and never written as it is, so a mail client cannot decode it into an
// address the sender never wrote. Every address in a header is written between angle brackets, with
// no name or after one, so a local part that looks like an encoded word (RFC 2047 forbids decoding
// inside an address) never stands where a client would decode it. Every line end is CRLF, whatever
// the body held.
//
// A Text alone is sent as text/plain, an HTML alone as text/html, and both as multipart/alternative
// with the text first. Every part is UTF-8 and quoted-printable, so the message is 7-bit with lines of
// 76 characters at most, and needs neither 8BITMIME nor SMTPUTF8. A name or subject that is not ASCII
// goes as RFC 2047 encoded words, written by the driver's own Q encoder (only letters and digits stay
// as they are), and a header folds at 78 columns where it has a space to fold at, 76 when it holds an
// encoded word, and never inside a run of spaces. A line is cut at the last space at or before the
// column, and passes it only when it has none.
//
// # Failures
//
// A failure is a notify fault that holds numbers and closed words, never what the server said: an
// SMTP reply quotes addresses and usernames, so a reply is read for its code and discarded. The pairs
// are "stage" (dial, tls, greeting, ehlo, starttls, auth, mail, rcpt, data or dataEnd), "status" (the reply
// code), "enhanced" (the RFC 3463 code at the start of the reply, such as 5.1.1, when there is one),
// and for a refused recipient, and only then, "index" (0-based over To and then Cc). A cause is wrapped
// only when it is the context's error, a network error (which names the configured host and port),
// a hang-up (io.EOF or io.ErrUnexpectedEOF), or a TLS alert, record-header or ECH-rejection error,
// whose text is fixed. A certificate error is never wrapped: x509's
// errors quote the names inside the certificate, which whoever presents it chose, a line end
// included. It becomes a closed reason.
//
// What a send reads from the server is capped at 1 MiB, under the TLS layer, so a server that never
// ends a line cannot make the driver allocate without bound. A reply cut off by the cap is never
// taken for a whole one: it is "reply too long" at the stage it was read (notify.ErrMaybeSent after
// the final dot).
//
//   - 454 at starttls: notify.ErrTLS, reason "STARTTLS refused".
//   - 421 and any other 4xx: notify.ErrUnavailable.
//   - 530, 534, 535 and 538, at any stage: notify.ErrUnauthorized.
//   - Any other 5xx at rcpt: notify.ErrRecipientRefused. It is the first refused recipient, and the
//     driver sends RSET and QUIT, briefly, before it returns.
//   - Any other 5xx: notify.ErrRejected.
//   - A reply that cannot be read, or a code that fits nowhere (a 2xx where another was expected):
//     notify.ErrProtocol, reason "unparsable reply" or "unexpected reply code". Also ErrProtocol:
//     "reply too long" (more than 1 MiB without a line end), "no supported AUTH mechanism",
//     "unexpected AUTH challenge" (a 334 where a final reply was due) and "unexpected failure" (an
//     error with no type to tell it by, such as crypto/tls's "too many ignored records" after the
//     handshake: errors are told apart by type, never by text).
//   - A refused dial, a server that hangs up, or a network error: notify.ErrUnavailable, wrapping it.
//     That includes a hang-up that comes before the TLS handshake began (a server that drops instead of
//     answering STARTTLS) or after it completed (at the EHLO over TLS). So does a TLS error after the
//     handshake completed, at any later stage: a server that writes plain text where a TLS record is
//     due, or sends an alert. It wraps the error (a record-header error or an alert, whose text is
//     fixed), with the stage it happened at and no reason; after the final dot it is
//     notify.ErrMaybeSent, like any failure there.
//   - A failed handshake (a server's alert, a record that is not TLS, a hang-up during it):
//     notify.ErrTLS, reason "handshake failed", at stage "tls" when the connection is TLS from the
//     first byte and at "starttls" after the server's 220 to STARTTLS, and only while the handshake
//     is under way. A certificate that does not verify is notify.ErrTLS with the reason "certificate name
//     mismatch", "unknown authority" or "certificate invalid", and no cause. "STARTTLS not offered" and
//     "auth needs TLS" are its other reasons.
//
// A reply always wins over the context, because it is an answer. Without one, a context that has
// ended wins over the I/O error that stopped the connection: notify.ErrTimeout (wrapping
// context.DeadlineExceeded) when either deadline passed, and notify.ErrCanceled (wrapping
// context.Canceled) when the caller canceled, both with the stage.
//
// From the final dot of DATA until the server answers, the outcome is unknown: a stall, a
// cancellation, a hang-up or an unreadable answer is notify.ErrMaybeSent with stage "dataEnd", never
// ErrTimeout, ErrCanceled or ErrUnavailable. Do not retry it unless sending twice is harmless (a
// second sign-in code, say). A 250 is a success, and a 4xx or 5xx there is a definite failure; any
// other reply there (a 2xx other than 250, a 3xx, one that cannot be read, or one longer than the
// cap) says nothing of whether the message was taken, so it is notify.ErrMaybeSent too. The
// body is flushed before the terminator, so a server that stops reading while the body is written
// ends at stage "data" with ErrTimeout: nothing was handed over.
//
// # Usage
//
// A program makes one Sender at startup and hands it to its infrastructure as a notify.EmailSender.
// The example is tests/units/email/example_test.go, which starts a local server where a program
// would name its provider.
//
//	sender, err := email.New(email.Config{
//		Host:     "127.0.0.1",
//		Port:     port,
//		Security: "none",
//		From:     "no-reply@example.com",
//		FromName: "Example",
//	})
//	if err != nil {
//		fmt.Println(err)
//		return
//	}
//
//	_, err = sender.SendEmail(context.Background(), notify.Email{
//		To:      []notify.Address{{Name: "Ana Pérez", Email: "ana@example.com"}},
//		Subject: "Your sign-in code",
//		Text:    "Your code is 482913.",
//	})
//	if err != nil {
//		fmt.Println(err)
//		return
//	}
//	fmt.Println("ok")
//	// Output: ok
package email
