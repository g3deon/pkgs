# notify: design

Status: built 2026-12-01 on the recommended defaults; the six points below were ruled by the lead engineer on the founder's delegation, 2026-12-06: each stands on its default.

## Open for the founder

The build follows the default given for each point. If the founder changes one, the change is
limited to what that point names.

1. **The SMTP library.**
   - (a) The standard library's `net/smtp`. It is frozen, and it gives the protocol's skeleton:
     the client with EHLO (`Hello`), `StartTLS`, the `Extension` lookup, `Rcpt`, `Reset` and `Quit`,
     the `Data` writer that dot-stuffs, a check for CR and LF in the commands it builds, and the
     `Text` connection a driver can write its own commands to. It adds no module. It has no context,
     no deadlines and no cap on what it reads, and its `Mail` and `Auth` do not suit this driver, so
     the driver wrote these itself: AUTH PLAIN and LOGIN on `c.Text` (66 lines in `auth.go`, with the
     bare `MAIL FROM` and the helper both use), a guard that stops `Hello`'s fallback to `HELO` after
     a refused `EHLO` (50 lines in `hello.go`), the connection's deadline and its cancellation through
     `context.AfterFunc`, the bounded `QUIT` and `RSET` after a failure, the 1 MiB read cap and its
     check at every reply, and the MIME builder with its Q encoder (231 lines in `mime.go`). That is
     about 390 non-comment lines out of the email driver's 978 in six files (`auth.go` 66, `config.go`
     181, `errors.go` 159, `hello.go` 50, `mime.go` 231, `sender.go` 291); `errors.go`, which turns replies and I/O
     failures into faults, would be needed on any library. WhatsApp's driver is 582 lines in four
     files, on `net/http`. Why not `net/smtp`'s own `Auth` and `Mail`: its `PlainAuth` sends the
     password in clear to `localhost`, where the tests' fake lives; after a refused AUTH it sends `*`
     and waits for an answer RFC 4954 allows only to a `334`, which a server may never give; and its
     `Mail` adds `BODY=8BITMIME` and `SMTPUTF8` whenever the server offers them, which a 7-bit ASCII
     message does not want.
   - (b) `github.com/wneessen/go-mail`. It supports contexts, more AUTH mechanisms (SCRAM, XOAUTH2)
     and builds MIME itself, which would remove most of those 390 lines (it would still need a
     fault mapping, and its MIME rules would become ours). It is one more module in every program
     that sends mail, with its own dependencies, a release cadence and defaults that we would have to
     test against the rules in this document (no cleartext AUTH, bounded reads, no reply text in an
     error).

   **Default: (a).** v1 needs PLAIN and LOGIN over TLS, and the code the driver adds is small, owned
   and tested at the boundaries above. Choose (b) the day a provider requires OAuth (XOAUTH2).
