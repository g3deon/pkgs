//go:build !goexperiment.jsonv2

package currency_test

// outerDecoderPrefixes is whether the decoder that calls Amount.UnmarshalJSON adds its own path to the
// *json.UnmarshalTypeError the method returns. json v1 does (addErrorContext), so an Amount in a
// "premium" member is reported as "premium.amountMinor".
const outerDecoderPrefixes = true
