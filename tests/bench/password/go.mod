module go.g3deon.com/pkgs/tests/bench/password

go 1.26.0

replace go.g3deon.com/pkgs/fault => ../../../fault

replace go.g3deon.com/pkgs/password => ../../../password

require go.g3deon.com/pkgs/password v0.1.0

require (
	go.g3deon.com/pkgs/fault v0.1.0 // indirect
	golang.org/x/crypto v0.59.0 // indirect
	golang.org/x/sys v0.50.0 // indirect
)