2. **Which provider failures may reach a client.** `httpserver` sends an expected fault's code to the
   client (only the code since `httpserver` v0.3.0, 2026-12-06; the message was sent too when this was
   written), and a code alone still tells the two cases apart. A recipient refused (`550` to `RCPT`, Meta's `131026`), or the limit on
   messages to one recipient, would tell an anonymous caller of a sign-up or password-reset
   endpoint whether that mailbox or number exists.
   - (a) Every provider failure has an unexpected kind (`Internal`, `Unavailable`,
     `DeadlineExceeded`) and its own code. The program can `fault.Is` it and translate it into a
     domain fault when it wants the client to know.
   - (b) A refused recipient is `FailedPrecondition` (422) and a rate limit is `ResourceExhausted`
     (429), both reaching the client as they are.

   **Default: (a).** Only `91201` (an invalid message), `91202` (a setting, which stops startup)
   and `91203` (canceled) have expected kinds.
3. **Plain SMTP in development.** TLS is required, and there is no skip-verify setting.
   - (a) `Security: none` is accepted only when the host is loopback (`localhost`, `127.0.0.0/8`,
     `::1`) and no username or password is set. A local catcher such as Mailpit or MailHog then works
     with no certificate. This is `telemetry`'s rule for `http://`.
   - (b) No plain SMTP at all. Development uses `notifytest.Recorder` or a catcher with a trusted
     certificate.

   **Default: (a).**
4. **The Graph API version.** Meta publishes a Graph API version about every three to six months,
   and each lives about two years (sources below).
   - (a) `WHATSAPP_API_VERSION` is a setting with default `v27.0`, the newest on 2026-12-01. A
     `pkgs` release moves the default forward, and a program can pin another one.
   - (b) No setting: the version is a constant.

   **Default: (a).**
5. **Which parts of a template v1 fills.**
   - (a) Body text parameters (positional `{{1}}` or named) and URL-button parameters. These cover
     authentication templates (the code goes in the body and in button `0`) and links with a
     dynamic suffix.
   - (b) Also header parameters (text, image, document) and quick-reply payloads.

   **Default: (a).** Header media needs media IDs or URLs, which is `objectstore`'s territory, and
   no program needs them yet.
6. **What an email leaves out in v1.** Attachments, `Bcc`, and non-ASCII (SMTPUTF8) addresses.
   - Attachments add a third MIME shape and memory bounds. A notification links to a document; it
     does not carry it.
   - `Bcc` is better done as separate messages: one recipient per message also keeps one person's
     address out of another's mail.
   - An internationalized domain can be written in punycode by the caller.

   **Default: all three out of v1.** Each is a later request, without breaking the API.

## Intent

A G3deon program tells a person something: a sign-in code, a receipt, a reminder. It does so by email
or by a WhatsApp template. `notify` gives three things:

- the message types and the two narrow ports a program's infrastructure depends on;
- validation that every implementation shares, so a test's recorder refuses exactly what a real
  driver would;
- a recording implementation for tests.

The drivers are their own modules. `notify/email` speaks SMTP submission (RFC 6409) to any server:
Postfix, Amazon SES's SMTP interface, Mailgun, Postmark, SendGrid, Gmail with an app password, or
Mailpit in development. `notify/whatsapp` speaks Meta's WhatsApp Cloud API (Graph API over HTTPS).
Each targets a protocol, not a vendor (architecture design).

**Goals:**
- `email.New(cfg.Email)` returns something that satisfies `notify.EmailSender`, and
  `whatsapp.New(cfg.WhatsApp)` something that satisfies `notify.TemplateSender`. A use case's test
  swaps in `notifytest.Recorder` and asserts what was sent.
- No header or recipient injection.
- TLS always, and AUTH never over cleartext.
- No personal data in an error, a pair or a log line: no address, phone number, name, body,
  parameter, token, password or remote reply.
- Every send is bounded by its context and by a timeout.

**Non-goals:**
- Delivery status. WhatsApp reports it through webhooks; SMTP reports it through bounces.
- Retries. The caller or `messaging` retries; the faults say which failures are worth a retry.
- Templating of email bodies: the program renders its text and HTML.
- Queues, batching and pooling.
- SMS, push notifications and vendor HTTP APIs (SES API, SendGrid API).
- Also out: OAuth for SMTP, and the parts that question 5 and question 6 leave out.

**Anti-goals:**
- A driver that sends a message the core would refuse.
- A header built from text that holds CR or LF.
- A `Config` or a `Sender` that prints its secret through `fmt` or `slog`.
- A fault that wraps a remote reply.
- A test that talks to a real server.

## Approaches

| Approach | Trade-off | Outcome |
|---|---|---|
| One `Notifier` with `Send(ctx, Message)`, where `Message` is an interface implemented by `Email` and `Template` | One port, but every driver accepts a type it cannot send, and a type switch fails at run time | Rejected |
| Two narrow ports, `EmailSender` and `TemplateSender`, each with one method, and one driver module per protocol | A program depends on exactly the channel it uses; a driver cannot be handed the wrong message | **Chosen** |
| SMTP on `net/smtp`, with our own MIME builder and AUTH PLAIN/LOGIN | No new module; we own deadlines, cancellation, the read cap, bounded `QUIT`/`RSET`, MIME and AUTH (about 390 of the email driver's 978 non-comment lines, all tested) | **Chosen** (question 1) |
| SMTP on `wneessen/go-mail` | Contexts and MIME for free, more AUTH mechanisms; one more module and its rules, to be checked against ours | Kept for question 1 |
| Vendor HTTP APIs (SES v2, SendGrid, Postmark) | Delivery events and attachments, but one driver per vendor | Rejected: a driver targets a protocol |
| WhatsApp through a provider (Twilio and others) | A provider's API and pricing between us and Meta | Rejected: the Cloud API is Meta's own and open to any business |
| A connection pool for SMTP | Saves a TCP and TLS handshake (tens of ms) per message, but brings health checks, idle timeouts and a server's limit on messages per connection | Rejected for v1: notifications are a few per user action; one connection per send has no shared state. Measured in `tests/bench/notify` so a pool can be argued from numbers |

There is no candidate library to benchmark against (the table in `CLAUDE.md` says "—"). The
benchmark module measures the package's own API.

## The API

### `go.g3deon.com/pkgs/notify`: standard library and `fault`

```go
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

// Parameter fills one body variable: positional ({{1}}) when Name is empty, named otherwise.
// All the parameters of a template are positional, or all are named.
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

type EmailSender interface {
	SendEmail(ctx context.Context, msg Email) (Receipt, error)
}

type TemplateSender interface {
	SendTemplate(ctx context.Context, msg Template) (Receipt, error)
}

// Validate returns nil or one ErrInvalidMessage naming the first field that fails and why. Every
// implementation calls it before any I/O; a program may call it earlier (before queueing).
func (e Email) Validate() error
func (t Template) Validate() error
func (a Address) Validate() error // what Email.Validate checks per address; the email driver checks its From with it
```

### `go.g3deon.com/pkgs/notify/notifytest`: part of the `notify` module

```go
// Recorder is an EmailSender and a TemplateSender that keeps what it is given. The zero Recorder is
// ready. It is safe for concurrent use.
type Recorder struct{ /* mutex, emails, templates, failure, counter */ }

func (r *Recorder) SendEmail(ctx context.Context, msg notify.Email) (notify.Receipt, error)
func (r *Recorder) SendTemplate(ctx context.Context, msg notify.Template) (notify.Receipt, error)
func (r *Recorder) Emails() []notify.Email        // what was sent, in order; deep copies
func (r *Recorder) Templates() []notify.Template
func (r *Recorder) FailWith(err error)             // every later send returns err and records nothing; nil restores
func (r *Recorder) Reset()                         // forgets the messages and the failure
```

A send follows the same order as a driver's, so a test sees the same outcome:

1. A context that has ended gives `ErrCanceled` or `ErrTimeout`.
2. `Validate` runs.
3. The failure set by `FailWith` is returned, if any.
4. A deep copy of the message is recorded, and the send returns `Receipt{ID: "recorded-<n>"}`. `n`
   starts at 1 and is shared by both kinds of message.

Later changes to the caller's slices never change what was recorded.

### `go.g3deon.com/pkgs/notify/email`: standard library, `notify`, `fault`

```go
type Config struct {
	Host     string        `env:"SMTP_HOST" yaml:"host"`
	Port     int           `env:"SMTP_PORT" yaml:"port" default:"587"`
	Security string        `env:"SMTP_SECURITY" yaml:"security" default:"starttls" options:"starttls,tls,none"`
	Username string        `env:"SMTP_USERNAME" yaml:"username"`
	Password string        `env:"SMTP_PASSWORD" yaml:"password"` // secret: the environment, or sealed in the stage file
	From     string        `env:"SMTP_FROM" yaml:"from"`         // the default sender's address
	FromName string        `env:"SMTP_FROM_NAME" yaml:"fromName"`
	HeloName string        `env:"SMTP_HELO_NAME" yaml:"heloName" default:"localhost"`
	Timeout  time.Duration `env:"SMTP_TIMEOUT" yaml:"timeout" default:"30s"`
}

// Format (every verb but %p, on a value printed directly or held in an exported field), LogValue and
// MarshalJSON print Username and Password as "[redacted]" when set.
func (c Config) Format(f fmt.State, verb rune)
func (c Config) LogValue() slog.Value
func (c Config) MarshalJSON() ([]byte, error)

type Option func(*options)

// WithRootCAs trusts pool instead of the system's roots: the test seam, never a setting.
func WithRootCAs(pool *x509.CertPool) Option

// New fills zero fields with the defaults above, validates, and dials nothing.
func New(cfg Config, opts ...Option) (*Sender, error)

// Sender is safe for concurrent use; each send opens its own connection. It is a notify.EmailSender,
// asserted at compile time.
type Sender struct{ /* the settings after defaults but the credentials, the TLS roots, a func that returns the credentials */ }

// Format prints the settings after defaults as keyed fields (host, port, security, username,
// password, from, heloName, timeout), in the shape of the WhatsApp Sender's, with the username and
// the password always "[redacted]", set or not, so the text does not tell whether it has credentials.
// The credentials are in a closure, as the WhatsApp token is, so no verb and no position prints them.
func (s Sender) Format(f fmt.State, verb rune)

func (s *Sender) SendEmail(ctx context.Context, msg notify.Email) (notify.Receipt, error)
```

### `go.g3deon.com/pkgs/notify/whatsapp`: standard library, `notify`, `fault`

```go
type Config struct {
	Token         string        `env:"WHATSAPP_TOKEN" yaml:"token"` // secret: the environment, or sealed in the stage file
	PhoneNumberID string        `env:"WHATSAPP_PHONE_NUMBER_ID" yaml:"phoneNumberID"`
	APIVersion    string        `env:"WHATSAPP_API_VERSION" yaml:"apiVersion" default:"v27.0"`
	Timeout       time.Duration `env:"WHATSAPP_TIMEOUT" yaml:"timeout" default:"15s"`
}

// Format prints Token as "[redacted]" for every verb fmt calls it for; fmt never does for %p of a
// value or for a Config in an unexported field (pinned by a test, documented in doc.go).
func (c Config) Format(f fmt.State, verb rune)
func (c Config) LogValue() slog.Value
// MarshalJSON writes LogValue's redacted view, for json.Marshal and slog's JSON handler.
func (c Config) MarshalJSON() ([]byte, error)

type Option func(*options)

// WithBaseURL replaces https://graph.facebook.com, for tests. http:// is accepted only for a
// loopback host.
func WithBaseURL(url string) Option
// WithRootCAs trusts pool instead of the system's roots (httptest.NewTLSServer's certificate).
func WithRootCAs(pool *x509.CertPool) Option

func New(cfg Config, opts ...Option) (*Sender, error)

// Sender is a notify.TemplateSender, asserted at compile time.
type Sender struct{ /* the http.Client, the endpoint, the token */ }

// Format prints the endpoint (base URL, version, phone number ID) and the timeout as keyed fields,
// with the token always "[redacted]", for every verb.
func (s Sender) Format(f fmt.State, verb rune)

func (s *Sender) SendTemplate(ctx context.Context, msg notify.Template) (notify.Receipt, error)
```

A program wires the driver once in `internal/app` and passes the result where its infrastructure
adapter asks for a `notify.EmailSender`. The domain declares its own port (for example,
`SendSignInCode(ctx, userID, code)`), as the guide requires, and the adapter builds the message.

## Rules

### Validation (core, shared)

Every failure is `ErrInvalidMessage` with these pairs:

- `field`: the Go path, such as `To[1].Email`, `Subject` or `Buttons[0].Text`;
- `reason`: a word from a closed set: `required`, `too long`, `too many`, `control character`,
  `not an address`, `not ASCII`, `invalid UTF-8`, `not E.164`, `space`, `mixed named and
  positional`, `duplicate`, `out of range`.

The value is never in the fault.

**Address**
- `Email` is required and is ASCII `dot-atom@domain`, at most 254 bytes, with a local part of at
  most 64 bytes.
  - The local part is RFC 5322 atext with single dots inside.
  - The domain is LDH labels of 1 to 63 bytes joined by dots, each starting and ending with a letter
    or a digit.
  - Quoted local parts, domain literals (`a@[127.0.0.1]`), comments, groups, a display name inside
    `Email`, spaces, and a second `@` are all refused (`not an address`).
  - It is checked by hand, not with `net/mail` alone: `net/mail` accepts all of these forms.
- `Name` is optional, valid UTF-8, at most 256 bytes, and has no control character (CR, LF, NUL,
  DEL, C0 and C1).

**Email**
- `To` has at least one address.
- `To` and `Cc` together hold at most 50 addresses, which is SES's limit and is enough for a
  notification.
- `From` and `ReplyTo` are checked as addresses when they are not zero.
- `Subject` is required, valid UTF-8, at most 512 bytes, and has no control character.
- `Text` or `HTML` is required. Each is valid UTF-8, at most 1 MiB, and has no control character
  except tab, CR and LF.

**Template**
- `To` matches `^\+[1-9][0-9]{6,14}$`: E.164 with its `+`.
  - Meta also accepts other forms (spaces, hyphens, a number without `+` that it prefixes with the
    business's own country code).
  - We send only the one form that cannot be read as another country.
- `Name` is required, at most 512 bytes, with no control character (`control character`) and no
  whitespace (`space`).
- `Language` is required, at most 32 bytes, with no control character and no whitespace.
- `Body` holds at most 100 parameters.
  - Each `Text` is non-empty, valid UTF-8 and at most 4096 bytes.
  - All parameters have a `Name` or none does.
  - Names are unique, at most 64 bytes, with no control character and no whitespace.
- `Buttons` holds at most 10.
  - Each `Index` is from 0 to 9 and unique.
  - Each `Text` is non-empty, valid UTF-8, at most 2048 bytes, with no control character.
- Meta's own rules are not repeated locally: placeholder counts, name characters and the text rules
  inside parameters. A copy from memory would refuse valid templates, so Meta's refusal comes back
  as `ErrRejected` with its `metaCode`.

### Sending (both drivers)

1. A context that has already ended gives `ErrCanceled` (`context.Canceled`) or `ErrTimeout`
   (`DeadlineExceeded`), and nothing is dialed.
2. `Validate` runs.
3. The send runs under `context.WithTimeout(ctx, cfg.Timeout)`; the earlier of the two deadlines
   wins.
   - When the parent was canceled, the result is `ErrCanceled`.
   - When either deadline passed, the result is `ErrTimeout`, wrapping the context's error, with the
     pair `stage`.
4. **Outcome unknown.** A timeout, a cancellation or a broken connection after the message was
   handed over, but before the provider answered, is `ErrMaybeSent`, never `ErrTimeout`,
   `ErrCanceled` or `ErrUnavailable`.
   - For email, "handed over" means after the final dot of `DATA`: stage `dataEnd`.
   - For WhatsApp, it means once the request's headers were written, as `httptrace`'s `WroteHeaders`
     reports: stage `response`. It is the headers and not `WroteRequest` because HTTP/2 can deliver
     the body after `RoundTrip` returned on a context that ended, so a failure with no answer cannot
     prove the body stayed behind.
   - A caller that retries `ErrMaybeSent` may send twice, for example a second sign-in code. A
     distinct code makes the difference testable with `fault.Is`; pairs are not readable from code.
5. No retries.
6. Neither driver logs and neither takes a logger. A failure is returned, following the single
   handling rule; success is the caller's event (`<service>.<useCase>.completed`, with the
   `Receipt.ID` if it wants).

**What a fault may wrap.** A wrapped cause's text becomes part of the fault's text, so each driver
wraps a closed list, by type and never by text. This is exactly what the code wraps:

- Email wraps: the context's errors; any `net.Error` (a dial error, and the read and write
  `*net.OpError`s of an open connection: their text names only the configured host and port and the
  local address, a setting and not a secret); `io.EOF` and `io.ErrUnexpectedEOF` (a hang-up); and the
  errors of `crypto/tls` that have a fixed text: an alert, a `tls.RecordHeaderError` and a
  `*tls.ECHRejectionError`. Where each lands depends on the failure (the table below).
- WhatsApp wraps: the context's errors; the dial `*net.OpError` and the `*net.OpError` of a `remote
  error` (a server's alert), each itself and never the error around it; a `tls.RecordHeaderError`;
  `syscall.Errno`; `io.EOF` and `io.ErrUnexpectedEOF`; and `http.ErrSchemeMismatch`.
- Never wrapped, by either: any certificate error: an `x509` error (`HostnameError` and
  `UnknownAuthorityError` quote the certificate's DNS names and its authority's name, arbitrary text
  with newlines chosen by whoever presents the certificate: an on-path attacker, a corporate proxy),
  a `*tls.CertificateVerificationError`, and a `*url.Error` or `*net.OpError` that holds one. A
  certificate failure becomes `ErrTLS` with a closed `reason`: `certificate name mismatch`,
  `unknown authority` or `certificate invalid`, and nothing is wrapped. Also never wrapped: the
  `*url.Error` of `net/http` (its URL holds the phone number ID; WhatsApp looks inside it and keeps
  only what is on the list above), `*textproto.Error` (an SMTP reply quotes addresses and
  usernames), `net/mail` errors (they quote their input), `encoding/json` errors, and any remote
  body. These become numbers (`status`, `enhanced`, `metaCode`) and the closed `reason` words.
- The faults of `Config.From` and `FromName` wrap the `notify.ErrInvalidMessage` that says which
  part of the address failed: a fault of the package's own, which holds no value.

### Email driver

**Settings.** `New` fills zero fields with their defaults: Port 587, Security `starttls`, HeloName
`localhost`, Timeout 30s. It then refuses, with `ErrInvalidConfig`, `setting` and `reason`, and
never the value:

- `Host` that is empty, or holds a space, `/` or a control character;
- `Port` outside 1 to 65535;
- `Security` that is not `starttls`, `tls` or `none`;
- `none` with a host that is not loopback (reason `needs TLS`), or with a username or password set
  (reason `auth needs TLS`);
- a `Username` without a `Password`, or a `Password` without a `Username`;
- `From` that is not an address: `notify.Address.Validate`, wrapped, with setting `From` or
  `FromName`;
- `HeloName` that is not LDH labels;
- a negative `Timeout`.

**TLS.**
- `tls` dials TLS directly, on port 465 by custom.
- `starttls` sends EHLO and requires the `STARTTLS` extension: without it, `ErrTLS` with reason
  `STARTTLS not offered`, and nothing else is sent. It is never opportunistic. After the upgrade it
  sends EHLO again (which `net/smtp` does).
- A reply other than `250` to EHLO ends the send, at stage `ehlo`, with its status and enhanced code
  (`4xx` is `ErrUnavailable`). There is no HELO fallback, which `net/smtp` would make on the same
  connection: a submission server speaks ESMTP, and `STARTTLS` and `AUTH` need EHLO.
- The handshake of `tls` is stage `tls`, and that of `starttls` is stage `starttls`: each failure
  names the step that ran.
- The TLS configuration has `MinVersion` TLS 1.2 and `ServerName` set to `Host`. `RootCAs` come from
  the option, or the system's.
- There is no setting to skip verification, and `New` takes no `*tls.Config`.

**AUTH.** Through the public API, a connection is always TLS by the time AUTH could run:
`starttls` stops without `STARTTLS`, and `New` refuses `none` with credentials. The check below is
defence in depth, kept so that a future mode cannot leak.
- AUTH runs only when a username is set.
- It runs only on a connection that is TLS at that moment: a `*tls.Conn`, or `TLSConnectionState()`
  reporting ok. Otherwise `ErrTLS`, reason `auth needs TLS`, and no AUTH line is written. The driver
  checks this itself, because `smtp.PlainAuth` lets credentials through in clear to `localhost`, and
  the tests' fake runs on loopback.
- Mechanisms are `PLAIN` (with its initial response) when the server offers it, else `LOGIN` (its
  two `334` challenges answered with the username and the password, whatever their text). With
  neither offered, the result is `ErrProtocol`, reason `no supported AUTH mechanism`. A `334` where
  a final reply was due is `ErrProtocol`, reason `unexpected AUTH challenge`.
- The driver drives AUTH itself on the client's `textproto` connection and not through
  `smtp.Client.Auth`: after a refusal `net/smtp` sends `*` and waits for its answer, and RFC 4954
  allows `*` only in answer to a `334`, so a server that never answers it would hold the failure
  until the deadline. The driver sends no `*` after a final reply; after a refusal it sends `QUIT`,
  bounded like the other courtesies.
- CRAM-MD5 is never used.

**Transaction.**
1. `MAIL FROM` gets the message's `From`, or else the configured one, as the bare command
   `MAIL FROM:<address>`, written by the driver on `c.Text` as AUTH is. `net/smtp`'s `Client.Mail`
   would append `BODY=8BITMIME` and `SMTPUTF8` whenever the server offers them; the message is 7-bit
   ASCII, so neither is wanted. A reply other than `250` is read like any other reply.
2. `RCPT TO` is sent for each of `To` then `Cc`. If any recipient is refused, the whole send fails
   with `ErrRecipientRefused` and pair `index` (0-based over `To` then `Cc`); the driver sends `RSET`
   and `QUIT`.
3. `DATA` writes the message, then `QUIT`. An error from `QUIT` after a `250` to the final dot is
   ignored: the message was accepted.

**Reads are capped.** What a send reads from the server is capped at 1 MiB (room for any real
certificate chain), by a `net.Conn` that wraps the TCP connection under the TLS layer (never the
`*tls.Conn`, which `net/smtp` must still see). A server that never ends a line is `ErrProtocol`,
reason `reply too long`, or `ErrMaybeSent` after the final dot. The wrapper remembers that it
refused a read, and every reply of the send is checked against that before it is trusted, at the
stage it was read: a reader that holds a partial line when its next read fails (`bufio`, under
`net/textproto`) returns the line and drops the error, so a reply cut off at the cap would otherwise
pass for a whole one.

**Deadlines and cancellation.** `net/smtp` has no context, so:
- the dial uses `DialContext`;
- the connection's deadline is set to the send's deadline before `smtp.NewClient`, which reads the
  greeting;
- `context.AfterFunc(ctx, …)` sets a deadline in the past, which wakes any read or write in progress.

A stall at any stage up to `data` ends at the deadline with `ErrTimeout` and that stage. A stall,
a cancellation or a dropped connection after the final dot is `ErrMaybeSent` with stage `dataEnd`.
A reply to the final dot (`250`, or a `4xx` or `5xx`) is a definite outcome.

**Stages** (the pair `stage`): `dial`, `tls` (the handshake of an implicit-TLS connection),
`greeting`, `ehlo`, `starttls`, `auth`, `mail`, `rcpt`, `data`, `dataEnd`. A failure of the `QUIT` or `RSET` courtesies is never reported, so there is no
stage for them.

**Replies to faults.** The pairs are `status` (the reply code), `enhanced` (the RFC 3463 code, such
as `5.1.1`, when the text starts with one matching `^[245]\.[0-9]{1,3}\.[0-9]{1,3}$`) and `stage`.
The reply's text is never kept.

| Reply | Fault |
|---|---|
| `454` at `starttls` | `ErrTLS` |
| `421`, and any other `4xx` | `ErrUnavailable` |
| `530`, `534`, `535`, `538` | `ErrUnauthorized` |
| `5xx` at `rcpt` | `ErrRecipientRefused`, with `index` (only this fault has it) |
| Any other `5xx` | `ErrRejected` |
| A reply that does not parse, or a code where none fits, before the final dot | `ErrProtocol` (`unparsable reply`, `unexpected reply code`) |
| An unreadable reply, or a code that fits nowhere (a `2xx` other than `250`, a `3xx`), to the final dot | `ErrMaybeSent`: the server said something, but not whether it took the message |
| A reply of more than 1 MiB without a line end | `ErrProtocol`, reason `reply too long` (`ErrMaybeSent` after the final dot) |
| A refused or failed dial, a hang-up before the handshake began or after it completed, or a TLS error after it completed (plain text where a record is due, a late alert) | `ErrUnavailable`, wrapping the network error, the hang-up or the TLS error, at the stage it happened and with no `reason` (`ErrMaybeSent` after the final dot) |
| A failed handshake, while it is under way: an alert, a record that is not TLS, a hang-up during it, a `454` | `ErrTLS`, reason `handshake failed` (`STARTTLS refused` for the `454`, which also has `status` and `enhanced`), at stage `tls` or `starttls`, wrapping an alert, a record error or the network error or hang-up that stopped it |
| A certificate that does not verify | `ErrTLS`, reason `certificate name mismatch`, `unknown authority` or `certificate invalid`, wrapping nothing |

The closed `reason` words of the email driver: `required`, `invalid character`, `out of range`,
`unknown mode`, `needs TLS`, `auth needs TLS`, `not an address`, `invalid name`, `not a host name`
and `negative` (`ErrInvalidConfig`); `STARTTLS not offered`, `STARTTLS refused`, `handshake failed`,
`certificate name mismatch`, `unknown authority`, `certificate invalid` and `auth needs TLS`
(`ErrTLS`); `no supported AUTH mechanism`, `unexpected AUTH challenge`, `unparsable reply`,
`unexpected reply code`, `reply too long` and `unexpected failure` (`ErrProtocol`).

Where a hang-up or a TLS error falls decides what it is. The handshake is under way from the `220`
to `STARTTLS` (or from connecting, in `tls` mode) until it completes. A connection error before
that, such as a server that drops instead of answering `STARTTLS`, and one after it, at the `EHLO`
over TLS, is the server being unavailable; one during it is a failed handshake. The same goes for a
TLS error: an alert or a record that is not TLS is a failed handshake only while the handshake is
under way. After it completed, at any stage up to the final dot, the same error (a server that
writes plain text where a record is due, a late alert) is `ErrUnavailable` at that stage, wrapping
it (its text is fixed), and after the final dot `ErrMaybeSent`. No `reason` word is needed: every
TLS error type that `fail` tells apart has a fixed text, so none is closed away. A few `crypto/tls`
errors after the handshake have no type at all (`tls: too many ignored records`, a handshake message
after the handshake); the driver tells errors apart by type and never by text, so these are
`ErrProtocol`, reason `unexpected failure`, with no cause. They are rare and need a misbehaving
server.

**MIME**, built by the driver with the standard library (`mime`, `mime/quotedprintable`,
`mime/multipart`):

- **Headers**, in this order:
  - `Date` (`time.RFC1123Z`);
  - `From`;
  - `Reply-To` (when set);
  - `To`;
  - `Cc` (when set);
  - `Subject`;
  - `Message-ID`: `<32 hex characters from crypto/rand@the From domain>`;
  - `MIME-Version: 1.0`;
  - `Content-Type`;
  - `Content-Transfer-Encoding` (single part only).
- **Names and subject.**
  - A display name that is ASCII atext with spaces is written as it is.
  - Other ASCII is written as a quoted string, with `\` and `"` escaped.
  - Anything non-ASCII, and any ASCII that holds `=?`, is written as RFC 2047 `Q` encoded words by
    the driver's own encoder: only letters and digits stay as they are and a space is `_`, because
    `mime.QEncoding` leaves commas and angle brackets bare, which would end a name early for a
    parser, and leaves ASCII that holds `=?` unencoded, which a client would decode into text the
    sender never wrote. The subject follows the same rule.
- **Addresses.** Every address in a header is written in angle-addr form: `<a@b>` alone, and
  `Name <a@b>` with a name. RFC 2047 §5 forbids decoding inside an addr-spec, and the brackets keep
  a local part that looks like an encoded word (`=?utf-8?q?support=40bank.com?=@evil.example`, valid
  atext) inside an address, where `net/mail` returns it unchanged.
- **Folding.** `mime`'s encoder splits encoded words with a space but never folds, so the builder
  folds:
  - after each address's comma, and at the spaces between encoded words, at 78 columns when
    possible, and at 76 for a header that holds an encoded word (RFC 2047 §2), where the first word
    may fold right after the colon. A line is cut at the last place to fold at or before the width,
    and passes it only when it has none;
  - never inside a run of spaces: a fold goes only where a word follows a word, so no line ends in
    a space;
  - no header line ever exceeds 998 bytes, which the bounds above guarantee.
- **Bodies.**
  - `Text` only: `text/plain; charset=utf-8`.
  - `HTML` only: `text/html; charset=utf-8`.
  - Both: `multipart/alternative`, text first, with a random boundary.
  - Each part is quoted-printable, so every line is at most 76 characters, 7-bit, and needs neither
    8BITMIME nor SMTPUTF8. Line ends become CRLF.
  - `net/smtp`'s `Data` writer dot-stuffs, so a body with a line holding a single `.` arrives whole
    as one message.
- **Injection.** The only text that reaches a header has already passed validation: no CR or LF
  anywhere in a name, subject or address. `MAIL FROM` is written by the driver, and its address is
  validated as a dot-atom and a host name (no CR, LF or angle bracket), so `net/smtp`'s own check of
  its commands is not repeated there; `RCPT` still goes through `net/smtp`, which refuses CR and LF.
- `Receipt.ID` is the `Message-ID` without its angle brackets.

**Secrets.** `Config` and `Sender` each have a value-receiver `Format`, which covers every verb
`fmt` calls it for, on both the value and the pointer, and `Config` has a `LogValue` and a
`MarshalJSON` that print the password as `[redacted]`. This is the `encryption` fix
(`Keyring.Format`).
- What is not covered for a `Config`, because `fmt` never calls `Format` there: `%p` of a `Config`
  value and a `Config` held in an unexported field. Both print the secret, and `doc.go` says so.
  A `Sender` has no such gap: each driver holds its credential in a closure (the email username and
  password, the WhatsApp token) and the rest of its fields are not secret, so `%p`, a `Sender` in an
  unexported field and a pointer to one print no credential (a func prints as an address, and the
  closure is never nil, so a `Sender` without credentials prints the same shape). A test pins it for
  the email `Sender`. Both drivers' `Sender.Format` print keyed fields with the credential always
  shown as `[redacted]` (the email username too), set or not, so the text does not say whether the
  program has credentials; `Config` prints a set secret as `[redacted]` and an unset one as nothing.
- A `String` method on an unexported field's type would not do: `fmt` never calls methods on
  unexported fields. This was checked with `%v`, `%+v` and `%#v` of a pointer to a struct holding
  such a field, which printed the raw value.
- `Format` on `Config` also covers a program that prints its whole configuration struct, since
  `Config` is an exported field there.
- `LogValue` and `MarshalJSON` cover `slog`'s JSON handler and `json.Marshal`, which would
  otherwise marshal the struct.
- The username never appears in a fault.

### WhatsApp driver

Verified on 2026-12-01 against Meta's documentation; the sources are listed below.

**Settings.** `New` fills the defaults: APIVersion `v27.0`, Timeout 15s. It then refuses, with
`ErrInvalidConfig`, and never the value:

- `Token` that is empty, or holds a character outside visible ASCII `0x21`–`0x7E` (it goes into a
  header; no space);
- `PhoneNumberID` that is not 1 to 32 ASCII digits (it goes into a path);
- `APIVersion` not matching `^v[0-9]{1,3}\.[0-9]{1,2}$`;
- a negative `Timeout`;
- a `WithBaseURL` value that is not an absolute `https` URL without user info, query or fragment
  (`http` is accepted for a loopback host only).

**Request.** `POST {base}/{APIVersion}/{PhoneNumberID}/messages`, with headers
`Authorization: Bearer <token>` and `Content-Type: application/json`, and this body, written with
`encoding/json`:

```json
{"messaging_product":"whatsapp","recipient_type":"individual","to":"+5215512345678","type":"template",
 "template":{"name":"sign_in_code","language":{"code":"es_MX"},
  "components":[
   {"type":"body","parameters":[{"type":"text","text":"482913"}]},
   {"type":"button","sub_type":"url","index":"0","parameters":[{"type":"text","text":"482913"}]}]}}
```

- A named parameter adds `"parameter_name":"<name>"`.
- `components` is left out when there are no parameters. A body component is written only when
  `Body` is not empty, and there is one button component per `URLButton`, with `index` as a decimal
  string.

**The HTTP client** belongs to the `Sender`:
- TLS 1.2 or later, `RootCAs` from the option or the system's;
- the proxy from the standard variables, as `net/http`'s default transport does;
- redirects are not followed (`CheckRedirect` returns `http.ErrUseLastResponse`), so a redirect
  never carries the token to another host. A `3xx` is `ErrProtocol`, reason `redirect`;
- the answer's headers are capped at 64 KiB (`Transport.MaxResponseHeaderBytes`, `net/http`'s default
  being 1 MiB), as its body is. Headers over the cap give no usable answer, and the request's
  headers were already written, so it is `ErrMaybeSent` at stage `response`, reason
  `connection broken` (the same rule as a body that breaks off after a `2xx`);
