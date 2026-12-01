module go.g3deon.com/pkgs/tests/bench/postgres

go 1.26.0

require (
	go.g3deon.com/pkgs/database v0.1.0
	go.g3deon.com/pkgs/database/postgres v0.1.0
)

require (
	github.com/jackc/pgpassfile v1.0.0 // indirect
	github.com/jackc/pgservicefile v0.0.0-20240606120523-5a60cdf6a761 // indirect
	github.com/jackc/pgx/v5 v5.13.0 // indirect
	github.com/jackc/puddle/v2 v2.2.3 // indirect
	go.g3deon.com/pkgs/fault v0.1.0 // indirect
	golang.org/x/sync v0.22.0 // indirect
	golang.org/x/text v0.41.0 // indirect
)

replace go.g3deon.com/pkgs/database => ../../../database

replace go.g3deon.com/pkgs/database/postgres => ../../../database/postgres

replace go.g3deon.com/pkgs/fault => ../../../fault
