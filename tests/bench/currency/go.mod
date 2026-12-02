module go.g3deon.com/pkgs/tests/bench/currency

go 1.26.0

replace go.g3deon.com/pkgs/fault => ../../../fault

replace go.g3deon.com/pkgs/currency => ../../../currency

require go.g3deon.com/pkgs/currency v0.0.0

require go.g3deon.com/pkgs/fault v0.1.0 // indirect

require (
	github.com/Rhymond/go-money v1.0.15
	golang.org/x/text v0.44.0
)
