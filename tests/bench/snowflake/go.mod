module go.g3deon.com/pkgs/tests/bench/snowflake

go 1.26.0

replace go.g3deon.com/pkgs/fault => ../../../fault

replace go.g3deon.com/pkgs/snowflake => ../../../snowflake

require (
	github.com/bwmarrin/snowflake v0.3.0
	go.g3deon.com/pkgs/snowflake v0.1.0
)

require go.g3deon.com/pkgs/fault v0.1.0 // indirect
