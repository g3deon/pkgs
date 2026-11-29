// Package encryption protects personal data at rest (a national ID, a phone number, a birth date)
// and lets a repository find a row by such a value without opening every row. It gives two
// primitives: a seal, an authenticated AES-256-GCM text that names the key that made it, and a blind
// index, an HMAC-SHA256 that is equal for equal values and reveals nothing else.
//
// A program holds two kinds of key, and they must be different keys: the seal keys of a Keyring and
// the one key of an Index. The package cannot check this across two constructors. A key is 32 random
// bytes in standard base64, made outside the program and never typed by a person:
//
//	openssl rand -base64 32
//
// Keys rotate by ID: add the new key after the old one on every instance, then put it first so new
// seals use it, and drop the old key once no value is sealed with it.
package encryption
