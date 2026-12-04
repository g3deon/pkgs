module go.g3deon.com/pkgs/tests/integration/libsql

go 1.26.0

require (
	go.g3deon.com/pkgs/database v0.1.0
	go.g3deon.com/pkgs/database/libsql v0.0.0
	go.g3deon.com/pkgs/fault v0.1.0
)

require (
	github.com/antlr4-go/antlr/v4 v4.13.0 // indirect
	github.com/coder/websocket v1.8.12 // indirect
	github.com/tursodatabase/libsql-client-go v0.0.0-20260528064733-9d5d30a29a60 // indirect
	golang.org/x/exp v0.0.0-20240325151524-a685a6edb6d8 // indirect
)

replace go.g3deon.com/pkgs/database => ../../../database

replace go.g3deon.com/pkgs/database/libsql => ../../../database/libsql

replace go.g3deon.com/pkgs/fault => ../../../fault
