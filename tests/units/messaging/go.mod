module go.g3deon.com/pkgs/tests/units/messaging

go 1.26.0

require (
	go.g3deon.com/pkgs/currency v0.0.0
	go.g3deon.com/pkgs/fault v0.1.0
	go.g3deon.com/pkgs/messaging v0.1.0
)

replace go.g3deon.com/pkgs/fault => ../../../fault

replace go.g3deon.com/pkgs/messaging => ../../../messaging

replace go.g3deon.com/pkgs/currency => ../../../currency
