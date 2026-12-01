package notify_test

import (
	"context"
	"strings"
	"testing"

	"go.g3deon.com/pkgs/notify"
	"go.g3deon.com/pkgs/notify/email"
)

// SendEmail goes to an SMTP server on the loopback interface that accepts everything and discards
// the data (servers_test.go). "none" is the protocol and the MIME encoding with no TLS; "starttls"
// adds the handshake that every send pays because a Sender opens one connection per send, which is
// the number a connection pool would save. "small" is one recipient and a short text; "64KiB" is a
// text and an HTML body of 32 KiB each with non-ASCII characters, so the quoted-printable or base64
// encoding is part of the cost.

// bigEmail has a text and an HTML body of 32 KiB each, written in Spanish.
func bigEmail() notify.Email {
	text := spanish(32<<10, "Ñandú cruzó el río en la mañana, sin prisa y sin pausa: ¿qué más pedir?\n")
	html := "<p>" + spanish(32<<10-len("<p>"), "<b>Confirmación</b> de tu pedido número 4521, está en camino.<br>\n") + "</p>"
	return notify.Email{
		To:      []notify.Address{{Name: "José Núñez", Email: "jose@example.com"}},
		Subject: "Confirmación de tu pedido",
		Text:    text,
		HTML:    html,
	}
}

// spanish repeats line up to n bytes, cutting at a character boundary and at a line end where the
// text allows, so the result is valid UTF-8 of at most n bytes.
func spanish(n int, line string) string {
	out := strings.Repeat(line, n/len(line)+1)[:n]
	for len(out) > 0 && out[len(out)-1] != '\n' && out[len(out)-1] != '>' {
		out = out[:len(out)-1] // a cut inside a multi-byte character, or mid-line
	}
	return out
}

func newEmailSender(b *testing.B, security string) *email.Sender {
	b.Helper()
	fake := startSMTP(b, security == "starttls")
	var opts []email.Option
	if fake.roots != nil {
		opts = append(opts, email.WithRootCAs(fake.roots))
	}
	s, err := email.New(email.Config{
		Host:     fake.host,
		Port:     fake.port,
		Security: security,
		From:     "noreply@example.com",
		FromName: "Bench",
	}, opts...)
	if err != nil {
		b.Fatal(err)
	}
	return s
}

func BenchmarkSendEmail(b *testing.B) {
	for _, security := range []string{"none", "starttls"} {
		for _, tc := range []struct {
			name string
			msg  notify.Email
		}{
			{"small", smallEmail()},
			{"64KiB", bigEmail()},
		} {
			b.Run(security+"/"+tc.name, func(b *testing.B) {
				s := newEmailSender(b, security)
				ctx := context.Background()

				b.ReportAllocs()
				for b.Loop() {
					receipt, err := s.SendEmail(ctx, tc.msg)
					if err != nil {
						b.Fatal(err)
					}
					sinkReceipt = receipt
				}
			})
		}
	}
}
