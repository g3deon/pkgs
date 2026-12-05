//go:build race

package approvals_test

// raceEnabled is true under -race, which inflates heap and makes memory figures meaningless.
const raceEnabled = true