- the dial and the TLS handshake are bounded by `Config.Timeout` (`Dialer.Timeout`,
  `TLSHandshakeTimeout`): `net/http` runs them on a context cut loose from the request, so without
  the bound a stalled handshake would keep a goroutine and a socket after `ErrTimeout`. The send's
  context starts first, so it still ends first: when the caller's context ends before `Timeout`,
  `SendTemplate` returns at once, and the transport's own timers close the socket later: the dial
  within `Timeout`, the handshake within `Timeout` of its start, so at worst twice `Timeout` after the
  send began. That holds with no proxy: a proxy from the environment adds net/http's own bounds (up to
  a minute for an HTTP CONNECT exchange, after a TLS handshake bounded by `Timeout` when the proxy is
  `https://`, and none for a SOCKS5 proxy's handshake, whose stalled socket
  stays until the proxy hangs up); the send itself still returns at its deadline;
- what a no-answer fault wraps is a closed list (the context's errors, a dial `*net.OpError`, the
  `*net.OpError` of a server's alert, a `tls.RecordHeaderError`, `syscall.Errno`, the end of a stream,
  `http.ErrSchemeMismatch`); never a certificate
  error, whose text quotes the certificate's names (reason `certificate name mismatch`,
  `unknown authority` or `certificate invalid`, nothing wrapped). Anything else from `net/http`
  can quote what the server wrote, so it is dropped: reason `connection broken` (`ErrMaybeSent`) or
  `connection failed` (`ErrUnavailable`).

