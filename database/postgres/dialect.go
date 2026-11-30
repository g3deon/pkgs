package postgres

import (
	"strconv"

	"go.g3deon.com/pkgs/fault"
)

type dialect struct{}

func (dialect) Name() string { return "postgres" }

func (dialect) Placeholder(n int) string { return "$" + strconv.Itoa(n) }

// Classify knows no PostgreSQL error yet: database.Wrap makes every one ErrQuery.
func (dialect) Classify(error) (fault.Code, string) { return fault.Code{}, "" }
