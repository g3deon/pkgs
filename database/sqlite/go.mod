module go.g3deon.com/pkgs/database/sqlite

go 1.26.0

require (
	github.com/mattn/go-sqlite3 v1.14.53
	go.g3deon.com/pkgs/database v0.0.0
	go.g3deon.com/pkgs/fault v0.0.0
)

replace go.g3deon.com/pkgs/database => ..

replace go.g3deon.com/pkgs/fault => ../../fault