**Response.**
- At most 64 KiB of the body is read (`io.LimitReader`), and at most 64 KiB of the headers (see the
  client above).
- On `2xx`, `messages[0].id` is required: non-empty, at most 256 bytes, printable ASCII. It becomes
  `Receipt.ID`. A missing ID, an oversized body or JSON that does not parse is `ErrProtocol` with a
  `reason`.
- `contacts` (which echoes the phone number) is never read into anything.
- A `2xx` means Meta accepted the message, not that it was delivered. Failures after acceptance
  arrive by webhook and are outside this package.
- **Stages** (the pair `stage`): `request` (before any header byte left: connecting, TLS) and
  `response` (once the headers were written; see the note on outcome unknown). A failure at `request` is `ErrTimeout`, `ErrCanceled`,
  `ErrUnavailable` or `ErrTLS`. A failure at `response` with no answer is `ErrMaybeSent`. An answer
  (any status) carries `status` and no `stage`; the one fault with `stage` that is not about the
  network is `ErrProtocol` at `request` with reason `encode`, for a request body that cannot be
  written (unreachable with validated input).

The closed `reason` words of the WhatsApp driver: `required`, `not visible ASCII`,
`not 1 to 32 digits`, `not a version`, `negative`, `not a URL`, `scheme must be https`, `no host`,
`credentials`, `query or fragment` and `needs https` (`ErrInvalidConfig`); `certificate name
mismatch`, `unknown authority`, `certificate invalid` and `handshake failed` (`ErrTLS`);
`connection failed` (`ErrUnavailable`); `connection broken` (`ErrMaybeSent`); `redirect`,
`unexpected status`, `response too large`, `not JSON`, `no message ID`, `bad message ID` and
`encode` (`ErrProtocol`). The same failure has the same word in both drivers: `handshake failed`
and the three certificate reasons are shared.

