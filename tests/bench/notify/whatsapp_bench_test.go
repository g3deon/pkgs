package notify_test

import (
	"context"
	"testing"

	"go.g3deon.com/pkgs/notify/whatsapp"
)

// SendTemplate goes to a TLS server on the loopback interface that answers Meta's success body
// (servers_test.go). The Sender keeps its connection between sends, as it does against Meta, so
// these numbers are a send on a warm connection: the JSON encoding, the request and the answer.

func newWhatsAppSender(b *testing.B) *whatsapp.Sender {
	b.Helper()
	fake := startGraph(b)
	s, err := whatsapp.New(whatsapp.Config{
		Token:         "bench-token",
		PhoneNumberID: "1234567890",
	}, whatsapp.WithBaseURL(fake.baseURL), whatsapp.WithRootCAs(fake.roots))
	if err != nil {
		b.Fatal(err)
	}
	return s
}

func BenchmarkSendTemplate(b *testing.B) {
	for _, tc := range []struct {
		name   string
		params int
	}{
		{"1param", 1},
		{"10params", 10},
	} {
		b.Run(tc.name, func(b *testing.B) {
			s := newWhatsAppSender(b)
			msg := templateWithParams(tc.params)
			ctx := context.Background()

			b.ReportAllocs()
			for b.Loop() {
				receipt, err := s.SendTemplate(ctx, msg)
				if err != nil {
					b.Fatal(err)
				}
				sinkReceipt = receipt
			}
		})
	}

	b.Run("parallel", func(b *testing.B) {
		s := newWhatsAppSender(b)
		msg := templateWithParams(1)
		ctx := context.Background()

		b.ReportAllocs()
		b.RunParallel(func(pb *testing.PB) {
			var size int64
			for pb.Next() {
				receipt, err := s.SendTemplate(ctx, msg)
				if err != nil {
					b.Error(err) // Fatal must not be called from a goroutine the benchmark did not start
					return
				}
				size += int64(len(receipt.ID))
			}
			sinkCount.Add(size)
		})
	})
}
