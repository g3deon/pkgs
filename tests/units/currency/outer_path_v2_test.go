//go:build goexperiment.jsonv2

package currency_test

// outerDecoderPrefixes is whether the decoder that calls Amount.UnmarshalJSON adds its own path to the
// *json.UnmarshalTypeError the method returns. json v2 (encoding/json's default since Go 1.27) does not:
// an error a v1-style UnmarshalJSON method returns is passed on as it is, so the Field stays relative to
// the Amount ("amountMinor"). The method cannot know the outer path, so it cannot add it.
const outerDecoderPrefixes = false
