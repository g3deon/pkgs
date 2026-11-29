// Package fault gives a program's errors a number instead of a sentence: a fault carries a code, a
// common kind that says who caused it, context pairs for the logs and public metadata for the
// client, so every layer can decide what to do with it without parsing text.
//
// A code is MMMEE: a three-digit module and a two-digit error, as 10801 is error 01 of module 108.
// Each code is defined once, at program start, with Define.
package fault