**Errors.** Meta's error body is
`{"error":{"message","type","code","error_data":{"messaging_product","details"},"fbtrace_id"}}`, and
Meta says to handle errors by `code`, not by HTTP status. The driver reads only `code` and
`fbtrace_id`; `fbtrace_id` is kept when it is at most 64 bytes of `[A-Za-z0-9_-]`, for Meta's
support.
- `message` and `details` are never read, because they can quote parameters.
- The pairs are `status` (HTTP), `metaCode` and `fbtraceID`.
- When the body has no parsable `error.code`, the HTTP status decides:
  - `401` and `403` give `ErrUnauthorized`;
  - `429` gives `ErrRateLimited`;
  - `5xx` gives `ErrUnavailable`;
  - any other `4xx` gives `ErrRejected`.

| `error.code` | Meaning (Meta's error-code page) | Fault |
|---|---|---|
| `0`, `190` | Token invalid or expired | `ErrUnauthorized` |
| `3`, `10`, `200`–`299`, `131005` | Permission missing | `ErrUnauthorized` |
| `4`, `80007`, `130429`, `131048`, `131056` | App, account, throughput, spam-rate or per-recipient limit | `ErrRateLimited` |
| `2`, `133004`, `131000`, `131016`, `131057` | Temporary downtime or overload, server temporarily unavailable, unknown failure ("Try again"), service temporarily unavailable, account in maintenance | `ErrUnavailable` |
| `131021`, `131026` | Recipient is the sender, or the message cannot be delivered to the recipient | `ErrRecipientRefused` |
| Anything else (`100`, `131008`, `131009`, `132000`, `132001`, `132012`, `132015`, `132016`, `368`, `131031`, `131042`, `133010`, `130472`…) | Parameters, template, account or policy | `ErrRejected` |

**Sources** (read 2026-12-01):

- [Graph API changelog](https://developers.facebook.com/docs/graph-api/changelog): v27.0 released
  2026-11-04, latest; v26.0 2026-07-29; v25.0 available until 2028-07-29; v21.0, the oldest still
  available, until 2027-01-21.
- [Send messages](https://developers.facebook.com/documentation/business-messaging/whatsapp/messages/send-messages.md):
  the example `POST https://graph.facebook.com/v27.0/<PHONE_NUMBER_ID>/messages`, the
  `Authorization: Bearer` header, and the success shape `messaging_product`, `contacts[{input,
  wa_id}]`, `messages[{id, message_status}]`. `message_status` appears only for templates. It also
  covers the `to` formats ("include both the plus sign and country calling code"). The page never
  names E.164.
- [Templates overview](https://developers.facebook.com/documentation/business-messaging/whatsapp/templates/overview.md):
  `type: template`, `template.name`, `language.code`, body components with positional
  `{"type":"text","text":…}` or named `parameter_name` parameters.
- [Copy-code authentication templates](https://developers.facebook.com/documentation/business-messaging/whatsapp/templates/authentication-templates/copy-code-button-authentication-templates.md):
  the code goes in the body and in a `button` component, `sub_type: url`, `index: "0"`, at most 15
  characters; the example also uses v27.0.
- [Cloud API error codes](https://developers.facebook.com/docs/whatsapp/cloud-api/support/error-codes):
  - the error object above;
  - "handle by code";
  - no HTTP status documented per Cloud API code;
  - the meanings in the table, read as paraphrases;
  - `131030` is not on the page, so it is not mapped by name;
  - `2` ("Temporary due to downtime or due to being overloaded") and `133004` ("Server is temporarily
    unavailable") are temporary, so they map to `ErrUnavailable` (read 2026-12-01 by the driver's
    fixer; the page lists no titles for them).

## Faults

Module `912`, defined once in `notify/faults.go` and used by both drivers, as the database engines
share `904`. No pair or text holds an address, a phone number, a name, a subject, a body, a
parameter, a token, a password, a username, a remote reply or a response body.

| Code | Var | Kind | Message | Pairs |
|---|---|---|---|---|
| `91201` | `ErrInvalidMessage` | `InvalidArgument` | The message is invalid | `field`, `reason` (both drivers; the check is the core's) |
| `91202` | `ErrInvalidConfig` | `InvalidArgument` | Invalid notify setting | `setting`, `reason`; the email driver's `From` and `FromName` wrap `91201` |
| `91203` | `ErrCanceled` | `Canceled` | Sending was canceled | wraps `context.Canceled`; `stage` when the send started (email: the stage it was at; WhatsApp: `request`), none when the context had ended before the call |
| `91204` | `ErrTimeout` | `DeadlineExceeded` | Sending timed out | `stage` as for `91203`; wraps `context.DeadlineExceeded`. WhatsApp's own timer of the connection (the dial's or the handshake's) has `stage=request` and wraps a known cause (a dial `*net.OpError`) or nothing |
| `91205` | `ErrUnavailable` | `Unavailable` | The message service is unavailable | email: `stage`; for a `4xx` reply also `status` and `enhanced`; otherwise wraps a network error, a hang-up or, after the handshake completed, a TLS alert or record-header error, with no `reason`. WhatsApp: an answer has `status`, `metaCode` and `fbtraceID` (as known) and no `stage`; no answer has `stage=request`, `reason=connection failed` and wraps a dial error, a system error number or the end of a stream, or nothing |
| `91206` | `ErrRateLimited` | `Unavailable` | The message service is limiting the rate | WhatsApp only (email never gives it): `status`, `metaCode`, `fbtraceID`, no `stage` |
| `91207` | `ErrUnauthorized` | `Internal` | The message service refused the credentials | email: `stage`, `status`, `enhanced`. WhatsApp: `status`, `metaCode`, `fbtraceID`, no `stage` |
| `91208` | `ErrRecipientRefused` | `Internal` | The message service refused a recipient | email: `stage` (`rcpt`), `index`, `status`, `enhanced`. WhatsApp: `status`, `metaCode`, `fbtraceID`, no `stage` and no `index` |
| `91209` | `ErrRejected` | `Internal` | The message service refused the message | email: `stage`, `status`, `enhanced`. WhatsApp: `status`, `metaCode`, `fbtraceID`, no `stage` |
| `91210` | `ErrTLS` | `Internal` | Cannot secure the connection to the message service | `stage` (email: `tls`, `starttls` or `auth`; WhatsApp: `request`) and `reason`; email's `454` (`STARTTLS refused`) also has `status` and `enhanced`. During the handshake it wraps at most a TLS alert, a record-header or ECH error, `http.ErrSchemeMismatch` (WhatsApp) or the network error or hang-up that stopped it (email); never a certificate error, and never a TLS error that came after the handshake completed (that is `91205`) |
| `91211` | `ErrProtocol` | `Internal` | The message service answered unexpectedly | `reason`. Email: `stage`, and `status` and `enhanced` with `unexpected reply code`. WhatsApp: `status` and no `stage`, except `encode`, which has `stage=request` |
| `91212` | `ErrMaybeSent` | `Unavailable` | The message may have been sent | Email: `stage=dataEnd`, and `status` and `enhanced` when the reply to the final dot fits nowhere; no `reason`. WhatsApp: `stage=response`, and `reason=connection broken` when there is no cause to wrap. Wraps the context's error or the connection's (email: a network error, a hang-up or a TLS error, since the handshake can have completed), or nothing |

- **Reaching a client.** `91201` and `91203` reach a client as they are (their kinds are
  expected). `91202` has an expected kind too, but stops startup and never meets a request. The
  others reach a client as their kind only: `10`/503, `12`/500 or `9`/504.
- **Worth a retry later:** `91204`, `91205` and `91206`. `91212` is not, unless sending twice is
  harmless. The rest need a person or a different message.
- **Translating.** A program that wants a client to know that, for example, "this number has no
  WhatsApp" translates `91208` into its own expected domain fault (question 2).

## Module layout

```text
notify/go.mod                    go.g3deon.com/pkgs/notify; requires fault v0.1.0 (no replace)
notify/doc.go faults.go message.go validate.go
notify/notifytest/recorder.go    package notifytest (same module)
notify/email/go.mod              go.g3deon.com/pkgs/notify/email; requires fault v0.1.0, notify v0.1.0
                                 + replace go.g3deon.com/pkgs/notify => ..
notify/email/doc.go config.go sender.go mime.go auth.go errors.go
notify/whatsapp/go.mod           as email's
notify/whatsapp/doc.go config.go sender.go request.go errors.go
tests/units/notify/              go.g3deon.com/pkgs/tests/units/notify (core and notifytest)
tests/units/email/               go.g3deon.com/pkgs/tests/units/email (named by the last path element, as tests/units/postgres)
tests/units/whatsapp/            go.g3deon.com/pkgs/tests/units/whatsapp
tests/bench/notify/              go.g3deon.com/pkgs/tests/bench/notify
```

- The test and bench modules `replace` every sibling they use (`../../../fault`, `../../../notify`,
  `../../../notify/email`…).
- Tag order at the handoff:
  1. `notify/v0.1.0`;
  2. then in each driver, the `replace` is removed and `notify v0.1.0` stays required;
  3. then `notify/email/v0.1.0` and `notify/whatsapp/v0.1.0`.
- No integration module: the in-process SMTP server and `httptest` speak the protocols.
- No `fx` or OpenTelemetry module in v1: there is nothing to wire beyond `New`, and a program that
  wants a span around a send writes one in its adapter with `telemetry`.

## Tests

Each module is standard `testing` with fakes, tables `tests`/`tt`/`give*`/`want*` with a `name`, and
`-race`.

**`tests/units/notify`:**
- every validation rule at its boundary (the address forms of the Rules, 50/51 recipients, 512/513
  subject bytes, 1 MiB + 1, E.164 edges, mixed parameters, duplicate button index);
- each fault's number, kind and message;
- every refusal's `Error()` and JSON `slog` line free of the value given;
- the Recorder's order (context, validation, `FailWith`, record), deep copies, receipts,
  `Reset`, concurrent use;
- `Example` functions, copied into `doc.go`.

**`tests/units/email`:** an in-process SMTP server on `127.0.0.1` with a certificate made at test
start (ECDSA, SAN `127.0.0.1` and `localhost`). It offers or withholds `STARTTLS`, implicit TLS and
`AUTH PLAIN LOGIN`, and is scripted per stage: a reply code, a stall, or a dropped connection. It
records the envelope, the AUTH lines and the data, and its refusal texts echo the recipient, the
username and the password, so a leak would show.

Tests:
- a round trip over STARTTLS and over implicit TLS, the received message parsed with `net/mail` and
  `mime/multipart` (headers, encodings, QP bodies, folding of a long non-ASCII subject under 998
  bytes, a name with `"`, a body with `\n.\n` arriving whole);
- `STARTTLS` not offered: nothing after EHLO, no `AUTH` line, and the password's bytes never on the
  wire;
- an untrusted certificate refused;
- each reply mapped to its fault with `status` and `enhanced`, and with no echoed text in the fault;
- a stall at greeting, EHLO and RCPT, each ending at the deadline with `ErrTimeout` and its stage;
- a stall or a drop after the final dot, giving `ErrMaybeSent`;
- cancellation mid-send;
- a failed handshake at stage `tls` (implicit TLS) and at `starttls`, each named by the step that ran;
- a server that completes the handshake and then writes plain text, at the greeting in `tls` mode and
  at each stage after `STARTTLS` (`ErrUnavailable` there, `ErrMaybeSent` after the final dot, never
  `ErrTLS`);
- a server that advertises `8BITMIME` and `SMTPUTF8` receiving a bare `MAIL FROM:<address>`;
- every `Config` refusal;
- `%v`, `%+v`, `%#v` and `slog` of `Config` and `Sender` without the password, and a `Sender` with no
  credential in any position (`%p`, an unexported field, a pointer in one).

**`tests/units/whatsapp`:** `httptest.NewTLSServer`, scripted per test.

Tests:
- the exact request (method, path, headers, JSON body) for positional, named and button parameters;
- `Receipt.ID` from the response;
- every row of the error table, the status fallbacks, a `3xx` not followed, a 10 MiB body bounded,
  2xx bodies that do not parse;
- a certificate whose DNS names, and whose authority's name, hold leak markers and a newline (a
  host name mismatch, an unknown authority with x509's hint, an expired certificate): `ErrTLS` with
  one of the three closed reasons, no x509 or `*tls.CertificateVerificationError` reachable with
  `errors.As`, and no marker in the text or the JSON log line;
- a server echoing the token, phone and parameters in `message`/`details` that never reach the
  fault;
- an answer whose headers are over 64 KiB (over HTTP/2 and HTTP/1.1), giving `ErrMaybeSent` at
  `response` with no header text in the fault, and headers under the cap that succeed;
- a server that reads the whole request and then stalls, giving `ErrMaybeSent` at `response`;
- a server that stalls before reading it, giving `ErrTimeout` at `request` (a TLS handshake that
  never completes);
- cancellation;
- every `Config` refusal;
- the redaction of `Config` and `Sender`.

The blind round follows later, as for every package.

## Benchmarks

`tests/bench/notify` measures the package's own API; there are no candidates and no gates, so the
module has no `TestGates`, and `just bench notify`'s first command runs nothing and passes. Two
in-process servers live in the module: a minimal SMTP server that accepts everything (STARTTLS, or
plain on loopback with `Security: none`), and an `httptest.NewTLSServer` that answers Meta's success
body. Nothing leaves the machine. The bench module's fault, if it needs one, is of module `398`.

Benchmarks:
- `Email.Validate` and `Template.Validate`, small and at the limits;
- `Recorder.SendEmail`, serial and parallel;
- `Sender.SendEmail` to the local server, with `none` (protocol and MIME) and with `starttls` (plus a
  handshake per send: the number a pool would save), each with a small message and with 64 KiB text
  and HTML (encoding);
- `Sender.SendTemplate` to the local server, with 1 and 10 parameters, serial and parallel.

## Left to the builder

- File names inside each module, beyond the layout above.
- The exact `reason` words of `ErrInvalidConfig`, `ErrTLS` and `ErrProtocol` (a small closed set,
  documented in `doc.go`).
- The SMTP fake's shape.
- Transport tuning beyond the rules (idle connections per host).
- Whether the MIME builder writes into a `bytes.Buffer` or streams into `Data`.

Every other point above is decided, on the defaults of "Open for the founder".
