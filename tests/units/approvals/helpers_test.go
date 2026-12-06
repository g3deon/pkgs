package approvals_test

import "strings"

// u turns "~u" into a backslash-u, so a test document can spell a JSON escape without the source
// holding one that an editor or a tool might decode.
func u(s string) string { return strings.ReplaceAll(s, "~u", "\\u") }
