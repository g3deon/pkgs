module go.g3deon.com/pkgs/tests/integration/sqlite

go 1.26.0

require (
	go.g3deon.com/pkgs/database v0.1.0
	go.g3deon.com/pkgs/database/sqlite v0.1.0
	go.g3deon.com/pkgs/fault v0.1.0
)

require github.com/mattn/go-sqlite3 v1.14.53 // indirect

replace go.g3deon.com/pkgs/database => ../../../database

replace go.g3deon.com/pkgs/database/sqlite => ../../../database/sqlite

replace go.g3deon.com/pkgs/fault => ../../../fault
