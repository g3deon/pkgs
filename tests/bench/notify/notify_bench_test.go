package notify_test

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"

	"go.g3deon.com/pkgs/notify"
	"go.g3deon.com/pkgs/notify/notifytest"
)

// These benchmarks measure the package's own public API on its hot paths, so a later change can be
// compared with them: the validation every send starts with (a message with one recipient and a
// message at every limit), and the Recorder, the sender a program's tests use. There are no
// candidate libraries, so no gates. The drivers' benchmarks are in email_bench_test.go and
// whatsapp_bench_test.go; every server they use listens on the loopback interface and answers
// success, so nothing leaves the machine and nothing is sent to a person.

// resetEvery is how many sends a Recorder keeps before a benchmark empties it, so its memory stays
// flat however many iterations the framework asks for.
const resetEvery = 4096

// Results go to package-level variables so the compiler cannot drop the calls. The parallel
// benchmarks add to sinkCount, since goroutines must not write one plain variable.
var (
	sinkReceipt notify.Receipt
	sinkError   error
	sinkCount   atomic.Int64
)

// smallEmail is what most programs send: one recipient, a short text.
func smallEmail() notify.Email {
	return notify.Email{
		To:      []notify.Address{{Name: "Ana Pérez", Email: "ana@example.com"}},
		Subject: "Your verification code",
		Text:    "Your code is 123456. It expires in ten minutes.\n",
	}
}

// limitsEmail is the largest message Validate accepts: 50 recipients between To and Cc (each at 254
// bytes with a 64-byte local part and a 256-byte name), a 512-byte subject and 1 MiB bodies.
func limitsEmail() notify.Email {
	domain := strings.Repeat("b", 63) + "." + strings.Repeat("b", 63) + "." + strings.Repeat("b", 61)
	address := func(i int) notify.Address {
		return notify.Address{Name: strings.Repeat("N", 256), Email: fmt.Sprintf("%064d@%s", i, domain)}
	}
	var to, cc []notify.Address
	for i := range 30 {
		to = append(to, address(i))
	}
	for i := 30; i < 50; i++ {
		cc = append(cc, address(i))
	}
	return notify.Email{
		From:    address(50),
		To:      to,
		Cc:      cc,
		ReplyTo: address(51),
		Subject: strings.Repeat("S", 512),
		Text:    ascii(1 << 20),
		HTML:    "<p>" + ascii(1<<20-len("<p>")),
	}
}

// ascii returns n bytes of lines of plain text.
func ascii(n int) string {
	const line = "The quick brown fox jumps over the lazy dog.\n"
	return strings.Repeat(line, n/len(line)+1)[:n]
}

// smallTemplate is a template with one body parameter.
func smallTemplate() notify.Template {
	return templateWithParams(1)
}

// templateWithParams is a template whose body has n positional parameters of a short text.
func templateWithParams(n int) notify.Template {
	body := make([]notify.Parameter, n)
	for i := range body {
		body[i] = notify.Parameter{Text: fmt.Sprintf("value %d", i+1)}
	}
	return notify.Template{To: "+5215512345678", Name: "order_confirmation", Language: "es_MX", Body: body}
}

// limitsTemplate is the largest template Validate accepts: a 512-byte name, a 32-byte language, 100
// named parameters of 4096 bytes and 10 buttons of 2048.
func limitsTemplate() notify.Template {
	body := make([]notify.Parameter, 100)
	for i := range body {
		body[i] = notify.Parameter{Name: fmt.Sprintf("p%062d", i), Text: strings.Repeat("v", 4096)}
	}
	buttons := make([]notify.URLButton, 10)
	for i := range buttons {
		buttons[i] = notify.URLButton{Index: i, Text: strings.Repeat("b", 2048)}
	}
	return notify.Template{
		To:       "+123456789012345",
		Name:     strings.Repeat("n", 512),
		Language: strings.Repeat("l", 32),
		Body:     body,
		Buttons:  buttons,
	}
}

func BenchmarkEmailValidate(b *testing.B) {
	for _, tc := range []struct {
		name string
		msg  notify.Email
	}{
		{"small", smallEmail()},
		{"limits", limitsEmail()},
	} {
		b.Run(tc.name, func(b *testing.B) {
			if err := tc.msg.Validate(); err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			for b.Loop() {
				sinkError = tc.msg.Validate()
			}
		})
	}
}

func BenchmarkTemplateValidate(b *testing.B) {
	for _, tc := range []struct {
		name string
		msg  notify.Template
	}{
		{"small", smallTemplate()},
		{"limits", limitsTemplate()},
	} {
		b.Run(tc.name, func(b *testing.B) {
			if err := tc.msg.Validate(); err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			for b.Loop() {
				sinkError = tc.msg.Validate()
			}
		})
	}
}

func BenchmarkRecorderSendEmail(b *testing.B) {
	var r notifytest.Recorder
	msg := smallEmail()
	ctx := context.Background()

	b.ReportAllocs()
	sent := 0
	for b.Loop() {
		receipt, err := r.SendEmail(ctx, msg)
		if err != nil {
			b.Fatal(err)
		}
		sinkReceipt = receipt
		if sent++; sent%resetEvery == 0 {
			b.StopTimer()
			r.Reset()
			b.StartTimer()
		}
	}
}

// The timer cannot be stopped from one goroutine of many, so here the goroutine that makes the
// 4096th send empties the Recorder inside the measurement: a Reset drops two slice headers, and the
// cost of the memory it frees falls on the run, as it does in the serial benchmark.
func BenchmarkRecorderSendEmail_parallel(b *testing.B) {
	var r notifytest.Recorder
	msg := smallEmail()
	ctx := context.Background()
	var sent atomic.Int64

	b.ReportAllocs()
	b.RunParallel(func(pb *testing.PB) {
		var size int64
		for pb.Next() {
			receipt, err := r.SendEmail(ctx, msg)
			if err != nil {
				b.Error(err) // Fatal must not be called from a goroutine the benchmark did not start
				return
			}
			size += int64(len(receipt.ID))
			if sent.Add(1)%resetEvery == 0 {
				r.Reset()
			}
		}
		sinkCount.Add(size)
	})
}
