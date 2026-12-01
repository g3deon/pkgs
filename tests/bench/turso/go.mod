module go.g3deon.com/pkgs/tests/bench/turso

go 1.26.0

require (
	go.g3deon.com/pkgs/database v0.1.0
	go.g3deon.com/pkgs/database/turso v0.1.0
)

require (
	github.com/ebitengine/purego v0.9.1 // indirect
	github.com/tursodatabase/turso-go-platform-libs v0.8.4 // indirect
	go.g3deon.com/pkgs/fault v0.1.0 // indirect
	golang.org/x/sys v0.38.0 // indirect
	turso.tech/database/tursogo v0.8.4 // indirect
)

replace go.g3deon.com/pkgs/database => ../../../database

replace go.g3deon.com/pkgs/database/turso => ../../../database/turso

replace go.g3deon.com/pkgs/fault => ../../../fault
