package turso

import "go.g3deon.com/pkgs/fault"

type dialect struct{}

func (dialect) Name() string { return "turso" }

func (dialect) Placeholder(int) string { return "?" }

// Classify knows no engine error yet: every one is left to database.Wrap as ErrQuery.
func (dialect) Classify(error) (fault.Code, string) { return fault.Code{}, "" }
