package notify

import "context"

// Address is a mailbox: an optional display name and an ASCII address local@domain.
type Address struct {
	Name  string // "Ana Pérez"; encoded per RFC 2047 when needed
	Email string // "ana@example.com"
}

// Email is one message. From is optional: zero means the driver's configured sender.
type Email struct {
	From    Address
	To      []Address // at least one
	Cc      []Address
	ReplyTo Address // zero: none
	Subject string
	Text    string // text/plain; Text, HTML or both
	HTML    string // text/html; with Text, multipart/alternative
}

// Template is one WhatsApp template message.
type Template struct {
	To       string      // recipient in E.164: "+5215512345678"
	Name     string      // the approved template's name
	Language string      // the template's language code: "es_MX", "en_US"
	Body     []Parameter // the body's text parameters, in order
	Buttons  []URLButton // dynamic parts of URL buttons
}

// Parameter fills one body variable: positional ({{1}}) when Name is empty, named otherwise. All
// the parameters of a template are positional, or all are named.
type Parameter struct {
	Name string
	Text string
}

// URLButton fills the dynamic suffix of the URL button at Index (0-based). An authentication
// template's code goes here, at index 0, and also in Body.
type URLButton struct {
	Index int
	Text  string
}

// Receipt identifies a sent message to its provider: the Message-ID the email driver wrote (without
// angle brackets), or the WhatsApp message ID ("wamid..."). It is not personal data, so a program
// may log it.
type Receipt struct {
	ID string
}

// EmailSender sends one email. Two narrow ports instead of one Send(Message): a program depends on
// exactly the channel it uses, and a driver can never be handed a message it cannot send.
type EmailSender interface {
	SendEmail(ctx context.Context, msg Email) (Receipt, error)
}

// TemplateSender sends one WhatsApp template message.
type TemplateSender interface {
	SendTemplate(ctx context.Context, msg Template) (Receipt, error)
}
