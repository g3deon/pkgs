module go.g3deon.com/pkgs/tests/units/password

go 1.26.0

require (
	go.g3deon.com/pkgs/fault v0.1.0
	go.g3deon.com/pkgs/password v0.1.0
)

require (
	golang.org/x/crypto v0.59.0
	golang.org/x/sys v0.50.0 // indirect
)

replace go.g3deon.com/pkgs/fault => ../../../fault

replace go.g3deon.com/pkgs/password => ../../../password
