// Package notify tells a person something, an email or a WhatsApp template, and gives a program three
// things: the message types and two narrow ports (EmailSender and TemplateSender) its infrastructure
// depends on, validation that every implementation shares, so a test's recorder refuses exactly what
// a real driver would, and a set of faults of module 912.
//
// The drivers are their own modules, so importing notify never pulls in a protocol: notify/email
// speaks SMTP submission to any server and notify/whatsapp speaks Meta's WhatsApp Cloud API.
//
// # Validation
//
// Email.Validate, Template.Validate and Address.Validate return nil or one ErrInvalidMessage naming
// the first field that fails and why, in the order of the struct's fields, except that an Email's
// recipient counts come before its addresses and an address's Email comes before its Name. The
// fault carries two pairs and never the value, which is a person's address, number or text:
//
//   - field: the Go path of the field, such as To[1].Email, Subject or Buttons[0].Text. Address.Validate
//     names Email or Name alone; Email.Validate prefixes the address's own path (From.Email,
//     Cc[2].Name). Too many recipients is named at To, or at Cc when To alone is within the limit.
//     A message with neither Text nor HTML is named at Text.
//   - reason: one word of a closed set.
//
// The reasons are required, too long, too many, control character, not an address, not ASCII,
// invalid UTF-8, not E.164, space, mixed named and positional, duplicate and out of range.
//
// A driver validates before any I/O, so a message it would refuse is never dialed.
package notify
